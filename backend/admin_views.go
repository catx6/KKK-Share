package main

import (
	"context"
	"fmt"
	"html"
	"strings"
	"time"
)

const adminPageSize = 8
const adminPanelVersion = "1.2.0"

func (bot *telegramBot) page(ctx context.Context, section string, page int) (string, [][]telegramButton) {
	if section == "home" {
		return "⚡ <b>KKK Share</b>\nПанель администратора · <code>v" + adminPanelVersion + "</code>\n\nВыберите раздел", [][]telegramButton{
			{{"📊 Аналитика", "analytics", "primary"}, {"📦 Передачи", "transfers:0", "success"}},
			{{"👤 Регистрации", "accounts:0", "primary"}, {"📢 Реклама", "promo", "success"}},
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	refresh := section
	var text string
	var nav []telegramButton
	var err error
	switch section {
	case "promo", "promo:invalid", "promo:error":
		return bot.app.promotionPage(ctx, section)
	case "analytics", "overview": // Keep callbacks issued by the previous menu usable.
		refresh = "analytics"
		text, err = bot.app.adminAnalytics(ctx)
	case "transfers", "accounts":
		refresh = fmt.Sprintf("%s:%d", section, page)
		var more bool
		if section == "transfers" {
			text, more, err = bot.app.adminTransfers(ctx, page)
		} else {
			text, more, err = bot.app.adminAccounts(ctx, page)
		}
		if page > 0 {
			nav = append(nav, telegramButton{"←", fmt.Sprintf("%s:%d", section, page-1), ""})
		}
		if more && page < 499 {
			nav = append(nav, telegramButton{"→", fmt.Sprintf("%s:%d", section, page+1), ""})
		}
	}
	if err != nil {
		text = "⚠️ Данные временно недоступны."
	}
	keys := [][]telegramButton{{{"🏠 Меню", "home", ""}, {"🔄 Обновить", refresh, "primary"}}}
	if len(nav) != 0 {
		keys = append(keys, nav)
	}
	return text, keys
}

func (app *application) adminAnalytics(ctx context.Context) (string, error) {
	var day, week, month, year int64
	err := app.db.QueryRow(ctx, `SELECT
 count(DISTINCT visitor_hash) FILTER (WHERE day=$1::text::date),
 count(DISTINCT visitor_hash) FILTER (WHERE day>=$1::text::date-6),
 count(DISTINCT visitor_hash) FILTER (WHERE day>=$1::text::date-29),
 count(DISTINCT visitor_hash)
 FROM site_visitors WHERE day BETWEEN $1::text::date-364 AND $1::text::date`, analyticsDay()).Scan(&day, &week, &month, &year)
	return fmt.Sprintf("📊 <b>Аналитика</b>\n\n🌐 <b>Уникальные IP сайта</b>\nСегодня  <b>%d</b>\nЗа 7 дней  <b>%d</b>\nЗа 30 дней  <b>%d</b>\nЗа 365 дней  <b>%d</b>\n\n<i>Границы дней по Москве. Один IP может использоваться несколькими людьми.</i>", day, week, month, year), err
}

func (app *application) adminTransfers(ctx context.Context, page int) (string, bool, error) {
	var today int64
	if err := app.db.QueryRow(ctx, `SELECT coalesce((SELECT ready_count FROM daily_transfers WHERE day=$1::text::date),0)`, analyticsDay()).Scan(&today); err != nil {
		return "", false, err
	}
	rows, err := app.db.Query(ctx, `SELECT t.nickname,s.recipient,s.network_prefix,s.approved,s.expires_at,count(*) OVER()
 FROM sessions s JOIN transfers t ON t.id=s.transfer_id AND t.generation=s.generation
 WHERE t.state='ready' AND t.expires_at>now() AND s.expires_at>now()
 ORDER BY s.expires_at DESC,s.token_hash LIMIT $1 OFFSET $2`, adminPageSize, page*adminPageSize)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	var list strings.Builder
	fmt.Fprintf(&list, "📦 <b>Передачи</b>\nГотово за сегодня  <b>%d</b>\n\n🟢 <b>Активные сессии</b>\n", today)
	shown, total := 0, 0
	for rows.Next() {
		var sender, recipient, ip string
		var approved bool
		var expires time.Time
		if err := rows.Scan(&sender, &recipient, &ip, &approved, &expires, &total); err != nil {
			return "", false, err
		}
		if recipient == "" {
			recipient = "Гость"
		}
		if ip == "" {
			ip = "нет данных"
		}
		state := "⌛ ждёт разрешения"
		if approved {
			state = "✅ доступ открыт"
		}
		fmt.Fprintf(&list, "\n<b>%s</b> · <code>%s</code>\nОт %s · %s · до %s\n", html.EscapeString(recipient),
			html.EscapeString(ip), html.EscapeString(sender), state, expires.In(analyticsZone).Format("15:04:05"))
		shown++
	}
	if shown == 0 {
		list.WriteString("\nНа этой странице сессий нет.")
	}
	fmt.Fprintf(&list, "\n<i>Страница %d · IP показаны с маской</i>", page+1)
	return list.String(), (page+1)*adminPageSize < total, rows.Err()
}

func (app *application) adminAccounts(ctx context.Context, page int) (string, bool, error) {
	rows, err := app.db.Query(ctx, `SELECT telegram_username,created_at,count(*) OVER() FROM accounts
 ORDER BY created_at DESC,id DESC LIMIT $1 OFFSET $2`, adminPageSize, page*adminPageSize)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	var list strings.Builder
	list.WriteString("👤 <b>Регистрации через Telegram</b>\n")
	shown, total := 0, 0
	for rows.Next() {
		var username string
		var created time.Time
		if err := rows.Scan(&username, &created, &total); err != nil {
			return "", false, err
		}
		fmt.Fprintf(&list, "\n<b>@%s</b> · %s", html.EscapeString(username), created.In(analyticsZone).Format("02.01.2006 15:04"))
		shown++
	}
	if shown == 0 {
		list.WriteString("\nНа этой странице аккаунтов нет.")
	}
	fmt.Fprintf(&list, "\n\n<i>Страница %d · время по Москве</i>", page+1)
	return list.String(), (page+1)*adminPageSize < total, rows.Err()
}
