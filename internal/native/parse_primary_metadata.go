package native

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// Read only client control fields. The title is intentionally absent from a
// transcript cursor. Claude's priority bit is sufficient to prevent a later
// auto-title from replacing a custom name across incremental reads.
func (s *transcriptState) primaryMetadata(ctx context.Context, host string, row map[string]any) {
	if s.Session == "" || s.CodexKind == codexInternal {
		return
	}
	m := SessionMetadata{Session: s.Session}
	if host == "codex" {
		p, _ := row["payload"].(map[string]any)
		switch row["type"] {
		case "session_meta":
			id := extraFirst(p, "session_id", "id")
			if s.Subagent {
				id = extraFirst(p, "id", "session_id")
			}
			if id != s.Session {
				return
			}
			if s.Subagent {
				m.Source = "subagent"
				origin, _ := p["source"].(map[string]any)
				m.ParentSession, m.Relation = codexParent(origin), "subagent"
			} else {
				m.ParentSession, m.Relation = transcriptMeta(p, "forked_from_id"), "fork"
				m.Source = transcriptMeta(p, "source")
				m.Title = extraFirst(p, "name", "thread_name", "title")
			}
			git, _ := p["git"].(map[string]any)
			m.GitBranch = transcriptMeta(git, "branch")
			if m.GitBranch == "" {
				m.GitBranch = transcriptMeta(p, "git_branch")
			}
			m.Model = transcriptMeta(p, "model")
		case "turn_context", "event_msg":
			// Checking provenance for a display field must not mutate the
			// parser's fork cursor or alter which turns enter extraction.
			check := *s
			if check.inherited(row) {
				return
			}
			if row["type"] == "turn_context" {
				m.Model = transcriptMeta(p, "model")
			} else if p["type"] == "token_count" {
				info, _ := p["info"].(map[string]any)
				usage, _ := info["total_token_usage"].(map[string]any)
				m.Tokens = metadataTokens(usage, "total_tokens")
			} else if p["type"] == "thread_name_updated" {
				m.Title = transcriptMeta(p, "thread_name")
			} else {
				return
			}
		default:
			return
		}
		if m.Title != "" {
			// Generated names can be copied from the first injected block.
			// A title alone is never evidence of a mirror.
			check := *s
			m.Title = check.primaryWords(m.Title)
		}
	} else {
		if row["isSidechain"] == true || row["isMeta"] == true {
			return
		}
		m.GitBranch = transcriptMeta(row, "gitBranch")
		switch row["type"] {
		case "custom-title":
			m.Title = claudeTitle(transcriptMeta(row, "customTitle"))
			if m.Title != "" {
				s.CustomTitle = true
			}
		case "ai-title":
			if !s.CustomTitle {
				m.Title = claudeTitle(transcriptMeta(row, "aiTitle"))
			}
		case "assistant":
			msg, _ := row["message"].(map[string]any)
			m.Model = transcriptMeta(msg, "model")
		}
	}
	recordMetadata(ctx, m)
}

// The explicit spawn record is distinct from a copied fork prefix and
// must not affect which messages the collector delivers for extraction.
func codexParent(source map[string]any) string {
	worker, _ := source["subagent"].(map[string]any)
	spawn, _ := worker["thread_spawn"].(map[string]any)
	nested := transcriptMeta(spawn, "parent_thread_id")
	direct := transcriptMeta(worker, "parent_thread_id")
	if nested != "" && direct != "" && direct != nested {
		return ""
	}
	return cmp.Or(nested, direct)
}

func claudeTitle(title string) string {
	if strings.EqualFold(title, "Local session (from a project)") {
		return ""
	}
	return cleanMetadataTitle(title)
}

// A Claude worker may share the parent's session ID. Only link separate
// sessions in the client's <session>/subagents/agent-*.jsonl layout.
func recordClaudeParent(ctx context.Context, path, session string) {
	dir := filepath.Dir(path)
	if !strings.EqualFold(filepath.Base(dir), "subagents") || !strings.HasPrefix(strings.ToLower(filepath.Base(path)), "agent-") {
		return
	}
	parent := filepath.Base(filepath.Dir(dir))
	if session != "" && parent != session && parent != "." && parent != ".." && parent != string(filepath.Separator) {
		recordMetadata(ctx, SessionMetadata{Session: session, ParentSession: parent, Relation: "subagent"})
	}
}

