package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestTelegramAdminAuthorization(t *testing.T) {
	var methods []string
	bot := telegramBot{adminID: 42, client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		methods = append(methods, req.URL.Path[strings.LastIndexByte(req.URL.Path, '/')+1:])
		var params map[string]any
		if err := json.NewDecoder(req.Body).Decode(&params); err != nil {
			t.Fatal(err)
		}
		if chat, present := params["chat_id"]; present && chat != float64(42) {
			t.Fatal("sent a response outside the permitted chat")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`))}, nil
	})}}
	private := telegramChat{ID: 42, Type: "private"}
	admin := telegramUser{ID: 42}
	intruder := telegramUser{ID: 69}
	message := telegramMessage{ID: 1, Chat: private, From: admin, Text: "/admin"}
	for _, update := range []telegramUpdate{
		{Message: &telegramMessage{From: intruder, Chat: private, Text: "/admin"}},
		{Message: &telegramMessage{From: admin, Chat: telegramChat{ID: -42, Type: "supergroup"}, Text: "/admin"}},
		{Callback: &telegramCallback{From: intruder, Message: &message, Data: "overview"}},
		{Callback: &telegramCallback{From: admin, Data: "overview"}},
		{Callback: &telegramCallback{From: admin, Message: &telegramMessage{Chat: telegramChat{ID: 69, Type: "private"}}, Data: "overview"}},
	} {
		bot.handle(context.Background(), update)
	}
	if len(methods) != 0 {
		t.Fatalf("unauthorized interaction made %d Telegram calls", len(methods))
	}
	bot.handle(context.Background(), telegramUpdate{Message: &message})
	bot.handle(context.Background(), telegramUpdate{Callback: &telegramCallback{From: admin, Message: &message, Data: "home"}})
	bot.handle(context.Background(), telegramUpdate{Callback: &telegramCallback{From: admin, Message: &message, Data: "transfers:-1"}})
	if got := strings.Join(methods, ","); got != "sendMessage,answerCallbackQuery,editMessageText,answerCallbackQuery" {
		t.Fatalf("unexpected calls: %s", got)
	}
}

func TestTelegramRequiresExplicitConfig(t *testing.T) {
	t.Setenv("TELEGRAM_BOT_ENABLED", "0")
	if bot, err := configureTelegram(nil); bot != nil || err != nil {
		t.Fatal("configured a bot while disabled")
	}
	t.Setenv("TELEGRAM_BOT_ENABLED", "1")
	t.Setenv("TELEGRAM_BOT_TOKEN", "")
	t.Setenv("TELEGRAM_ADMIN_ID", "0")
	if bot, err := configureTelegram(nil); bot != nil || err == nil {
		t.Fatal("accepted missing Telegram credentials")
	}
}
