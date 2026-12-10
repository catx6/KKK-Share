package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var telegramTokenPattern = regexp.MustCompile(`^[0-9]{4,20}:[A-Za-z0-9_-]{20,128}$`)

type telegramBot struct {
	app     *application
	token   string
	adminID int64
	client  *http.Client
	started time.Time
}

type telegramUser struct {
	ID int64 `json:"id"`
}

type telegramChat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

type telegramMessage struct {
	ID   int64        `json:"message_id"`
	From telegramUser `json:"from"`
	Chat telegramChat `json:"chat"`
	Text string       `json:"text"`
}

type telegramCallback struct {
	ID      string           `json:"id"`
	From    telegramUser     `json:"from"`
	Message *telegramMessage `json:"message"`
	Data    string           `json:"data"`
}

type telegramUpdate struct {
	ID       int64             `json:"update_id"`
	Message  *telegramMessage  `json:"message"`
	Callback *telegramCallback `json:"callback_query"`
}

type telegramButton struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}

type telegramKeyboard struct {
	Rows [][]telegramButton `json:"inline_keyboard"`
}

func configureTelegram(app *application) (*telegramBot, error) {
	if os.Getenv("TELEGRAM_BOT_ENABLED") != "1" {
		return nil, nil
	}
	token := os.Getenv("TELEGRAM_BOT_TOKEN")
	id, err := strconv.ParseInt(os.Getenv("TELEGRAM_ADMIN_ID"), 10, 64)
	if !telegramTokenPattern.MatchString(token) || err != nil || id <= 0 {
		return nil, errors.New("Telegram requires a dedicated bot token and positive administrator user ID")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &telegramBot{
		app: app, token: token, adminID: id, started: time.Now(),
		client: &http.Client{Timeout: 28 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}

// Return an HTTP status or 0 on transport failure. Request URLs and Telegram error bodies may contain
// secrets or personal data, so callers never receive or log them.
func (bot *telegramBot) call(ctx context.Context, method string, params any, result any) int {
	body, err := json.Marshal(params)
	if err != nil {
		return 0
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+bot.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return 0
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := bot.client.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return resp.StatusCode
	}
	var reply struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&reply); err != nil || !reply.OK {
		return 0
	}
	if result != nil && json.Unmarshal(reply.Result, result) != nil {
		return 0
	}
	return 200
}

func (bot *telegramBot) poll(ctx context.Context) {
	defer bot.client.CloseIdleConnections()
	var offset int64
	active := false
	for ctx.Err() == nil {
		var updates []telegramUpdate
		status := bot.call(ctx, "getUpdates", map[string]any{
			"timeout": 20, "offset": offset, "limit": 25, "allowed_updates": []string{"message", "callback_query"},
		}, &updates)
		if status == 200 {
			if !active {
				slog.Info("telegram admin polling active")
				active = true
			}
			for _, update := range updates {
				if update.ID < offset || ctx.Err() != nil {
					continue
				}
				offset = update.ID + 1
				bot.handle(ctx, update)
			}
			continue
		}
		if ctx.Err() != nil {
			return
		}
		slog.Warn("telegram polling unavailable", "status", status)
		if status == 401 || status == 404 {
			return
		}
		timer := time.NewTimer(15 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (bot *telegramBot) authorized(user telegramUser, chat telegramChat) bool {
	return bot.adminID > 0 && user.ID == bot.adminID && chat.ID == bot.adminID && chat.Type == "private"
}

func (bot *telegramBot) handle(ctx context.Context, update telegramUpdate) {
	if query := update.Callback; query != nil {
		if query.Message == nil || !bot.authorized(query.From, query.Message.Chat) {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		bot.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": query.ID}, nil)
		section, page, ok := adminSection(query.Data)
		if ok {
			bot.show(ctx, section, page, query.Message.ID)
		}
		return
	}
	message := update.Message
	if message == nil || !bot.authorized(message.From, message.Chat) {
		return
	}
	if message.Text == "/start" || message.Text == "/admin" {
		bot.show(ctx, "home", 0, 0)
	}
}

func adminSection(value string) (string, int, bool) {
	switch value {
	case "home", "overview", "health", "security":
		return value, 0, true
	}
	if index, found := strings.CutPrefix(value, "transfers:"); found {
		page, err := strconv.Atoi(index)
		if err == nil && page >= 0 && page < 500 && strconv.Itoa(page) == index {
			return "transfers", page, true
		}
	}
	return "", 0, false
}

func (bot *telegramBot) show(ctx context.Context, section string, page int, messageID int64) {
	text, keys := bot.page(ctx, section, page)
	params := map[string]any{"chat_id": bot.adminID, "text": text, "reply_markup": telegramKeyboard{keys}}
	if messageID > 0 {
		params["message_id"] = messageID
		bot.call(ctx, "editMessageText", params, nil)
	} else {
		params["protect_content"] = true
		bot.call(ctx, "sendMessage", params, nil)
	}
	slog.Info("telegram admin viewed", "section", section)
}