// Existing checkpoints predate the metadata table. Sample only bounded
// complete records at both ends; compressed archives expose their header
// only. Never replay a transcript or send these records to the emitter.
func backfillPrimaryMetadata(ctx context.Context, host, root, path string, cursor Cursor) error {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return errGrant
	}
	f, err := os.OpenInRoot(root, rel)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if host == "gemini" && strings.EqualFold(filepath.Ext(path), ".json") {
		return backfillGeminiSnapshot(ctx, f, info.Size())
	}
	var state transcriptState
	if cursor.State != "" {
		_ = json.Unmarshal([]byte(cursor.State), &state)
	}
	read := func(src io.Reader, skipPartial bool) error {
		data, err := io.ReadAll(src)
		if err != nil {
			return err
		}
		if skipPartial {
			_, data, _ = bytes.Cut(data, []byte{'\n'})
		}
		for len(data) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			line, rest, complete := bytes.Cut(data, []byte{'\n'})
			if !complete {
				break
			}
			data = rest
			if host == "codex" && !bytes.Contains(line, []byte("session_meta")) && !bytes.Contains(line, []byte("turn_context")) && !bytes.Contains(line, []byte("token_count")) && !bytes.Contains(line, []byte("thread_name_updated")) {
				continue
			}
			var row map[string]any
			if json.Unmarshal(line, &row) != nil {
				continue
			}
			switch host {
			case "codex":
				if state.Session == "" && row["type"] == "session_meta" {
					state.codex(row)
				}
			case "gemini":
				if set, ok := row["$set"].(map[string]any); ok {
					row = set
				}
				if id := transcriptMeta(row, "sessionId"); id != "" {
					state.Session = id
				}
				recordMetadata(ctx, SessionMetadata{Session: state.Session, Title: extraFirst(row, "title", "summary", "name"), Model: extraFirst(row, "model", "modelId")})
				continue
			default:
				if id := transcriptMeta(row, "sessionId"); id != "" {
					state.Session = id
				}
			}
			state.primaryMetadata(ctx, host, row)
		}
		if host == "claude" || host == "claude-code" {
			recordClaudeParent(ctx, path, state.Session)
		}
		return nil
	}
	const window = 128 << 10
	if strings.EqualFold(filepath.Ext(path), ".zst") {
		dec, err := zstd.NewReader(f, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return err
		}
		defer dec.Close()
		return read(io.LimitReader(dec, window), false)
	}
	if info.Size() <= 2*window {
		return read(io.LimitReader(f, info.Size()), false)
	}
	if err := read(io.LimitReader(f, window), false); err != nil {
		return err
	}
	return read(io.NewSectionReader(f, info.Size()-window-1, window+1), true)
}

// Gemini snapshot headers usually precede the messages array. A token
// reader can stop at the first nested value even if its body is enormous.
func backfillGeminiSnapshot(ctx context.Context, r io.Reader, size int64) error {
	const maxHeader = 128 << 10
	dec := json.NewDecoder(io.LimitReader(r, maxHeader))
	if size <= maxHeader {
		var doc struct {
			SessionID, ID, Title, Summary, Name, Model, ModelID string
			Messages                                            []struct{ Type, Role, Model, ModelID string }
		}
		if err := dec.Decode(&doc); err != nil {
			return err
		}
		m := SessionMetadata{Session: cmp.Or(doc.SessionID, doc.ID), Title: cmp.Or(doc.Title, doc.Summary, doc.Name), Model: cmp.Or(doc.Model, doc.ModelID)}
		for _, msg := range doc.Messages {
			switch cmp.Or(msg.Type, msg.Role) {
			case "assistant", "gemini", "model":
				m.Model = cmp.Or(msg.Model, msg.ModelID, m.Model)
			}
		}
		recordMetadata(ctx, m)
		return ctx.Err()
	}
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return nil
	}
	row := map[string]any{}
	for dec.More() {
		if err := ctx.Err(); err != nil {
			return err
		}
		key, err := dec.Token()
		if err != nil {
			break
		}
		value, err := dec.Token()
		if err != nil {
			break
		}
		if _, nested := value.(json.Delim); nested {
			break
		}
		if s, ok := key.(string); ok {
			row[s] = value
		}
	}
	recordMetadata(ctx, SessionMetadata{Session: extraFirst(row, "sessionId", "id"), Title: extraFirst(row, "title", "summary", "name"), Model: extraFirst(row, "model", "modelId")})
	return nil
}
