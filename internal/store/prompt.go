package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A prompt competes with long-running imports on SQLite's single writer.
// Reserve only this session while recalling. A process exit releases the
// reservation, and cancellation before delivery never consumes the prompt.
type PromptTurn struct {
	store                  *Store
	session, hash, receipt string
	lock                   *os.File
	pending                *promptReceipt
	Injected               map[string]bool
}

// A contended write leaves just a hash and bounded IDs. No prompt, memory
// body, project path or clear-text session identifier goes to this file.
type promptReceipt struct {
	Hash string   `json:"hash"`
	IDs  []string `json:"ids"`
}

func receiptPath(home, session string) string {
	sum := sha256.Sum256([]byte(session))
	return filepath.Join(home, "prompt-"+hex.EncodeToString(sum[:16])+".json")
}

// BeginPrompt returns nil for a concurrent turn or an acknowledged retry.
func (s *Store) BeginPrompt(ctx context.Context, session, hash string) (*PromptTurn, error) {
	t := &PromptTurn{store: s, session: session, hash: hash, Injected: make(map[string]bool)}
	if session == "" || hash == "" {
		return t, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := lockPrompt(s.homeDir, sha256.Sum256([]byte(session)))
	if err != nil || file == nil {
		return nil, err
	}
	t.lock = file
	var prev, ids string
	err = s.db.QueryRowContext(ctx, `SELECT last_prompt_hash,injected_fact_ids FROM inject_state WHERE session_id=?`, session).Scan(&prev, &ids)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Close()
		return nil, err
	}
	for id := range splitIDSet(ids) {
		t.Injected[id] = true
	}
	t.receipt = receiptPath(s.homeDir, session)
	if data, err := os.ReadFile(t.receipt); err == nil {
		var pending promptReceipt
		if json.Unmarshal(data, &pending) == nil {
			t.pending = &pending
			prev = pending.Hash
			for _, id := range pending.IDs {
				t.Injected[id] = true
			}
		} else if err := os.Remove(t.receipt); err != nil {
			t.Close()
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Close()
		return nil, err
	}
	if prev == hash {
		if t.pending != nil {
			t.reconcile(ctx)
		}
		t.Close()
		return nil, nil
	}
	return t, nil
}

// A duplicate prompt already has a durable receipt. Other sessions may be
// folding their receipts into the same WAL at the same instant. Retry just
// that local write within the caller's budget. Never re-offer the response
// or replace an acknowledged receipt while the database is still busy.
func (t *PromptTurn) reconcile(ctx context.Context) {
	// Only cap the backoff. An extra deadline interrupting SQLite after
	// COMMIT can leave the already persisted receipt on disk.
	wait, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	r := t.pending
	r.IDs = t.mergeIDs(nil)
	for delay := time.Millisecond; ; delay = min(delay*2, 4*time.Millisecond) {
		release, err := receiptWriteSlot(wait, t.store.homeDir)
		if err != nil {
			return
		}
		err = t.commit(ctx, r, true)
		if release != nil {
			release()
		}
		if err != nil || t.pending == nil {
			return
		}
		select {
		case <-wait.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (t *PromptTurn) Close() {
	if t.lock != nil {
		t.lock.Close()
		t.lock = nil
	}
}

func (t *PromptTurn) Deferred() bool { return t.pending != nil }

// Sync can be the next consumer when a busy prompt was the last turn of
// the session. Reconcile under the same reservation as a foreground retry.
func (s *Store) FlushPromptReceipts(ctx context.Context, sessions []string) {
	for _, sid := range sessions {
		if ctx.Err() != nil {
			return
		}
		data, err := os.ReadFile(receiptPath(s.homeDir, sid))
		if err != nil {
			continue
		}
		var r promptReceipt
		if json.Unmarshal(data, &r) != nil || r.Hash == "" {
			continue
		}
		turn, _ := s.BeginPrompt(ctx, sid, r.Hash)
		if turn != nil {
			// A new prompt already superseded the receipt.
			turn.Close()
		}
	}
}

// Publish reserves the receipt path before offering the response. Only the
// chosen response may finalize its receipt, even if the CLI exits during the
// SQLite update. The caller must run confirm once before returning success.
func (t *PromptTurn) Publish(ctx context.Context, ids []string, offer func(confirm func() bool) bool) bool {
	if ctx.Err() != nil {
		return false
	}
	if t.lock == nil {
		return offer(func() bool { return true })
	}
	next := &promptReceipt{Hash: t.hash, IDs: t.mergeIDs(ids)}
	if !t.offerReceipt(ctx, next, offer) {
		return false
	}
	t.pending = next
	// A burst of new WAL writers slows down the remaining Windows openers.
	// The confirmed receipt already protects delivery. Only queued prompts
	// leave it for the next turn or the consolidator to fold into SQLite.
	if !t.store.promptQueued {
		_ = t.commit(ctx, next, true)
	}
	return true
}

func (t *PromptTurn) offerReceipt(ctx context.Context, r *promptReceipt, offer func(func() bool) bool) bool {
	data, err := json.Marshal(r)
	if err != nil {
		return false
	}
	// A first receipt can reserve its final name exclusively. An empty
	// file left by a killed process is inert and recovered by BeginPrompt.
	var f *os.File
	replace := t.pending != nil
	if replace {
		f, err = os.CreateTemp(t.store.homeDir, ".prompt-*")
	} else {
		f, err = os.OpenFile(t.receipt, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	}
	if err != nil {
		return false
	}
	accepted := false
	defer func() {
		if !replace {
			_ = f.Close()
		}
		if !accepted {
			_ = os.Remove(f.Name())
		}
	}()
	// Keep an earlier undelivered-to-SQLite receipt intact until the new
	// response wins. Prepare all temporary data before the deadline check.
	if replace {
		_, err = f.Write(data)
		if closeErr := f.Close(); err != nil || closeErr != nil {
			return false
		}
	}
	if ctx.Err() != nil {
		return false
	}
	accepted = offer(func() bool {
		if replace {
			return os.Rename(f.Name(), t.receipt) == nil
		}
		_, err := f.Write(data)
		return err == nil
	})
	return accepted
}

// Complete combines both dedup writes into one. The next prompt in this
// session folds a deferred receipt into the regular ledger, even on a retry.
func (t *PromptTurn) Complete(ctx context.Context, ids []string) error {
	if t.lock == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r := &promptReceipt{Hash: t.hash, IDs: t.mergeIDs(ids)}
	return t.commit(ctx, r, len(ids) > 0 || t.pending != nil)
}

func (t *PromptTurn) mergeIDs(ids []string) []string {
	for _, id := range ids {
		t.Injected[id] = true
	}
	merged := make([]string, 0, len(t.Injected))
	for id := range t.Injected {
		merged = append(merged, id)
	}
	sort.Strings(merged)
	if len(merged) > 64 {
		merged = merged[len(merged)-64:]
	}
	return merged
}

func (t *PromptTurn) commit(ctx context.Context, r *promptReceipt, writeIDs bool) error {
	exec := t.store.db.ExecContext
	if t.pending == r {
		// This exact delivery already has a durable receipt. A busy WAL
		// writer should never add SQLite sleeps to the host's response.
		// Pin the connection until its original read/write policy is restored.
		conn, err := t.store.db.Conn(ctx)
		if err != nil {
			return err
		}
		defer conn.Close()
		var previous int
		if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&previous); err != nil {
			return err
		}
		defer conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA busy_timeout="+strconv.Itoa(previous))
		if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout=0"); err != nil {
			return err
		}
		exec = conn.ExecContext
	}
	_, err := exec(ctx, `INSERT INTO inject_state(session_id,last_prompt_hash,injected_fact_ids,session_started,updated_at)
 VALUES(?,?,?,0,unixepoch()) ON CONFLICT(session_id) DO UPDATE SET
 last_prompt_hash=excluded.last_prompt_hash,
 injected_fact_ids=CASE WHEN ? THEN excluded.injected_fact_ids ELSE injected_fact_ids END,
 updated_at=excluded.updated_at`,
		t.session, r.Hash, strings.Join(r.IDs, ","), writeIDs)
	if err == nil {
		if t.pending != nil {
			return t.saveReceipt(ctx, nil)
		}
		return nil
	}
	if ctx.Err() != nil || !sqliteBusy(err) {
		return err
	}
	if t.pending == r {
		return nil
	}
	return t.saveReceipt(ctx, r)
}

func (t *PromptTurn) saveReceipt(ctx context.Context, r *promptReceipt) error {
	if r == nil {
		if err := os.Remove(t.receipt); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		t.pending = nil
		return nil
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(t.store.homeDir, ".prompt-*")
	if err != nil {
		return err
	}
	defer func() {
		if t.pending != r {
			_ = os.Remove(temp.Name())
		}
	}()
	_, err = temp.Write(data)
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), t.receipt); err != nil {
		return err
	}
	t.pending = r
	return nil
}
