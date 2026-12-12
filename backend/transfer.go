package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/argon2"
)

type details struct {
	ID          string     `json:"id"`
	Nickname    string     `json:"nickname"`
	Kind        string     `json:"kind"`
	Name        string     `json:"name"`
	Size        int64      `json:"size"`
	State       string     `json:"state"`
	Expires     time.Time  `json:"expires"`
	CodeExpires *time.Time `json:"codeExpires,omitempty"`
	Claims      int        `json:"claims"`
	MaxClaims   int        `json:"maxClaims"`
	AutoApprove bool       `json:"autoApprove"`
}

const detailColumns = "id,nickname,kind,name,size,state,expires_at,code_expires,claims,max_claims,auto_approve"

func (d *details) fields() []any {
	return []any{&d.ID, &d.Nickname, &d.Kind, &d.Name, &d.Size, &d.State, &d.Expires, &d.CodeExpires, &d.Claims, &d.MaxClaims, &d.AutoApprove}
}

type credentials struct {
	Transfer details `json:"transfer"`
	Code     string  `json:"code,omitempty"`
	Link     string  `json:"link,omitempty"`
}

type createOptions struct {
	Nickname    string `json:"nickname"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	Minutes     int    `json:"minutes"`
	Password    string `json:"password"`
	MaxClaims   int    `json:"maxClaims"`
	AutoApprove bool   `json:"autoApprove"`
}

func passwordHash(password string, salt []byte) []byte {
	return append(append([]byte(nil), salt...), argon2.IDKey([]byte(password), salt, 2, 32*1024, 1, 32)...)
}

func verifyPassword(given string, stored []byte) bool {
	if len(stored) != 48 || len(given) > 128 {
		return false
	}
	return subtle.ConstantTimeCompare(passwordHash(given, stored[:16]), stored) == 1
}

func (app *application) create(w http.ResponseWriter, r *http.Request) {
	if !app.allow(w, r, "create", app.client(r), 16, time.Minute) || !app.allow(w, r, "create-all", "all", 90, time.Minute) {
		return
	}
	opts := createOptions{AutoApprove: true}
	if !jsonBody(w, r, &opts) {
		return
	}
	opts.Nickname = strings.ToLower(strings.TrimSpace(opts.Nickname))
	if !nicknamePattern.MatchString(opts.Nickname) {
		fail(w, 400, "nickname")
		return
	}
	if opts.Minutes == 0 {
		opts.Minutes = 1
	}
	switch opts.Minutes {
	case 1, 5, 15:
	default:
		fail(w, 400, "invalid")
		return
	}
	if opts.MaxClaims < 0 || opts.MaxClaims > 100 || len(opts.Password) > 128 || (opts.Password != "" && len(opts.Password) < 8) {
		fail(w, 400, "invalid")
		return
	}
	switch opts.Kind {
	case "file":
		if opts.Size < 1 || opts.Size > app.maxFile {
			fail(w, 413, "size")
			return
		}
		if !validFilename(opts.Name) {
			fail(w, 415, "format")
			return
		}
	case "text":
		opts.Name = "text.txt"
		if opts.Size < 1 || opts.Size > maxText {
			fail(w, 413, "size")
			return
		}
	default:
		fail(w, 400, "invalid")
		return
	}
	var pass []byte
	if opts.Password != "" {
		if !take(w, app.passwords) {
			return
		}
		pass = passwordHash(opts.Password, randomBytes(16))
		<-app.passwords
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	tx, err := app.db.Begin(ctx)
	if err != nil {
		dbFail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(68917402)"); err != nil {
		dbFail(w, err)
		return
	}
	var reserved, pending, total int64
	if err = tx.QueryRow(ctx, `SELECT coalesce(sum(size) FILTER (WHERE kind='file'),0),
  coalesce(sum(size) FILTER (WHERE kind='file' AND state IN ('created','uploading')),0), count(*) FROM transfers`).Scan(&reserved, &pending, &total); err != nil {
		dbFail(w, err)
		return
	}
	if total >= 4000 || (opts.Kind == "file" && (reserved > app.quota-opts.Size || !diskSpace(app.storage, app.reserve+pending+opts.Size))) {
		fail(w, 507, "storage")
		return
	}
	id, owner := hex.EncodeToString(randomBytes(16)), token()
	_, err = tx.Exec(ctx, `INSERT INTO transfers (id,nickname,owner_hash,kind,name,size,state,ttl,expires_at,password_hash,max_claims,auto_approve)
  VALUES ($1,$2,$3,$4,$5,$6,'created',$7,now()+interval '20 minutes',$8,$9,$10)`,
		id, opts.Nickname, app.digest("owner", owner), opts.Kind, opts.Name, opts.Size, opts.Minutes, pass, opts.MaxClaims, opts.AutoApprove)
	if err == nil {
		err = record(ctx, tx, id, "created")
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	send(w, 201, map[string]string{"id": id, "owner": owner})
}

func diskSpace(path string, needed int64) bool {
	var stat syscall.Statfs_t
	return syscall.Statfs(path, &stat) == nil && stat.Bavail*uint64(stat.Bsize) >= uint64(needed)
}

func ownerToken(r *http.Request) string {
	raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || !tokenPattern.MatchString(raw) {
		return ""
	}
	return raw
}

func (app *application) filePath(id string) string { return filepath.Join(app.storage, id+".bin") }
func (app *application) quarantinePath(id string) string {
	return filepath.Join(app.storage, id+".part")
}

func (app *application) upload(w http.ResponseWriter, r *http.Request) {
	id, owner := r.PathValue("id"), ownerToken(r)
	if !idPattern.MatchString(id) || owner == "" {
		fail(w, 404, "not_found")
		return
	}
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		fail(w, 415, "invalid")
		return
	}
	if !app.allow(w, r, "upload", app.client(r), 16, time.Minute) || !take(w, app.uploads) {
		return
	}
	defer func() { <-app.uploads }()
	ctx := r.Context()
	tx, err := app.db.Begin(ctx)
	if err != nil {
		dbFail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	d := details{}
	err = tx.QueryRow(ctx, `UPDATE transfers SET state='uploading',expires_at=now()+interval '15 minutes'
 WHERE id=$1 AND owner_hash=$2 AND state='created' AND expires_at>now() RETURNING `+detailColumns, id, app.digest("owner", owner)).Scan(d.fields()...)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 404, "not_found")
		return
	}
	if err == nil {
		err = record(ctx, tx, id, "uploading")
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	app.notify(id)
	published := false
	defer func() {
		if published {
			return
		}
		background, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		tx, err := app.db.Begin(background)
		if err != nil {
			return
		}
		defer tx.Rollback(background)
		tag, err := tx.Exec(background, `UPDATE transfers SET state='failed',expires_at=least(expires_at,now()+interval '2 minutes')
  WHERE id=$1 AND state IN ('uploading','scanning')`, id)
		if err != nil || tag.RowsAffected() == 0 {
			return
		}
		_ = os.Remove(app.quarantinePath(id))
		_ = os.Remove(app.filePath(id))
		if record(background, tx, id, "failed") == nil && tx.Commit(background) == nil {
			app.notify(id)
		}
	}()

	if r.ContentLength > d.Size {
		fail(w, 413, "size")
		return
	}
	req := http.MaxBytesReader(w, r.Body, d.Size)
	defer req.Close()
	var body, checksum string
	if d.Kind == "text" {
		data, err := io.ReadAll(req) // The declared size was capped at 64 KiB before reservation.
		if err != nil || int64(len(data)) != d.Size {
			fail(w, 400, "size")
			return
		}
		if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
			fail(w, 415, "format")
			return
		}
		body = string(data)
		sum := sha256.Sum256(data)
		checksum = hex.EncodeToString(sum[:])
	} else {
		target := app.quarantinePath(id)
		file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			fail(w, 507, "storage")
			return
		}
		hash := sha256.New()
		n, copyErr := io.CopyBuffer(io.MultiWriter(file, hash), req, make([]byte, 64<<10))
		if copyErr != nil || n != d.Size {
			file.Close()
			fail(w, 400, "size")
			return
		}
		syncErr := file.Sync()
		closeErr := file.Close()
		if syncErr != nil || closeErr != nil {
			fail(w, 507, "storage")
			return
		}
		if err := checkFormat(target, d.Name); err != nil {
			fail(w, 415, "format")
			return
		}
		checksum = hex.EncodeToString(hash.Sum(nil))
		if err := app.enterScan(ctx, id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				fail(w, 404, "not_found")
			} else {
				dbFail(w, err)
			}
			return
		}
		wait, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		select {
		case app.scans <- struct{}{}:
		case <-wait.Done():
			fail(w, 503, "scanner")
			return
		}
		err = scanFile(wait, app.scanner, target)
		<-app.scans
		if errors.Is(err, errThreat) {
			fail(w, 422, "blocked")
			return
		}
		if err != nil {
			slog.Warn("scan incomplete", "type", errorType(err))
			fail(w, 503, "scanner")
			return
		}
	}
	result, err := app.publish(ctx, id, owner, body, checksum, d.Kind)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 404, "not_found")
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	published = true
	app.notify(id)
	send(w, 200, result)
}

func (app *application) enterScan(ctx context.Context, id string) error {
	tx, err := app.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE transfers SET state='scanning',expires_at=now()+interval '65 seconds'
 WHERE id=$1 AND state='uploading' AND expires_at>now()`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	if err := record(ctx, tx, id, "scanning"); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	app.notify(id)
	return nil
}

