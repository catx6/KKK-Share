package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type approvalRequest struct {
	ID        string `json:"id"`
	Recipient string `json:"recipient,omitempty"`
}

type snapshot struct {
	Transfer  details           `json:"transfer"`
	Events    []eventEntry      `json:"events"`
	Approvals []approvalRequest `json:"approvals"`
}

func (app *application) ownerSnapshot(ctx context.Context, id, owner string) (snapshot, error) {
	result := snapshot{Events: []eventEntry{}}
	err := app.db.QueryRow(ctx, `SELECT `+detailColumns+` FROM transfers WHERE id=$1 AND owner_hash=$2`, id, app.digest("owner", owner)).Scan(result.Transfer.fields()...)
	if err != nil {
		return result, err
	}
	rows, err := app.db.Query(ctx, `SELECT event,occurred_at,recipient,recipient_ip FROM events WHERE transfer_id=$1 AND event='sent' ORDER BY id DESC LIMIT 20`, id)
	if err != nil {
		return result, err
	}
	result.Events, err = pgx.CollectRows(rows, pgx.RowToStructByPos[eventEntry])
	if err != nil {
		return result, err
	}
	rows, err = app.db.Query(ctx, `SELECT s.approval_id,s.recipient FROM sessions s JOIN transfers t ON t.id=s.transfer_id
 WHERE t.id=$1 AND t.state='ready' AND t.expires_at>now() AND s.generation=t.generation
 AND s.expires_at>now() AND NOT s.approved AND s.approval_id IS NOT NULL ORDER BY s.approval_id`, id)
	if err != nil {
		return result, err
	}
	result.Approvals, err = pgx.CollectRows(rows, pgx.RowToStructByPos[approvalRequest])
	return result, err
}

func (app *application) events(w http.ResponseWriter, r *http.Request) {
	id, owner := r.PathValue("id"), ownerToken(r)
	if !idPattern.MatchString(id) || owner == "" {
		fail(w, 404, "not_found")
		return
	}
	if !app.allow(w, r, "events", app.client(r), 36, time.Minute) || !take(w, app.streams) {
		return
	}
	defer func() { <-app.streams }()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	subscription := app.redis.Subscribe(ctx, "share:event:"+id)
	defer subscription.Close()
	events := subscription.Channel()
	s, err := app.ownerSnapshot(ctx, id, owner)
	if err != nil {
		claimError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	write := func(state snapshot) bool {
		_ = controller.SetWriteDeadline(time.Now().Add(8 * time.Second))
		event, err := json.Marshal(state)
		if err != nil {
			return false
		}
		if _, err = fmt.Fprintf(w, "data: %s\n\n", event); err != nil {
			return false
		}
		return controller.Flush() == nil
	}
	if !write(s) {
		return
	}
	timer := time.NewTicker(15 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case _, ok := <-events:
			if !ok {
				events = nil
			}
		}
		s, err = app.ownerSnapshot(ctx, id, owner)
		if err != nil || !write(s) || s.Transfer.State == "deleted" || s.Transfer.State == "failed" {
			return
		}
	}
}

func (app *application) manage(w http.ResponseWriter, r *http.Request) {
	id, owner := r.PathValue("id"), ownerToken(r)
	if !idPattern.MatchString(id) || owner == "" {
		fail(w, 404, "not_found")
		return
	}
	if !app.allow(w, r, "manage", app.client(r), 30, time.Minute) {
		return
	}
	var req struct {
		Action      string `json:"action"`
		Request     string `json:"request,omitempty"`
		AutoApprove *bool  `json:"autoApprove,omitempty"`
	}
	if !jsonBody(w, r, &req) {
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
	result := credentials{}
	err = tx.QueryRow(ctx, `SELECT `+detailColumns+` FROM transfers WHERE id=$1 AND owner_hash=$2
  AND state IN ('ready','paused') AND expires_at>now() FOR UPDATE`, id, app.digest("owner", owner)).Scan(result.Transfer.fields()...)
	if err != nil {
		claimError(w, err)
		return
	}
	switch req.Action {
	case "approve":
		if !idPattern.MatchString(req.Request) || result.Transfer.State != "ready" {
			fail(w, 400, "invalid")
			return
		}
		tag, approveErr := tx.Exec(ctx, `UPDATE sessions s SET approved=true FROM transfers t
 WHERE s.transfer_id=$1 AND s.approval_id=$2 AND s.expires_at>now()
 AND t.id=s.transfer_id AND s.generation=t.generation`, id, req.Request)
		if approveErr == nil && tag.RowsAffected() == 0 {
			fail(w, 404, "not_found")
			return
		}
		err = approveErr
	case "approval-mode":
		if req.AutoApprove == nil {
			fail(w, 400, "invalid")
			return
		}
		_, err = tx.Exec(ctx, "UPDATE transfers SET auto_approve=$2 WHERE id=$1", id, *req.AutoApprove)
		if err == nil && *req.AutoApprove {
			_, err = tx.Exec(ctx, `UPDATE sessions s SET approved=true FROM transfers t
 WHERE s.transfer_id=$1 AND NOT s.approved AND s.expires_at>now()
 AND t.id=s.transfer_id AND s.generation=t.generation`, id)
		}
	case "code":
		result.Code, err = app.mint(ctx, tx, result.Transfer)
	case "link":
		result.Link, err = app.assignLink(ctx, tx, id, true)
	case "revoke":
		_, err = tx.Exec(ctx, `UPDATE transfers SET generation=generation+1,link_hash=NULL,code_hash=NULL,code_expires=NULL WHERE id=$1`, id)
	case "pause":
		_, err = tx.Exec(ctx, `UPDATE transfers SET state='paused',generation=generation+1 WHERE id=$1`, id)
	case "resume":
		_, err = tx.Exec(ctx, `UPDATE transfers SET state='ready' WHERE id=$1`, id)
	default:
		fail(w, 400, "invalid")
		return
	}
	if err == nil {
		err = record(ctx, tx, id, req.Action)
	}
	if err == nil {
		err = tx.QueryRow(ctx, `SELECT `+detailColumns+` FROM transfers WHERE id=$1`, id).Scan(result.Transfer.fields()...)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		dbFail(w, err)
		return
	}
	app.notify(id)
	send(w, 200, result)
}

func (app *application) delete(w http.ResponseWriter, r *http.Request) {
	id, owner := r.PathValue("id"), ownerToken(r)
	if !idPattern.MatchString(id) || owner == "" {
		fail(w, 404, "not_found")
		return
	}
	if !app.allow(w, r, "manage", app.client(r), 30, time.Minute) {
		return
	}
	tag, err := app.db.Exec(r.Context(), `UPDATE transfers SET state='deleted',body=NULL,code_hash=NULL,link_hash=NULL,
  expires_at=now(),generation=generation+1 WHERE id=$1 AND owner_hash=$2`, id, app.digest("owner", owner))
	if err != nil {
		dbFail(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		fail(w, 404, "not_found")
		return
	}
	app.notify(id)
	app.purge(r.Context(), id)
	w.WriteHeader(http.StatusNoContent)
}

func (app *application) purge(ctx context.Context, id string) {
	if !idPattern.MatchString(id) {
		return
	}
	tx, err := app.db.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	var expired bool
	err = tx.QueryRow(ctx, "SELECT expires_at<=clock_timestamp() FROM transfers WHERE id=$1 FOR UPDATE", id).Scan(&expired)
	if (err != nil && !errors.Is(err, pgx.ErrNoRows)) || (err == nil && !expired) {
		return
	}
	for _, file := range []string{app.filePath(id), app.quarantinePath(id)} {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("storage cleanup failed", "type", errorType(err))
			return
		}
	}
	_, err = tx.Exec(ctx, "DELETE FROM transfers WHERE id=$1", id)
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		slog.Warn("metadata cleanup failed", "type", errorType(err))
	}
}

