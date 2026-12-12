package main

import (
	"context"
	"encoding/hex"
	"errors"
	"mime"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type accessRequest struct {
	Nickname  string `json:"nickname"`
	Code      string `json:"code"`
	Link      string `json:"link"`
	Password  string `json:"password"`
	Recipient string `json:"recipient"`
}

const lookupAccess = `SELECT id,generation,password_hash FROM transfers
 WHERE state='ready' AND expires_at>now() AND (max_claims=0 OR claims<max_claims)
 AND (($1<>'' AND link_hash=$1) OR ($2<>'' AND code_hash=$2 AND code_expires>now()))`

func (app *application) receive(w http.ResponseWriter, r *http.Request) {
	var req accessRequest
	if !jsonBody(w, r, &req) {
		return
	}
	req.Recipient = strings.TrimSpace(req.Recipient)
	if req.Recipient != "" && !nicknamePattern.MatchString(req.Recipient) {
		fail(w, 400, "nickname")
		return
	}
	var link, code string
	short := shortLinkPattern.MatchString(req.Link)
	client := app.client(r)
	if !app.allow(w, r, "receive", client, 35, time.Minute) || !app.allow(w, r, "receive-all", "all", 300, time.Minute) {
		return
	}
	if req.Link != "" {
		if !short && !tokenPattern.MatchString(req.Link) {
			fail(w, 404, "not_found")
			return
		}
		if short && !app.shortLinkAllowed(w, r) {
			return
		}
		link = app.digest("link", req.Link)
	} else {
		req.Nickname = strings.ToLower(strings.TrimSpace(req.Nickname))
		req.Code = strings.NewReplacer(" ", "", "-", "").Replace(req.Code)
		if !nicknamePattern.MatchString(req.Nickname) || !codePattern.MatchString(req.Code) {
			fail(w, 400, "invalid")
			return
		}
		if !app.allow(w, r, "code-ip", client, 5, time.Minute) || !app.allow(w, r, "code-name", req.Nickname, 24, time.Minute) {
			return
		}
		code = app.digest("code", req.Nickname+"\x00"+req.Code)
	}
	var id string
	var generation int
	var password []byte
	ctx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
	defer cancel()
	err := app.db.QueryRow(ctx, lookupAccess, link, code).Scan(&id, &generation, &password)
	if errors.Is(err, pgx.ErrNoRows) {
		if short {
			app.shortLinkMiss(w, r)
		} else {
			fail(w, 404, "not_found")
		}
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	if short && !app.shortLinkAllowed(w, r) {
		return
	}
	if len(password) > 0 {
		if req.Password == "" {
			fail(w, 401, "password_required")
			return
		}
		if !app.allow(w, r, "password", id, 10, time.Minute) || !take(w, app.passwords) {
			return
		}
		valid := verifyPassword(req.Password, password)
		<-app.passwords
		if !valid {
			fail(w, 401, "password_wrong")
			return
		}
	}
	tx, err := app.db.Begin(ctx)
	if err != nil {
		dbFail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	var d details
	err = tx.QueryRow(ctx, `SELECT `+detailColumns+` FROM transfers WHERE id=$1 AND generation=$2 AND state='ready'
  AND expires_at>now() AND (max_claims=0 OR claims<max_claims)
  AND (($3<>'' AND link_hash=$3) OR ($4<>'' AND code_hash=$4 AND code_expires>now())) FOR UPDATE`, id, generation, link, code).Scan(d.fields()...)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 404, "not_found")
		return
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	var sessions int
	err = tx.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE transfer_id=$1 AND generation=$2 AND expires_at>now()`, id, generation).Scan(&sessions)
	if err != nil {
		dbFail(w, err)
		return
	}
	if sessions >= 100 {
		fail(w, 429, "rate")
		return
	}
	raw := token()
	var approvalID string
	if !d.AutoApprove {
		approvalID = hex.EncodeToString(randomBytes(16))
	}
	_, err = tx.Exec(ctx, `INSERT INTO sessions(token_hash,transfer_id,generation,expires_at,recipient,approved,approval_id,network_prefix)
  VALUES($1,$2,$3,least($4,now()+interval '10 minutes'),$5,$6,nullif($7,''),$8)`,
		app.digest("session", raw), id, generation, d.Expires, req.Recipient, d.AutoApprove, approvalID, maskedIP(client))
	if err == nil {
		err = record(ctx, tx, id, "access")
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	app.notify(id)
	app.sessionCookie(w, id, raw, 600)
	sendReception(w, d, d.AutoApprove)
}

func sendReception(w http.ResponseWriter, d details, approved bool) {
	if !approved {
		send(w, 200, struct {
			ID      string    `json:"id"`
			Expires time.Time `json:"expires"`
			Pending bool      `json:"pending"`
		}{d.ID, d.Expires, true})
		return
	}
	d.CodeExpires = nil
	d.Claims = 0
	d.MaxClaims = 0
	d.AutoApprove = false
	send(w, 200, d)
}

func (app *application) receiveStatus(w http.ResponseWriter, r *http.Request) {
	id, hash := app.session(r)
	if hash == "" {
		fail(w, 404, "not_found")
		return
	}
	if !app.allow(w, r, "receive-status", app.client(r), 120, time.Minute) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var d details
	var approved bool
	err := app.db.QueryRow(ctx, `SELECT `+detailColumns+`,s.approved FROM transfers
 JOIN LATERAL (SELECT approved,claimed FROM sessions WHERE transfer_id=transfers.id
  AND generation=transfers.generation AND token_hash=$2 AND expires_at>now()) s ON true
 WHERE transfers.id=$1 AND state='ready' AND transfers.expires_at>now()
 AND (s.claimed OR max_claims=0 OR claims<max_claims)`,
		id, hash).Scan(append(d.fields(), &approved)...)
	if err != nil {
		claimError(w, err)
		return
	}
	sendReception(w, d, approved)
}

func (app *application) sessionCookie(w http.ResponseWriter, id, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: "share_" + id, Value: value, Path: "/api/", HttpOnly: true,
		Secure: app.origin.Scheme == "https", SameSite: http.SameSiteStrictMode, MaxAge: age})
}

func (app *application) session(r *http.Request) (string, string) {
	id := r.PathValue("id")
	if !idPattern.MatchString(id) {
		return "", ""
	}
	cookie, err := r.Cookie("share_" + id)
	if err != nil || !tokenPattern.MatchString(cookie.Value) {
		return id, ""
	}
	return id, app.digest("session", cookie.Value)
}

func (app *application) closeSession(w http.ResponseWriter, r *http.Request) {
	id, hash := app.session(r)
	if id == "" {
		fail(w, 404, "not_found")
		return
	}
	if hash != "" {
		tag, err := app.db.Exec(r.Context(), `DELETE FROM sessions WHERE transfer_id=$1 AND token_hash=$2`, id, hash)
		if err != nil {
			dbFail(w, err)
			return
		}
		if tag.RowsAffected() > 0 {
			app.notify(id)
		}
	}
	app.sessionCookie(w, id, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

var errClaimed = errors.New("transfer allowance exhausted")
var errApproval = errors.New("waiting for sender approval")

// The caller commits after its content is available. The transfer lock serializes simultaneous first claims.
func claim(ctx context.Context, tx pgx.Tx, id, hash, kind string, d *details) error {
	var generation int
	err := tx.QueryRow(ctx, `SELECT `+detailColumns+`,generation FROM transfers
  WHERE id=$1 AND kind=$2 AND state='ready' AND expires_at>now() FOR UPDATE`, id, kind).Scan(append(d.fields(), &generation)...)
	if err != nil {
		return err
	}
	var existing, approved bool
	err = tx.QueryRow(ctx, `SELECT claimed,approved FROM sessions WHERE token_hash=$1 AND transfer_id=$2
  AND generation=$3 AND expires_at>now() FOR UPDATE`, hash, id, generation).Scan(&existing, &approved)
	if err != nil {
		return err
	}
	if !approved {
		return errApproval
	}
	if existing {
		return nil
	}
	if d.MaxClaims > 0 && d.Claims >= d.MaxClaims {
		return errClaimed
	}
	if _, err = tx.Exec(ctx, `UPDATE sessions SET claimed=true WHERE token_hash=$1`, hash); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE transfers SET claims=claims+1 WHERE id=$1`, id)
	return err
}

func claimError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		fail(w, 404, "not_found")
	case errors.Is(err, errApproval):
		fail(w, 403, "approval_required")
	case errors.Is(err, errClaimed):
		fail(w, 410, "used")
	default:
		dbFail(w, err)
	}
}

