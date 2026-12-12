package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestTelegramRegistrationIntegration(t *testing.T) {
	dsn := os.Getenv("SHARE_TEST_DATABASE_URL")
	redisURL := os.Getenv("SHARE_TEST_REDIS_URL")
	if dsn == "" || redisURL == "" {
		t.Skip("requires disposable PostgreSQL and Redis instances")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := openDB(ctx, dsn)
	if err != nil {
		t.Fatal("test PostgreSQL is unavailable")
	}
	defer db.Close()
	if _, err := db.Exec(ctx, schema+recipientSchema+approvalSchema+defaultApprovalSchema+accountSchema+promotionSchema); err != nil {
		t.Fatal(err)
	}
	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatal("invalid test Redis connection")
	}
	cache := redis.NewClient(opt)
	defer cache.Close()
	app := &application{db: db, redis: cache, secret: randomBytes(32), verificationUsername: "test_verify_bot"}
	server := httptest.NewUnstartedServer(app.routes())
	app.origin, _ = url.Parse("http://" + server.Listener.Addr().String())
	server.Start()
	defer server.Close()

	browser := func() *http.Client {
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Client{Jar: jar}
	}
	a, b := browser(), browser()
	exchange := func(client *http.Client, method, path, body string, status int) map[string]any {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", server.URL)
		req.Header.Set("Content-Type", "application/json")
		reply, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer reply.Body.Close()
		if reply.StatusCode != status {
			t.Fatalf("%s %s returned %d, want %d", method, path, reply.StatusCode, status)
		}
		var payload map[string]any
		if status != 204 {
			if err := json.NewDecoder(reply.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
		}
		return payload
	}
	t.Run("promotion", func(t *testing.T) {
		bot := telegramBot{app: app, adminID: 42, client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`))}, nil
		})}}
		msg := telegramMessage{ID: 1, Chat: telegramChat{ID: 42, Type: "private"}, From: telegramUser{ID: 42}}
		set := func(id int64, action string) {
			bot.handle(ctx, telegramUpdate{Callback: &telegramCallback{From: telegramUser{ID: id}, Message: &msg, Data: action}})
		}
		check := func(want any) {
			if exchange(a, "GET", "/api/config", "", 200)["vpnUrl"] != want {
				t.Fatal("unexpected promotion state")
			}
		}
		set(42, "promo:off")
		msg.Text = "/vpn t.me/Example_bot?start=demo"
		bot.handle(ctx, telegramUpdate{Message: &msg})
		if _, err := db.Exec(ctx, promotionSchema); err != nil {
			t.Fatal(err)
		}
		set(77, "promo:on")
		check(nil)
		set(42, "promo:on")
		msg.Text = "/vpn https://t.me.example.org/Example_bot"
		bot.handle(ctx, telegramUpdate{Message: &msg})
		check("https://t.me/Example_bot?start=demo")
	})
	challenge := func() string {
		t.Helper()
		data := exchange(a, "POST", "/api/account/challenge", `{"username":"@sample_owner"}`, 201)
		target, err := url.Parse(data["url"].(string))
		if err != nil || target.Host != "t.me" || !verificationCodePattern.MatchString(target.Query().Get("start")) {
			t.Fatal("invalid Telegram deep link")
		}
		return target.Query().Get("start")
	}

	code := challenge()
	exchange(b, "POST", "/api/account/complete", "{}", 404)
	exchange(a, "POST", "/api/account/complete", "{}", 404)
	owner := telegramUser{ID: 901, Username: "Sample_Owner"}
	if app.bindTelegram(ctx, code, telegramUser{ID: 902, Username: "someone_else"}) {
		t.Fatal("a different username claimed the code")
	}
	var replies int
	bot := telegramBot{app: app, role: "verification", client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		replies++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})}}
	bot.handleVerification(ctx, &telegramMessage{From: owner, Chat: telegramChat{ID: -901, Type: "group"}, Text: "/start " + code})
	if replies != 0 || exchange(a, "GET", "/api/account/challenge", "", 200)["username"] != nil {
		t.Fatal("a group message verified the code")
	}
	bot.handleVerification(ctx, &telegramMessage{From: owner, Chat: telegramChat{ID: 901, Type: "private"}, Text: "/start " + code})
	if replies != 1 || exchange(a, "GET", "/api/account/challenge", "", 200)["username"] != "sample_owner" {
		t.Fatal("the intended private Telegram account did not verify")
	}
	if app.bindTelegram(ctx, code, telegramUser{ID: 903, Username: "sample_owner"}) {
		t.Fatal("a different Telegram ID took over a verified code")
	}
	exchange(b, "POST", "/api/account/complete", "{}", 404)
	exchange(a, "POST", "/api/account/complete", "{}", 200)
	if app.bindTelegram(ctx, code, owner) {
		t.Fatal("a consumed code was reusable")
	}
	exchange(a, "GET", "/api/account", "", 200)
	exchange(b, "GET", "/api/account", "", 404)
	exchange(a, "DELETE", "/api/account/session", "", 204)
	exchange(a, "GET", "/api/account", "", 404)

	code = challenge()
	for i := 0; i < 5; i++ {
		if app.bindTelegram(ctx, code, telegramUser{ID: int64(910 + i), Username: "wrong_owner"}) {
			t.Fatal("an unrelated account verified the QR")
		}
	}
	if app.bindTelegram(ctx, code, owner) {
		t.Fatal("a challenge remained usable after five failed attempts")
	}
	exchange(a, "GET", "/api/account/challenge", "", 404)

	analytics, err := app.adminAnalytics(ctx)
	if err != nil || !strings.Contains(analytics, "365") {
		t.Fatal("analytics query failed")
	}
	accounts, _, err := app.adminAccounts(ctx, 0)
	if err != nil || !strings.Contains(accounts, "@sample_owner") {
		t.Fatal("new account missing from the admin panel")
	}
	if _, _, err = app.adminTransfers(ctx, 0); err != nil {
		t.Fatal(err)
	}
}