func (app *application) cleanupLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			batch, cancel := context.WithTimeout(ctx, 15*time.Second)
			app.cleanup(batch)
			cancel()
		}
	}
}

func (app *application) cleanup(ctx context.Context) {
	rows, err := app.db.Query(ctx, `SELECT id FROM transfers WHERE expires_at<=now() ORDER BY expires_at LIMIT 150`)
	if err != nil {
		slog.Warn("cleanup query failed", "type", errorType(err))
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err == nil {
		for _, id := range ids {
			app.purge(ctx, id)
		}
	}
	if _, err := app.db.Exec(ctx, `DELETE FROM sessions WHERE token_hash IN (SELECT token_hash FROM sessions WHERE expires_at<=now() LIMIT 300)`); err != nil {
		slog.Warn("session cleanup failed", "type", errorType(err))
	}
	for _, query := range []string{
		`DELETE FROM telegram_challenges WHERE browser_hash IN (SELECT browser_hash FROM telegram_challenges WHERE expires_at<=now() LIMIT 300)`,
		`DELETE FROM account_sessions WHERE token_hash IN (SELECT token_hash FROM account_sessions WHERE expires_at<=now() LIMIT 300)`,
	} {
		if _, err := app.db.Exec(ctx, query); err != nil {
			slog.Warn("account cleanup failed", "type", errorType(err))
		}
	}
	if _, err := app.db.Exec(ctx, `DELETE FROM site_visitors WHERE (day,visitor_hash) IN
 (SELECT day,visitor_hash FROM site_visitors WHERE day<$1::text::date-364 LIMIT 3000)`, analyticsDay()); err != nil {
		slog.Warn("analytics cleanup failed", "type", errorType(err))
	}
	directory, err := os.Open(app.storage)
	if err != nil {
		return
	}
	defer directory.Close()
	for ctx.Err() == nil {
		entries, _ := directory.ReadDir(256)
		if len(entries) == 0 {
			break
		}
		for _, entry := range entries {
			id, ext, ok := strings.Cut(entry.Name(), ".")
			if !ok || (ext != "bin" && ext != "part") || !idPattern.MatchString(id) {
				continue
			}
			info, err := entry.Info()
			if err != nil || !info.Mode().IsRegular() || time.Since(info.ModTime()) < 20*time.Minute {
				continue
			}
			var exists bool
			err = app.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM transfers WHERE id=$1)`, id).Scan(&exists)
			if err == nil && !exists {
				app.purge(ctx, id)
			}
		}
	}
}

func (app *application) listReports(ctx context.Context) error {
	rows, err := app.db.Query(ctx, `SELECT transfer_id,reason,created_at FROM abuse_reports ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, reason string
		var date time.Time
		if err := rows.Scan(&id, &reason, &date); err != nil {
			return err
		}
		fmt.Printf("%s %s %s\n", id, reason, date.Format(time.RFC3339))
	}
	return rows.Err()
}

func (app *application) moderate(ctx context.Context, id string) error {
	if !idPattern.MatchString(id) {
		return errors.New("invalid moderation ID")
	}
	tag, err := app.db.Exec(ctx, `UPDATE transfers SET state='deleted',body=NULL,code_hash=NULL,link_hash=NULL,
 expires_at=now(),generation=generation+1 WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	app.purge(ctx, id)
	return nil
}
