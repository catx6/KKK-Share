package main

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"
)

var analyticsZone = time.FixedZone("MSK", 3*60*60)

func analyticsDay() string {
	return time.Now().In(analyticsZone).Format(time.DateOnly)
}

func (app *application) recordVisit(w *responseLog, r *http.Request) {
	if r.Method != http.MethodGet || w.status != http.StatusOK ||
		!strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") ||
		(r.Header.Get("Sec-Fetch-Dest") != "document" && !strings.Contains(r.Header.Get("Accept"), "text/html")) {
		return
	}
	ip := net.ParseIP(app.client(r))
	if ip == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 350*time.Millisecond)
	defer cancel()
	day, hash := analyticsDay(), app.digest("analytics-ip", ip.String())
	key := "share:visit:" + day + ":" + hash
	first, err := app.redis.SetNX(ctx, key, "1", 5*time.Minute).Result()
	if err != nil || !first {
		return
	}
	// The short Redis TTL allows another visit to retry a failed write without holding up navigation.
	_, _ = app.db.Exec(ctx, "INSERT INTO site_visitors(day,visitor_hash) VALUES ($1::text::date,$2) ON CONFLICT DO NOTHING", day, hash)
}