func (app *application) mint(ctx context.Context, tx pgx.Tx, d details) (string, error) {
	// UUIDs and link tokens are random. The shorter code uses a unique database index and retries collisions.
	for range 10 {
		value, err := rand.Int(rand.Reader, big.NewInt(1000000))
		if err != nil {
			return "", err
		}
		code := fmt.Sprintf("%06d", value.Int64())
		save, err := tx.Begin(ctx)
		if err != nil {
			return "", err
		}
		_, err = save.Exec(ctx, `UPDATE transfers SET code_hash=$2, code_expires=least(expires_at,now()+interval '15 minutes') WHERE id=$1`,
			d.ID, app.digest("code", d.Nickname+"\x00"+code))
		if err == nil {
			return code, save.Commit(ctx)
		}
		_ = save.Rollback(ctx)
		var pgError *pgconn.PgError
		if !errors.As(err, &pgError) || pgError.ConstraintName != "transfers_code" {
			return "", err
		}
	}
	return "", errors.New("unable to assign a unique code")
}

func (app *application) publish(ctx context.Context, id, owner, body, checksum, kind string) (credentials, error) {
	result := credentials{}
	tx, err := app.db.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	state := "uploading"
	if kind == "file" {
		state = "scanning"
	}
	err = tx.QueryRow(ctx, `UPDATE transfers SET state='ready', expires_at=now()+make_interval(mins=>ttl),
 sha256=$4,body=nullif($5,'') WHERE id=$1 AND owner_hash=$2 AND state=$3 AND expires_at>now() RETURNING `+detailColumns,
		id, app.digest("owner", owner), state, checksum, body).Scan(result.Transfer.fields()...)
	if err != nil {
		return result, err
	}
	if kind == "file" {
		if err = os.Rename(app.quarantinePath(id), app.filePath(id)); err != nil {
			return result, err
		}
		dir, err := os.Open(app.storage)
		if err != nil {
			return result, err
		}
		err = dir.Sync()
		_ = dir.Close()
		if err != nil {
			return result, err
		}
	}
	result.Link, err = app.assignLink(ctx, tx, id, false)
	if err == nil {
		result.Code, err = app.mint(ctx, tx, result.Transfer)
	}
	if err == nil {
		err = tx.QueryRow(ctx, "SELECT code_expires FROM transfers WHERE id=$1", id).Scan(&result.Transfer.CodeExpires)
	}
	if err == nil {
		err = record(ctx, tx, id, "ready")
	}
	if err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO daily_transfers(day,ready_count) VALUES ($1::text::date,1)
 ON CONFLICT(day) DO UPDATE SET ready_count=daily_transfers.ready_count+1`, analyticsDay())
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	return result, err
}

type eventEntry struct {
	Type      string    `json:"type"`
	At        time.Time `json:"at"`
	Recipient string    `json:"recipient,omitempty"`
	IP        string    `json:"ip,omitempty"`
}

type eventWriter interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func record(ctx context.Context, tx eventWriter, id, event string) error {
	return recordEvent(ctx, tx, id, event, "", "")
}

func recordRecipient(ctx context.Context, tx eventWriter, id, recipient, ip string) error {
	return recordEvent(ctx, tx, id, "sent", recipient, ip)
}

func recordEvent(ctx context.Context, tx eventWriter, id, event, recipient, ip string) error {
	_, err := tx.Exec(ctx, `INSERT INTO events(transfer_id,event,recipient,recipient_ip) VALUES ($1,$2,$3,$4)`, id, event, recipient, ip)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM events WHERE transfer_id=$1 AND id < coalesce(
  (SELECT id FROM events WHERE transfer_id=$1 ORDER BY id DESC OFFSET 99 LIMIT 1),0)`, id)
	return err
}

func (app *application) notify(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	defer cancel()
	_ = app.redis.Publish(ctx, "share:event:"+id, "updated").Err()
}
