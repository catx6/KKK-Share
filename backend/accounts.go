package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const challengeLife = 5 * time.Minute
const accountLife = 7 * 24 * time.Hour

var telegramUsernamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{3,31}$`)
var verificationCodePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{24}$`)

func (app *application) accountCookie(w http.ResponseWriter, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/api/account", HttpOnly: true,
		Secure: app.origin.Scheme == "https", SameSite: http.SameSiteStrictMode, MaxAge: age})
}

func (app *application) accountProof(r *http.Request, kind string) string {
	cookie, err := r.Cookie("share_" + kind)
	if err != nil || !tokenPattern.MatchString(cookie.Value) {
		return ""
	}
	return app.digest(kind, cookie.Value)
}

func (app *application) accountChallenge(w http.ResponseWriter, r *http.Request) {
	if app.verificationUsername == "" {
		fail(w, 503, "services")
		return
	}
	var input struct {
		Username string `json:"username"`
	}
	if !jsonBody(w, r, &input) {
		return
	}
	username := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(input.Username), "@"))
	if !telegramUsernamePattern.MatchString(username) {
		fail(w, 400, "telegram_username")
		return
	}
	if !app.allow(w, r, "registration", app.client(r), 5, 15*time.Minute) ||
		!app.allow(w, r, "registration-global", "all", 300, time.Minute) {
		return
	}
	rawBrowser := token()
	rawCode := base64.RawURLEncoding.EncodeToString(randomBytes(18))
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := app.db.Begin(ctx)
	if err != nil {
		dbFail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	if old := app.accountProof(r, "challenge"); old != "" {
		if _, err := tx.Exec(ctx, "DELETE FROM telegram_challenges WHERE browser_hash=$1", old); err != nil {
			dbFail(w, err)
			return
		}
	}
	var expires time.Time
	err = tx.QueryRow(ctx, `INSERT INTO telegram_challenges(browser_hash,code_hash,expected_username,expires_at)
 VALUES ($1,$2,$3,now()+make_interval(secs=>$4)) RETURNING expires_at`,
		app.digest("challenge", rawBrowser), app.digest("telegram-code", rawCode), username, challengeLife.Seconds()).Scan(&expires)
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	app.accountCookie(w, "share_challenge", rawBrowser, int(challengeLife.Seconds()))
	send(w, 201, map[string]any{"url": "https://t.me/" + app.verificationUsername + "?start=" + rawCode, "expires": expires})
}

func (app *application) accountChallengeStatus(w http.ResponseWriter, r *http.Request) {
	proof := app.accountProof(r, "challenge")
	if proof == "" {
		fail(w, 404, "verification_expired")
		return
	}
	if !app.allow(w, r, "registration-status", proof, 100, 5*time.Minute) {
		return
	}
	var username *string
	err := app.db.QueryRow(r.Context(), `SELECT verified_username FROM telegram_challenges
 WHERE browser_hash=$1 AND expires_at>now() AND failures<5`, proof).Scan(&username)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 404, "verification_expired")
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	send(w, 200, map[string]any{"username": username})
}

func (app *application) accountComplete(w http.ResponseWriter, r *http.Request) {
	proof := app.accountProof(r, "challenge")
	if proof == "" {
		fail(w, 404, "verification_expired")
		return
	}
	if !app.allow(w, r, "registration-complete", proof, 5, 5*time.Minute) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := app.db.Begin(ctx)
	if err != nil {
		dbFail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	var telegramID int64
	var username string
	err = tx.QueryRow(ctx, `DELETE FROM telegram_challenges WHERE browser_hash=$1 AND expires_at>now()
 AND telegram_id IS NOT NULL AND failures<5 RETURNING telegram_id,verified_username`, proof).Scan(&telegramID, &username)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 404, "verification_expired")
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO accounts(id,telegram_id,telegram_username) VALUES ($1,$2,$3)
 ON CONFLICT(telegram_id) DO UPDATE SET telegram_username=excluded.telegram_username RETURNING id`,
		hex.EncodeToString(randomBytes(16)), telegramID, username).Scan(&id)
	if err != nil {
		dbFail(w, err)
		return
	}
	if old := app.accountProof(r, "account"); old != "" {
		if _, err := tx.Exec(ctx, "DELETE FROM account_sessions WHERE token_hash=$1", old); err != nil {
			dbFail(w, err)
			return
		}
	}
	raw := token()
	_, err = tx.Exec(ctx, `INSERT INTO account_sessions(token_hash,account_id,expires_at)
 VALUES ($1,$2,now()+make_interval(secs=>$3))`, app.digest("account", raw), id, accountLife.Seconds())
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	app.accountCookie(w, "share_challenge", "", -1)
	app.accountCookie(w, "share_account", raw, int(accountLife.Seconds()))
	send(w, 200, map[string]string{"username": username})
}

func (app *application) account(w http.ResponseWriter, r *http.Request) {
	proof := app.accountProof(r, "account")
	if proof == "" {
		fail(w, 404, "not_found")
		return
	}
	var username string
	err := app.db.QueryRow(r.Context(), `SELECT telegram_username FROM accounts a JOIN account_sessions s ON a.id=s.account_id
 WHERE s.token_hash=$1 AND s.expires_at>now()`, proof).Scan(&username)
	if err != nil {
		claimError(w, err)
		return
	}
	send(w, 200, map[string]string{"username": username})
}

func (app *application) accountLogout(w http.ResponseWriter, r *http.Request) {
	if proof := app.accountProof(r, "account"); proof != "" {
		if _, err := app.db.Exec(r.Context(), "DELETE FROM account_sessions WHERE token_hash=$1", proof); err != nil {
			dbFail(w, err)
			return
		}
	}
	app.accountCookie(w, "share_account", "", -1)
	w.WriteHeader(204)
}

// PostgreSQL locks the challenge row. A concurrent or replayed request cannot replace its Telegram ID.
func (app *application) bindTelegram(ctx context.Context, code string, user telegramUser) bool {
	if !verificationCodePattern.MatchString(code) {
		return false
	}
	hash := app.digest("telegram-code", code)
	username := strings.ToLower(user.Username)
	var bound bool
	err := app.db.QueryRow(ctx, `UPDATE telegram_challenges SET
 telegram_id=CASE WHEN expected_username=$2 THEN $3 ELSE telegram_id END,
 verified_username=CASE WHEN expected_username=$2 THEN $2 ELSE verified_username END,
 failures=CASE WHEN expected_username=$2 THEN failures ELSE failures+1 END
 WHERE code_hash=$1 AND expires_at>now() AND failures<5
 AND (telegram_id IS NULL OR (telegram_id=$3 AND expected_username=$2))
 RETURNING telegram_id IS NOT NULL`, hash, username, user.ID).Scan(&bound)
	return err == nil && bound
}