func (app *application) textContent(w http.ResponseWriter, r *http.Request) {
	id, hash := app.session(r)
	if hash == "" {
		fail(w, 404, "not_found")
		return
	}
	if !app.allow(w, r, "text", app.client(r), 40, time.Minute) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	tx, err := app.db.Begin(ctx)
	if err != nil {
		dbFail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	d := details{}
	if err = claim(ctx, tx, id, hash, "text", &d); err != nil {
		claimError(w, err)
		return
	}
	var body string
	err = tx.QueryRow(ctx, `SELECT body FROM transfers WHERE id=$1`, id).Scan(&body)
	if err == nil {
		err = record(ctx, tx, id, "text")
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	app.notify(id)
	send(w, 200, map[string]string{"text": body})
}

func (app *application) download(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		fail(w, 405, "invalid")
		return
	}
	id, hash := app.session(r)
	if hash == "" {
		fail(w, 404, "not_found")
		return
	}
	if !app.allow(w, r, "download", app.client(r), 45, time.Minute) || !take(w, app.downloads) {
		return
	}
	defer func() { <-app.downloads }()
	ctx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
	defer cancel()
	tx, err := app.db.Begin(ctx)
	if err != nil {
		dbFail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	d := details{}
	if err = claim(ctx, tx, id, hash, "file", &d); err != nil {
		claimError(w, err)
		return
	}
	if !validRange(r.Header.Get("Range"), d.Size) {
		w.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(d.Size, 10))
		fail(w, 416, "invalid")
		return
	}
	file, err := os.Open(app.filePath(id))
	if err != nil {
		fail(w, 404, "not_found")
		return
	}
	defer file.Close()
	var recipient string
	err = tx.QueryRow(ctx, "SELECT recipient FROM sessions WHERE token_hash=$1", hash).Scan(&recipient)
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	app.notify(id)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.Name}))
	w.Header().Set("Content-Type", "application/octet-stream")
	tracker := &downloadLog{ResponseWriter: w}
	http.ServeContent(tracker, r, d.Name, time.Time{}, file)
	expected, _ := strconv.ParseInt(w.Header().Get("Content-Length"), 10, 64)
	if expected > 0 && tracker.bytes == expected && r.Context().Err() == nil && (tracker.status == 0 || tracker.status == 200 || tracker.status == 206) {
		app.servedFiles.Add(1)
		if tracker.status == 206 {
			return
		}
		eventCtx, done := context.WithTimeout(context.Background(), 3*time.Second)
		defer done()
		if recordRecipient(eventCtx, app.db, id, recipient, maskedIP(app.client(r))) == nil {
			app.notify(id)
		}
	}
}

