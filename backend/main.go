package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	_ "embed"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

//go:embed migrations/001.sql
var schema string

//go:embed migrations/002.sql
var recipientSchema string

//go:embed migrations/003.sql
var approvalSchema string

//go:embed migrations/004.sql
var defaultApprovalSchema string

//go:embed migrations/005.sql
var accountSchema string

//go:embed migrations/006.sql
var promotionSchema string

const maxText = 64 << 10

var (
	nicknamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{3,32}$`)
	codePattern     = regexp.MustCompile(`^[0-9]{6}$`)
	idPattern       = regexp.MustCompile(`^[a-f0-9]{32}$`)
	tokenPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	limiter         = redis.NewScript(`
   local count = redis.call('INCR', KEYS[1])
   if count == 1 then redis.call('PEXPIRE', KEYS[1], ARGV[1]) end
   return count
 `)
)

type application struct {
	db                                            *pgxpool.Pool
	redis                                         *redis.Client
	secret                                        []byte
	origin                                        *url.URL
	scanner, storage                              string
	trustedProxy                                  net.IP
	maxFile, quota, reserve                       int64
	uploads, downloads, streams, passwords, scans chan struct{}
	httpErrors, throttled, servedFiles            atomic.Uint64
	verificationUsername                          string
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func number(key string, fallback int64) int64 {
	value, err := strconv.ParseInt(env(key, strconv.FormatInt(fallback, 10)), 10, 64)
	if err != nil || value < 1 {
		panic("invalid " + key)
	}
	return value
}

func openDB(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 12
	cfg.MaxConnIdleTime = time.Minute
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "5000"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err == nil {
		err = pool.Ping(ctx)
	}
	return pool, err
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	db, err := openDB(startup, os.Getenv("DATABASE_URL"))
	if err != nil {
		return fmt.Errorf("PostgreSQL unavailable: %s", errorType(err))
	}
	defer db.Close()
	if os.Getenv("MIGRATE_ONLY") == "1" {
		tx, err := db.Begin(startup)
		if err != nil {
			return err
		}
		defer tx.Rollback(startup)
		if _, err := tx.Exec(startup, schema+recipientSchema+approvalSchema+defaultApprovalSchema+accountSchema+promotionSchema); err != nil {
			return err
		}
		return tx.Commit(startup)
	}

	origin, err := url.Parse(env("PUBLIC_ORIGIN", "http://localhost:8080"))
	if err != nil || origin.Host == "" || origin.Path != "" || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "" ||
		(origin.Scheme != "https" && !(origin.Scheme == "http" && (origin.Hostname() == "localhost" || origin.Hostname() == "127.0.0.1"))) {
		return errors.New("invalid PUBLIC_ORIGIN")
	}
	secret, err := hex.DecodeString(os.Getenv("SHARE_SECRET"))
	if err != nil || len(secret) < 32 {
		return errors.New("SHARE_SECRET must contain at least 32 hex-encoded bytes")
	}
	redisOptions, err := redis.ParseURL(env("REDIS_URL", "redis://127.0.0.1:6379/0"))
	if err != nil {
		return errors.New("invalid REDIS_URL")
	}
	redisOptions.PoolSize = 12
	redisOptions.ReadTimeout = 2 * time.Second
	redisOptions.WriteTimeout = 2 * time.Second
	redisOptions.MaxRetries = -1
	cache := redis.NewClient(redisOptions)
	defer cache.Close()

	app := &application{
		db: db, redis: cache, secret: secret, origin: origin,
		scanner: env("CLAMD_ADDR", "127.0.0.1:3310"), storage: env("STORAGE", "./data"),
		trustedProxy: net.ParseIP(os.Getenv("TRUSTED_PROXY_IP")),
		maxFile:      number("MAX_FILE_BYTES", 100<<20), quota: number("QUOTA_BYTES", 2<<30),
		reserve:   number("MIN_FREE_BYTES", 256<<20),
		uploads:   make(chan struct{}, number("MAX_UPLOADS", 8)),
		downloads: make(chan struct{}, number("MAX_DOWNLOADS", 32)),
		streams:   make(chan struct{}, number("MAX_STREAMS", 40)),
		passwords: make(chan struct{}, number("MAX_PASSWORD_JOBS", 2)),
		scans:     make(chan struct{}, number("MAX_SCANS", 2)),
	}
	if app.maxFile > 100<<20 || app.quota < app.maxFile {
		return errors.New("invalid file or storage limits")
	}
	if err := os.MkdirAll(app.storage, 0700); err != nil {
		return err
	}
	if os.Getenv("MODERATE_ID") != "" {
		return app.moderate(startup, os.Getenv("MODERATE_ID"))
	}
	if os.Getenv("LIST_REPORTS") == "1" {
		return app.listReports(startup)
	}
	// This installation runs a single backend instance, including during restarts.
	if _, err := db.Exec(startup, "UPDATE transfers SET state='failed', expires_at=now() WHERE state IN ('uploading','scanning')"); err != nil {
		return err
	}
	if _, err := db.Exec(startup, "SELECT id FROM transfers LIMIT 1"); err != nil {
		return err
	}
	app.cleanup(startup)
	go app.cleanupLoop(ctx)

	bot, err := configureTelegram(app)
	if err != nil {
		slog.Warn("telegram admin disabled", "reason", err.Error())
	}
	verification, err := configureVerification(app, bot)
	if err != nil {
		slog.Warn("telegram verification disabled", "reason", err.Error())
	}
	for _, worker := range []*telegramBot{bot, verification} {
		if worker == nil {
			continue
		}
		botCtx, cancel := context.WithCancel(ctx)
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			worker.poll(botCtx)
		}()
		defer func() { cancel(); <-stopped }()
	}

	server := &http.Server{
		Addr: env("LISTEN", "127.0.0.1:8080"), Handler: app.routes(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Minute, WriteTimeout: 13 * time.Minute,
		IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	slog.Info("listening", "addr", server.Addr)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		closing, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		defer server.Close()
		return server.Shutdown(closing)
	}
}

func containerHealthcheck() error {
	origin, err := url.Parse(env("PUBLIC_ORIGIN", "http://localhost:8080"))
	if err != nil {
		return err
	}
	request, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:9000/healthz", nil)
	if err != nil {
		return err
	}
	request.Host = origin.Host
	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{}}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("unhealthy HTTP status %d", response.StatusCode)
	}
	return nil
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "-healthcheck" {
		if err := containerHealthcheck(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		slog.Error("server stopped", "error", err.Error())
		os.Exit(1)
	}
}

func serveIndex(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, filepath.Join(env("WEB_DIR", "./web/dist"), "index.html"))
}

func (app *application) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", app.health)
	mux.HandleFunc("GET /metrics", app.metrics)
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) {
		config := map[string]any{"maxFile": app.maxFile, "maxText": maxText}
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if on, link, err := app.promotion(ctx); err == nil && on && link != "" {
			config["vpnUrl"] = link
		}
		send(w, 200, config)
	})
	mux.HandleFunc("GET /api/account", app.account)
	mux.HandleFunc("DELETE /api/account/session", app.accountLogout)
	mux.HandleFunc("POST /api/account/challenge", app.accountChallenge)
	mux.HandleFunc("GET /api/account/challenge", app.accountChallengeStatus)
	mux.HandleFunc("POST /api/account/complete", app.accountComplete)
	mux.HandleFunc("POST /api/transfers", app.create)
	mux.HandleFunc("PUT /api/transfers/{id}/content", app.upload)
	mux.HandleFunc("GET /api/transfers/{id}/events", app.events)
	mux.HandleFunc("POST /api/transfers/{id}/manage", app.manage)
	mux.HandleFunc("DELETE /api/transfers/{id}", app.delete)
	mux.HandleFunc("POST /api/receive", app.receive)
	mux.HandleFunc("GET /api/receive/{id}/status", app.receiveStatus)
	mux.HandleFunc("POST /api/receive/{id}/text", app.textContent)
	mux.HandleFunc("POST /api/receive/{id}/report", app.report)
	mux.HandleFunc("DELETE /api/receive/{id}", app.closeSession)
	mux.HandleFunc("GET /api/download/{id}", app.download)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "not_found") })
	assets := http.FileServer(http.Dir(env("WEB_DIR", "./web/dist")))
	mux.Handle("GET /assets/", assets)
	mux.Handle("GET /favicon.svg", assets)
	mux.HandleFunc("GET /{$}", serveIndex)
	mux.HandleFunc("GET /about", serveIndex)
	mux.HandleFunc("GET /account", serveIndex)
	mux.HandleFunc("GET /{alias}", app.openShortLink)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := hex.EncodeToString(randomBytes(8))
		w.Header().Set("X-Request-ID", requestID)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("Cache-Control", "private, no-store")
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		if !strings.EqualFold(r.Host, app.origin.Host) {
			fail(w, 421, "host")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				fail(w, 403, "origin")
				return
			}
			if r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("Origin") != app.origin.String() {
				fail(w, 403, "origin")
				return
			}
		}
		start := time.Now()
		logged := &responseLog{ResponseWriter: w, status: 200}
		mux.ServeHTTP(logged, r)
		app.recordVisit(logged, r)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if logged.status >= 400 {
				app.httpErrors.Add(1)
			}
			slog.Info("request", "id", requestID, "method", r.Method, "route", r.Pattern,
				"status", logged.status, "ms", time.Since(start).Milliseconds())
		}
	})
}

type responseLog struct {
	http.ResponseWriter
	status int
}

func (w *responseLog) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *responseLog) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (app *application) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if app.db.Ping(ctx) != nil || app.redis.Ping(ctx).Err() != nil || scannerPing(ctx, app.scanner) != nil {
		fail(w, 503, "services")
		return
	}
	send(w, 200, map[string]string{"status": "ok"})
}

func (app *application) metrics(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if peer := net.ParseIP(host); peer == nil || !peer.IsLoopback() || r.Header.Get("X-Real-IP") != "" {
		fail(w, 404, "not_found")
		return
	}
	var disk syscall.Statfs_t
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	_ = syscall.Statfs(app.storage, &disk)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = fmt.Fprintf(w, "share_active_uploads %d\nshare_active_downloads %d\nshare_active_event_streams %d\n"+
		"share_active_scans %d\nshare_runtime_heap_bytes %d\nshare_storage_free_bytes %d\n"+
		"share_file_responses_total %d\nshare_http_errors_total %d\nshare_rate_limited_total %d\n",
		len(app.uploads), len(app.downloads), len(app.streams), len(app.scans), memory.HeapAlloc,
		disk.Bavail*uint64(disk.Bsize), app.servedFiles.Load(), app.httpErrors.Load(), app.throttled.Load())
}

func (app *application) client(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if app.trustedProxy != nil && app.trustedProxy.Equal(net.ParseIP(host)) {
		if parsed := net.ParseIP(r.Header.Get("X-Real-IP")); parsed != nil {
			return parsed.String()
		}
	}
	return host
}

func (app *application) allow(w http.ResponseWriter, r *http.Request, ns, key string, max int64, window time.Duration) bool {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	count, err := limiter.Run(ctx, app.redis, []string{"share:" + ns + ":" + app.digest("rate", key)}, window.Milliseconds()).Int64()
	if err != nil {
		slog.Warn("limiter unavailable", "error", errorType(err))
		fail(w, 503, "services")
		return false
	}
	if count > max {
		app.throttled.Add(1)
		w.Header().Set("Retry-After", strconv.Itoa(int(window.Seconds())))
		fail(w, 429, "rate")
		return false
	}
	return true
}

func randomBytes(n int) []byte {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return buf
}

func token() string { return base64.RawURLEncoding.EncodeToString(randomBytes(32)) }

func (app *application) digest(purpose, value string) string {
	mac := hmac.New(sha256.New, app.secret)
	mac.Write([]byte(purpose + "\x00" + value))
	return hex.EncodeToString(mac.Sum(nil))
}

func jsonBody(w http.ResponseWriter, r *http.Request, value any) bool {
	if !strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]), "application/json") {
		fail(w, 415, "invalid")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(value); err != nil {
		fail(w, 400, "invalid")
		return false
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		fail(w, 400, "invalid")
		return false
	}
	return true
}

func take(w http.ResponseWriter, slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
		fail(w, 503, "busy")
		return false
	}
}
func send(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, status int, code string) {
	send(w, status, map[string]string{"error": code})
}
func errorType(err error) string { return fmt.Sprintf("%T", err) }
func dbFail(w http.ResponseWriter, err error) {
	slog.Error("database operation failed", "type", errorType(err))
	fail(w, 503, "services")
}
