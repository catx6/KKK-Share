package main

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const adminPageSize = 8

func (bot *telegramBot) page(ctx context.Context, section string, page int) (string, [][]telegramButton) {
	if section == "home" {
		return "KKK Share · Администрирование", [][]telegramButton{
			{{"Обзор", "overview"}, {"Передачи", "transfers:0"}},
			{{"Состояние сервера", "health"}, {"Безопасность", "security"}},
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	refresh := section
	var text string
	var nav []telegramButton
	var err error
	switch section {
	case "overview":
		text, err = bot.app.adminOverview(ctx)
	case "transfers":
		refresh = fmt.Sprintf("transfers:%d", page)
		var more bool
		text, more, err = bot.app.adminTransfers(ctx, page)
		if page > 0 {
			nav = append(nav, telegramButton{"←", fmt.Sprintf("transfers:%d", page-1)})
		}
		if more && page < 499 {
			nav = append(nav, telegramButton{"→", fmt.Sprintf("transfers:%d", page+1)})
		}
	case "health":
		text = bot.adminHealth(ctx)
	case "security":
		text, err = bot.app.adminSecurity(ctx)
	}
	if err != nil {
		text = "Данные временно недоступны."
	}
	keys := [][]telegramButton{{{"Назад", "home"}, {"Обновить", refresh}}}
	if len(nav) != 0 {
		keys = append(keys, nav)
	}
	return text, keys
}

func (app *application) adminOverview(ctx context.Context) (string, error) {
	var total, active, files, volume, awaiting int64
	err := app.db.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE state='ready' AND expires_at>now()),
 count(*) FILTER (WHERE kind='file' AND state='ready'),
 coalesce(sum(size) FILTER (WHERE kind='file' AND state='ready'),0)::bigint FROM transfers`).
		Scan(&total, &active, &files, &volume)
	if err != nil {
		return "", err
	}
	err = app.db.QueryRow(ctx, `SELECT count(*) FROM sessions s JOIN transfers t ON t.id=s.transfer_id
 WHERE NOT s.approved AND s.generation=t.generation AND s.expires_at>now() AND t.expires_at>now() AND t.state='ready'`).Scan(&awaiting)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Обзор\n\nТекущие записи передач: %d\nОткрыты для получения: %d\nОжидают разрешения: %d\nГотовые файлы: %d · %.2f МиБ\nОтветы на скачивание с запуска: %d",
		total, active, awaiting, files, float64(volume)/(1<<20), app.servedFiles.Load()), nil
}

func (app *application) adminTransfers(ctx context.Context, page int) (string, bool, error) {
	rows, err := app.db.Query(ctx, `SELECT id,kind,state,size,created_at,expires_at,claims
 FROM transfers ORDER BY created_at DESC,id DESC LIMIT $1 OFFSET $2`, adminPageSize+1, page*adminPageSize)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	var list strings.Builder
	fmt.Fprintf(&list, "Передачи · страница %d\nUTC\n", page+1)
	shown := 0
	for rows.Next() {
		if shown == adminPageSize {
			return list.String(), true, nil
		}
		var id, kind, state string
		var size int64
		var claims int
		var made, expires time.Time
		if err := rows.Scan(&id, &kind, &state, &size, &made, &expires, &claims); err != nil {
			return "", false, err
		}
		if kind == "file" {
			kind = "файл"
		} else {
			kind = "текст"
		}
		state = map[string]string{
			"created": "создана", "uploading": "загрузка", "scanning": "обработка", "ready": "готова",
			"paused": "на паузе", "failed": "ошибка", "deleted": "удалена",
		}[state]
		fmt.Fprintf(&list, "\n%s · %s · %s\n%d КиБ · получений %d · %s → %s\n", id[:min(12, len(id))], kind, state, (size+1023)/1024, claims,
			made.UTC().Format("02.01 15:04"), expires.UTC().Format("02.01 15:04"))
		shown++
	}
	if shown == 0 {
		list.WriteString("\nЗаписей пока нет.")
	}
	return list.String(), false, rows.Err()
}

func healthLabel(err error) string {
	if err != nil {
		return "недоступно"
	}
	return "в норме"
}

func (bot *telegramBot) adminHealth(ctx context.Context) string {
	app := bot.app
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	var disk syscall.Statfs_t
	free := "недоступно"
	if err := syscall.Statfs(app.storage, &disk); err == nil {
		free = fmt.Sprintf("%.2f ГиБ", float64(disk.Bavail*uint64(disk.Bsize))/(1<<30))
	}
	return fmt.Sprintf("Состояние сервера\n\nВремя работы: %s\nPostgreSQL: %s\nRedis: %s\nПроверка файлов: %s\nСвободно на диске: %s\nGo heap: %.1f МиБ\nЗагрузки: %d · скачивания: %d · проверки: %d",
		time.Since(bot.started).Truncate(time.Second), healthLabel(app.db.Ping(ctx)), healthLabel(app.redis.Ping(ctx).Err()), healthLabel(scannerPing(ctx, app.scanner)),
		free, float64(memory.HeapAlloc)/(1<<20), len(app.uploads), len(app.downloads), len(app.scans))
}

func (app *application) adminSecurity(ctx context.Context) (string, error) {
	var reports int64
	if err := app.db.QueryRow(ctx, "SELECT count(*) FROM abuse_reports").Scan(&reports); err != nil {
		return "", err
	}
	return fmt.Sprintf("Безопасность\n\nТекущие жалобы: %d\nОграничения частоты с запуска: %d\nОтветы HTTP 4xx/5xx с запуска: %d",
		reports, app.throttled.Load(), app.httpErrors.Load()), nil
}
