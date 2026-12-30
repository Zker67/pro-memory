package native

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

// OpenClaw migrated the same event IDs from a JSONL per session to a
// per-agent SQLite store. Both use the same session and event identity.
type clawSession struct {
	id, cwd         string
	spawned, linked bool
	metadata        SessionMetadata
	events          []clawEvent
	active          []int
}

type clawEvent struct {
	Record
	title, model string
}

func (s *clawSession) add(raw []byte, active bool) error {
	var row map[string]any
	if json.Unmarshal(raw, &row) != nil || row == nil {
		return errors.New("invalid OpenClaw event")
	}
	if row["type"] == "session" {
		s.cwd = transcriptMeta(row, "cwd")
		if id := transcriptMeta(row, "id"); id != "" && !strings.Contains(s.id, "-topic-") {
			s.id = id
		}
		return nil
	}
	// Keep the edges even when the entry itself is a tool or a summary.
	r := clawEvent{Record: Record{ID: transcriptMeta(row, "id"), Parent: transcriptMeta(row, "parentId")}}
	if row["type"] == "session_info" {
		r.title = transcriptMeta(row, "name")
	}
	if row["type"] == "model_change" {
		r.model = transcriptMeta(row, "modelId")
	}
	if r.ID == "" {
		if row["type"] != "message" {
			if r.title != "" {
				s.metadata.Title = r.title
			}
			if r.model != "" {
				s.metadata.Model = r.model
			}
			return nil
		}
		r.ID = extraSnapshotID(row, len(s.events), "")
	}
	s.linked = s.linked || r.Parent != ""
	if row["type"] == "message" {
		msg, _ := row["message"].(map[string]any)
		if msg == nil {
			return errors.New("missing OpenClaw message")
		}
		r.Role = transcriptString(msg, "role")
		if (r.Role == "user" || r.Role == "assistant") && msg["runtimeContextCarrier"] != true {
			r.Text = dbContent(msg["content"])
			if r.Role == "assistant" && r.Text != "" {
				r.model = transcriptMeta(msg, "model")
			}
			r.Timestamp = transcriptStamp(row["timestamp"])
			if r.Timestamp == 0 {
				r.Timestamp = transcriptStamp(msg["timestamp"])
			}
		}
	}
	if active {
		s.active = append(s.active, len(s.events))
	}
	s.events = append(s.events, r)
	return nil
}

func (s *clawSession) flush(ctx context.Context, emit func(Record) error) error {
	if len(s.events) == 0 {
		return nil
	}
	if s.id == "" {
		return errors.New("missing OpenClaw session ID")
	}
	if len(s.active) == 0 && s.linked {
		byID := make(map[string]int, len(s.events))
		for i, e := range s.events {
			byID[e.ID] = i
		}
		for i := len(s.events) - 1; ; {
			s.active = append(s.active, i)
			parent, ok := byID[s.events[i].Parent]
			if !ok {
				break
			}
			if parent >= i {
				return errors.New("invalid OpenClaw parent chain")
			}
			i = parent
		}
		slices.Reverse(s.active)
	}
	n := len(s.active)
	if n == 0 {
		n = len(s.events)
	}
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		index := i
		if len(s.active) > 0 {
			index = s.active[i]
		}
		e := s.events[index]
		if e.title != "" {
			s.metadata.Title = e.title
		}
		if e.model != "" {
			s.metadata.Model = e.model
		}
		r := e.Record
		if r.Text == "" {
			continue
		}
		r.Session, r.CWD, r.Subagent = s.id, s.cwd, s.spawned
		if err := emit(r); err != nil {
			return err
		}
	}
	s.metadata.Session = s.id
	recordMetadata(ctx, s.metadata)
	return nil
}

func clawFile(ctx context.Context, path, root string, size int64, emit func(Record) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	s := clawSession{id: redact.Sanitize(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))}
	br := bufio.NewReaderSize(io.NewSectionReader(f, 0, size), 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := transcriptLine(br)
		if err == io.EOF {
			// Reconciliation is authoritative. A truncated write must never
			// withdraw visible turns from the previously committed branch.
			if len(line) != 0 || size == 0 {
				return io.ErrUnexpectedEOF
			}
			break
		}
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if err := s.add(line, false); err != nil {
			return err
		}
	}
	var index map[string]struct {
		SessionID, SpawnedBy, SpawnedBySessionID string
		SpawnDepth                               int
		Label, DisplayName, Model, TotalTokens   any
	}
	if extraMetadata(root, filepath.Join(filepath.Dir(path), "sessions.json"), &index) {
		base, _, _ := strings.Cut(s.id, "-topic-")
		for _, hint := range index {
			if hint.SessionID == s.id || hint.SessionID == base {
				if hint.SessionID == s.id {
					item := map[string]any{"label": hint.Label, "displayName": hint.DisplayName, "model": hint.Model, "totalTokens": hint.TotalTokens}
					m := SessionMetadata{Session: s.id, Title: extraFirst(item, "label", "displayName"), Model: transcriptMeta(item, "model")}
					m.Tokens = metadataTokens(item, "totalTokens")
					recordMetadata(ctx, m)
				}
				s.spawned = s.spawned || hint.SpawnedBy != "" || hint.SpawnedBySessionID != "" || hint.SpawnDepth > 0
			}
		}
	}
	return s.flush(ctx, emit)
}

func clawDB(ctx context.Context, tx *sql.Tx, emit func(Record) error) error {
	active, err := dbColumns(ctx, tx, "session_transcript_active_events")
	if err != nil {
		return err
	}
	windows, err := dbColumns(ctx, tx, "session_windows")
	if err != nil {
		return err
	}
	// Order by the native sequence except where a client has explicitly
	// selected another visible branch. Read each session once per snapshot.
	selected, spawned, joins, order := "0", "0", "", ""
	if active["session_id"] && active["event_seq"] && active["active_position"] {
		joins += " LEFT JOIN session_transcript_active_events a ON a.session_id=e.session_id AND a.event_seq=e.seq"
		selected = "a.event_seq IS NOT NULL"
		order = "a.active_position,"
	}
	if windows["session_id"] && windows["spawned_by"] {
		joins += " LEFT JOIN session_windows w ON w.session_id=e.session_id"
		spawned = "coalesce(w.spawned_by,'')!=''"
	}
	rows, err := tx.QueryContext(ctx, "SELECT e.session_id,e.event_json,"+selected+","+spawned+" FROM transcript_events e"+joins+" ORDER BY e.session_id,"+order+"e.seq")
	if err != nil {
		return err
	}
	defer rows.Close()
	var s clawSession
	var session string
	for rows.Next() {
		var id string
		var raw []byte
		var chosen, sub bool
		if err := rows.Scan(&id, &raw, &chosen, &sub); err != nil {
			return err
		}
		if id == "" {
			return errors.New("missing OpenClaw session ID")
		}
		if id != session {
			if err := s.flush(ctx, emit); err != nil {
				return err
			}
			session = id
			s = clawSession{id: redact.Sanitize(id), spawned: sub}
		}
		if err := s.add(raw, chosen); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return s.flush(ctx, emit)
}
