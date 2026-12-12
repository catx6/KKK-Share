package main

import (
	"context"
	"html"
	"regexp"
	"strings"
	"time"
)

var promoPattern = regexp.MustCompile(`^https://t\.me/[a-zA-Z][a-zA-Z0-9_]{4,31}(\?start=[a-zA-Z0-9_-]{1,64})?$`)

func promoURL(input string) string {
	raw := strings.TrimSpace(input)
	if strings.HasPrefix(raw, "t.me/") {
		raw = "https://" + raw
	}
	if !promoPattern.MatchString(raw) {
		return ""
	}
	return raw
}

func (app *application) promotion(ctx context.Context) (bool, string, error) {
	var enabled bool
	var link string
	err := app.db.QueryRow(ctx, "SELECT enabled, destination FROM vpn_promotion WHERE singleton").Scan(&enabled, &link)
	return enabled, promoURL(link), err
}

func (bot *telegramBot) changePromotion(ctx context.Context, action, input string, messageID int64) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var err error
	switch action {
	case "promo:on", "promo:off":
		_, err = bot.app.db.Exec(ctx, "UPDATE vpn_promotion SET enabled=$1 WHERE singleton", action == "promo:on")
	case "/vpn":
		link := promoURL(input)
		if link == "" {
			bot.show(ctx, "promo:invalid", 0, messageID)
			return
		}
		_, err = bot.app.db.Exec(ctx, "UPDATE vpn_promotion SET destination=$1 WHERE singleton", link)
	default:
		return
	}
	if err != nil {
		bot.show(ctx, "promo:error", 0, messageID)
		return
	}
	bot.show(ctx, "promo", 0, messageID)
}

func (app *application) promotionPage(ctx context.Context, section string) (string, [][]telegramButton) {
	nav := []telegramButton{{"🏠 Меню", "home", ""}, {"🔄 Обновить", "promo", "primary"}}
	if section == "promo:error" {
		return "⚠️ Не удалось сохранить настройки.", [][]telegramButton{nav}
	}
	enabled, link, err := app.promotion(ctx)
	if err != nil {
		return "⚠️ Настройки рекламы недоступны.", [][]telegramButton{nav}
	}
	status := "⚪ Выключена"
	button := telegramButton{"Включить показ", "promo:on", "success"}
	if enabled {
		status = "🟢 Включена"
		button = telegramButton{"Выключить показ", "promo:off", "danger"}
	}
	text := "📢 <b>Реклама на главной</b>\n" + status + "\n\n5 дней бесплатного VPN\n<code>" + html.EscapeString(link) + "</code>"
	if section == "promo:invalid" {
		text += "\n\n⚠️ Проверьте ссылку. Настройки не изменились."
	}
	text += "\n\nЧтобы сменить ссылку, отправьте команду со своим адресом Telegram. Можно добавить ?start=код.\n<code>/vpn https://t.me/VirtualKKK_Bot</code>"
	return text, [][]telegramButton{{button}, nav}
}
