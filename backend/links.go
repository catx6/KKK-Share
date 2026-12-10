package main

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
)

const shortLinkWindow = 15 * time.Minute
const shortLinkMisses = 10

var shortLinkPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8}$`)

func (app *application) assignLink(ctx context.Context, tx pgx.Tx, id string, rotate bool) (string, error) {
	generationDelta := 0
	if rotate {
		generationDelta = 1
	}
	for range 10 {
		value := base64.RawURLEncoding.EncodeToString(randomBytes(6))
		save, err := tx.Begin(ctx)
		if err != nil {
			return "", err
		}
		_, err = save.Exec(ctx, `UPDATE transfers SET link_hash=$2,generation=generation+$3 WHERE id=$1`,
			id, app.digest("link", value), generationDelta)
		if err == nil {
			return value, save.Commit(ctx)
		}
		_ = save.Rollback(ctx)
		var constraint *pgconn.PgError
		if !errors.As(err, &constraint) || constraint.ConstraintName != "transfers_link_hash_key" {
			return "", err
		}
	}
	return "", errors.New("unable to assign a unique short link")
}

func (app *application) shortLinkAllowed(w http.ResponseWriter, r *http.Request) bool {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	key := "share:short-link:" + app.digest("rate", app.client(r))
	count, err := app.redis.Get(ctx, key).Int64()
	if errors.Is(err, redis.Nil) {
		return true
	}
	if err != nil {
		fail(w, 503, "services")
		return false
	}
	if count >= shortLinkMisses {
		app.throttled.Add(1)
		w.Header().Set("Retry-After", "900")
		fail(w, 429, "rate")
		return false
	}
	return true
}

func (app *application) shortLinkMiss(w http.ResponseWriter, r *http.Request) {
	if app.allow(w, r, "short-link", app.client(r), shortLinkMisses, shortLinkWindow) {
		fail(w, 404, "not_found")
	}
}

func (app *application) openShortLink(w http.ResponseWriter, r *http.Request) {
	value := r.PathValue("alias")
	if !shortLinkPattern.MatchString(value) {
		http.NotFound(w, r)
		return
	}
	if !app.shortLinkAllowed(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	var id string
	var generation int
	var password []byte
	err := app.db.QueryRow(ctx, lookupAccess, app.digest("link", value), "").Scan(&id, &generation, &password)
	if errors.Is(err, pgx.ErrNoRows) {
		app.shortLinkMiss(w, r)
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	if app.shortLinkAllowed(w, r) {
		serveIndex(w, r)
	}
}