func validRange(value string, size int64) bool {
	if value == "" {
		return true
	}
	positions, ok := strings.CutPrefix(value, "bytes=")
	if !ok {
		return false
	}
	from, to, ok := strings.Cut(positions, "-")
	if !ok {
		return false
	}
	if from == "" {
		n, err := strconv.ParseUint(to, 10, 63)
		return err == nil && n > 0
	}
	start, err := strconv.ParseUint(from, 10, 63)
	if err != nil || start >= uint64(size) {
		return false
	}
	if to == "" {
		return true
	}
	end, err := strconv.ParseUint(to, 10, 63)
	return err == nil && end >= start
}

type downloadLog struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *downloadLog) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *downloadLog) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	w.bytes += int64(n)
	return n, err
}

func (app *application) report(w http.ResponseWriter, r *http.Request) {
	id, hash := app.session(r)
	if hash == "" {
		fail(w, 404, "not_found")
		return
	}
	if !app.allow(w, r, "report", app.client(r), 5, time.Hour) {
		return
	}
	var input struct {
		Reason string `json:"reason"`
	}
	if !jsonBody(w, r, &input) {
		return
	}
	switch input.Reason {
	case "malware", "illegal", "other":
	default:
		fail(w, 400, "invalid")
		return
	}
	tag, err := app.db.Exec(r.Context(), `INSERT INTO abuse_reports(transfer_id,reason)
 SELECT t.id,$3 FROM transfers t JOIN sessions s ON t.id=s.transfer_id
 WHERE t.id=$1 AND s.token_hash=$2 AND s.generation=t.generation AND s.expires_at>now() AND s.approved
 ON CONFLICT(transfer_id) DO UPDATE SET reason=abuse_reports.reason`, id, hash, input.Reason)
	if err != nil {
		dbFail(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		fail(w, 404, "not_found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func maskedIP(value string) string {
	address, err := netip.ParseAddr(value)
	if err != nil {
		return ""
	}
	address = address.Unmap()
	bits := 48
	if address.Is4() {
		bits = 24
	}
	return netip.PrefixFrom(address, bits).Masked().String()
}
