package native

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

func metadataField(row map[string]any, keys ...string) string {
	for _, k := range keys[:len(keys)-1] {
		row, _ = row[k].(map[string]any)
	}
	return transcriptMeta(row, keys[len(keys)-1])
}

func metadataTokens(row map[string]any, fields ...string) int64 {
	var total int64
	for _, field := range fields {
		n, _ := row[field].(float64)
		if n > 0 && n < 1<<53 && float64(int64(n)) == n {
			total += int64(n)
		}
	}
	return total
}

// OMP can put the title before the first session ID. Only keep it in
// memory. For Buddy, the priority number survives incremental checkpoints
// so that a later generated topic cannot override a manual rename.
type lineMetadataState struct {
	TitlePriority uint8 `json:",omitempty"`
	leadingTitle  string
}

func (s *lineMetadataState) record(ctx context.Context, host, session string, row map[string]any) {
	if !extensionMetadataEnabled(ctx) {
		return
	}
	if host == "omp" && session == "" && row["type"] == "title" {
		s.leadingTitle = transcriptMeta(row, "title")
		return
	}
	if s.leadingTitle != "" && session != "" {
		recordMetadata(ctx, SessionMetadata{Session: session, Title: s.leadingTitle})
		s.leadingTitle = ""
	}
	if host == "workbuddy" || host == "codebuddy" {
		if row["isSidechain"] == true || exportHidden(row) {
			return
		}
		var priority uint8
		var title string
		switch row["type"] {
		case "custom-title":
			priority, title = 3, transcriptMeta(row, "customTitle")
		case "ai-title":
			priority, title = 2, transcriptMeta(row, "aiTitle")
		case "topic":
			priority, title = 1, transcriptMeta(row, "topic")
		}
		if priority > 0 {
			if priority >= s.TitlePriority && cleanMetadataTitle(title) != "" {
				s.TitlePriority = priority
				recordMetadata(ctx, SessionMetadata{Session: session, Title: title})
			}
			return
		}
	}
	extensionEventMetadata(ctx, host, session, row)
}

// Never infer a model from prompt text, or count one API call as the
// entire session. Incremental text streams contribute only absolute values.
func extensionEventMetadata(ctx context.Context, host, session string, row map[string]any) {
	if session == "" || !extensionMetadataEnabled(ctx) {
		return
	}
	m := SessionMetadata{Session: session}
	msg, _ := row["message"].(map[string]any)
	if exportHidden(row) || exportHidden(msg) || msg["runtimeContextCarrier"] == true {
		return
	}
	kind, _ := row["type"].(string)
	switch host {
	case "cursor", "factory":
		if kind == "session_start" || kind == "session_metadata" {
			m.Title = extraFirst(row, "title", "sessionTitle")
			if host == "factory" {
				m.Title = droidField(row, "sessionTitle", "title")
			}
			m.Model = extraFirst(row, "model", "modelId")
		}
		if msg["role"] == "assistant" || row["role"] == "assistant" {
			m.Model = extraFirst(msg, "model", "modelId")
			if m.Model == "" {
				m.Model = extraFirst(row, "model", "modelId")
			}
		}
		m.GitBranch = transcriptMeta(row, "gitBranch")
	case "omp", "pi":
		switch kind {
		case "session", "session_info":
			m.Title = transcriptMeta(row, "name")
		case "title":
			m.Title = transcriptMeta(row, "title")
		case "model_change":
			m.Model = transcriptMeta(row, "modelId")
		case "message":
			if msg["role"] == "assistant" {
				m.Model = transcriptMeta(msg, "model")
			}
		}
	case "workbuddy", "codebuddy":
		if row["role"] == "assistant" || kind == "assistant" || msg["role"] == "assistant" {
			provider, _ := row["providerData"].(map[string]any)
			m.Model = extraFirst(provider, "requestModelName", "model")
			if m.Model == "" {
				m.Model = transcriptMeta(msg, "model")
			}
		}
		m.GitBranch = transcriptMeta(row, "gitBranch")
	case "deepseek_harness":
		data, _ := row["data"].(map[string]any)
		if data == nil {
			data = row
		}
		switch kind {
		case "session/title":
			m.Title = transcriptMeta(data, "title")
		case "assistant/message":
			m.Model = metadataField(data, "message", "source", "model")
		}
	case "craft":
		m.Title = transcriptMeta(row, "name")
		m.Model = strings.TrimPrefix(transcriptMeta(row, "model"), "pi/")
		if _, ok := row["triggeredBy"].(map[string]any); ok {
			m.Source = "automation"
		}
		usage, _ := row["tokenUsage"].(map[string]any)
		m.Tokens = metadataTokens(usage, "totalTokens")
		if m.Tokens == 0 {
			m.Tokens = metadataTokens(usage, "inputTokens", "outputTokens")
		}
	}
	if m.Title != "" || m.Model != "" || m.GitBranch != "" || m.Tokens > 0 || m.Source != "" {
		recordMetadata(ctx, m)
	}
}

func sideMetadata(ctx context.Context, host, session string, side map[string]any) {
	if !extensionMetadataEnabled(ctx) || side == nil {
		return
	}
	m := SessionMetadata{Session: session}
	switch host {
	case "kilocode":
		m.Title = transcriptMeta(side, "task")
		m.Tokens = metadataTokens(side, "tokensIn", "tokensOut", "cacheWrites")
	case "grok":
		m.Title = extraFirst(side, "generated_title", "session_summary")
		m.Model = transcriptMeta(side, "current_model_id")
		m.GitBranch = transcriptMeta(side, "head_branch")
	case "kiro":
		m.Title = transcriptMeta(side, "title")
		m.Model = metadataField(side, "session_state", "rts_model_state", "model_info", "model_id")
		if m.Model == "" {
			m.Model = metadataField(side, "session_state", "rts_model_state", "model_info", "model_name")
		}
	case "kimi":
		m.Title = extraFirst(side, "customTitle", "title")
		if _, ok := side["isCustomTitle"].(bool); ok {
			m.Title = extraFirst(side, "title", "customTitle")
		}
	}
	recordMetadata(ctx, m)
}

func kimiTitle(ctx context.Context, root, path, session string) {
	if !extensionMetadataEnabled(ctx) || filepath.Base(filepath.Dir(path)) != "main" {
		return
	}
	file := filepath.Join(kimiSessionDir(path), "state.json")
	var side map[string]any
	if within(root, file) && realPath(file) && extraMetadata(root, file, &side) {
		sideMetadata(ctx, "kimi", session, side)
	}
}

// Old checkpoints do not need message replay to populate the workbench.
// SQL sources only project session headers. Text sources inspect a bounded
// prefix or a dedicated sidecar, and leave absent data blank.
func backfillExtensionMetadata(ctx context.Context, host, root, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !extensionMetadataEnabled(ctx) {
		return nil
	}
	if !within(root, path) || !realPath(path) {
		return errGrant
	}
	switch {
	case matchAlma(host, path):
		return backfillAlmaMetadata(ctx, root, path)
	case matchFinch(host, path):
		return backfillFinch(ctx, root, path)
	case matchKiroV3(host, path):
		return backfillKiroV3(ctx, root, path)
	case matchDBSource(host, path) || matchVendorSource(host, path) || host == "copilot" && matchAgentSource(host, path):
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		if host == "copilot" {
			rel = "."
		}
		var hiddenTasks string
		if host == "zcode" {
			hiddenTasks, _, err = zcodeTaskFilter(ctx, root, path, Cursor{})
			if err != nil {
				return err
			}
		}
		return withNativeDB(ctx, path, func(tx *sql.Tx) error {
			return databaseHeaders(ctx, tx, host, hiddenTasks, func(m SessionMetadata) {
				recordMetadata(ctx, dbHeaderIdentity(rel, m))
			})
		})
	case host == "cursor" && matchExtra(host, path) && strings.EqualFold(filepath.Base(path), "state.vscdb"):
		return withNativeDB(ctx, path, func(tx *sql.Tx) error { return backfillCursor(ctx, tx) })
	case host == "kimi" && matchCLISource(host, path):
		kimiTitle(ctx, root, path, redact.Sanitize(filepath.Base(kimiSessionDir(path))))
	case (host == "kiro" || host == "grok") && matchCLISource(host, path):
		session := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		if host == "grok" {
			session = filepath.Base(filepath.Dir(path))
		}
		var side map[string]any
		if files := cliMetadataPaths(host, root, path); len(files) > 0 && realPath(files[0]) && extraMetadata(root, files[0], &side) {
			sideMetadata(ctx, host, redact.Sanitize(session), side)
		}
	case host == "kilocode" && matchAgentSource(host, path):
		var side map[string]any
		if files := agentMetadataPaths(host, root, path); len(files) > 0 && realPath(files[0]) && extraMetadata(root, files[0], &side) {
			sideMetadata(ctx, host, kiloSessionID(filepath.Base(filepath.Dir(path))), side)
		}
	case host == "opencode" && matchExportSource(host, path):
		var doc map[string]any
		if extraMetadata(root, path, &doc) && !exportHidden(doc) {
			recordMetadata(ctx, SessionMetadata{Session: redact.Sanitize(openCodeFileID(path)), Title: transcriptMeta(doc, "title")})
		}
	case (host == "factory" || host == "cursor") && matchExtra(host, path),
		matchLineSource(host, path) || host == "codebuddy" && matchCLISource(host, path),
		host == "craft" && matchDesktopSource(host, path):
		return backfillEventPrefix(ctx, host, root, path)
	}
	return nil
}

func backfillEventPrefix(ctx context.Context, host, root, path string) error {
	if !strings.EqualFold(filepath.Ext(path), ".jsonl") {
		return nil
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return errGrant
	}
	f, err := os.OpenInRoot(root, rel)
	if err != nil {
		return err
	}
	defer f.Close()
	reader := bufio.NewReaderSize(io.LimitReader(f, 64<<10), 64<<10)
	session := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if host == "codebuddy" || host == "workbuddy" {
		session = cliProjectSession(path)
	}
	var state lineMetadataState
	for n := 0; n < 16; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, err := reader.ReadSlice('\n')
		if err == io.EOF || err == bufio.ErrBufferFull {
			return nil
		}
		if err != nil {
			return err
		}
		var row map[string]any
		if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &row) != nil {
			continue
		}
		switch host {
		case "craft":
			if row["type"] != nil || row["hidden"] == true || row["taskDraft"] == true {
				return nil
			}
			session = redact.Sanitize(filepath.ToSlash(filepath.Dir(rel)))
		case "pi", "omp", "deepseek_harness":
			if row["type"] == "session" {
				session = transcriptMeta(row, "id")
			} else if n == 0 {
				session = ""
			}
		default:
			if id := extraFirst(row, "sessionId", "session_id"); id != "" && cliSubagentDir(path) == "" {
				session = id
			}
			if host == "factory" && row["type"] == "session_start" {
				if id := droidField(row, "id", "sessionId", "session_id"); id != "" {
					session = id
				}
			}
		}
		state.record(ctx, host, session, row)
		if host == "craft" {
			return nil
		}
	}
	return nil
}

func (a *antigravityIndex) backfillMetadata(ctx context.Context, root, path string, cursor Cursor) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	p, ok := a.project(ctx, root, path)
	if !ok || p.title == "" {
		return nil
	}
	var state struct{ Session, AGSession string }
	if json.Unmarshal([]byte(cursor.State), &state) != nil {
		return nil
	}
	id := state.Session
	if strings.EqualFold(filepath.Base(root), ".gemini") {
		id = state.AGSession
	}
	if id != "" {
		recordMetadata(ctx, SessionMetadata{Session: id, Title: p.title})
	}
	return nil
}

// Only a client settings block after the request may name a selected
// model. The same wording inside a prompt or reply is ordinary text.
func antigravityModel(row map[string]any) string {
	if row["type"] != "USER_INPUT" || row["source"] != nil && row["source"] != "USER_EXPLICIT" {
		return ""
	}
	content := transcriptString(row, "content")
	const end = "</USER_REQUEST>"
	at := strings.LastIndex(content, end)
	if at < 0 || !strings.Contains(content[:at], "<USER_REQUEST>") {
		return ""
	}
	_, settings, ok := strings.Cut(content[at+len(end):], "<USER_SETTINGS_CHANGE>")
	if !ok {
		return ""
	}
	settings, ok = strings.CutSuffix(strings.TrimSpace(settings), "</USER_SETTINGS_CHANGE>")
	if !ok {
		return ""
	}
	change, ok := strings.CutPrefix(strings.TrimSpace(settings), "The user changed setting `Model Selection` from ")
	if !ok {
		return ""
	}
	_, selected, ok := strings.Cut(change, " to ")
	if !ok {
		return ""
	}
	model, _, _ := strings.Cut(selected, ". ")
	model = strings.TrimSpace(strings.TrimSuffix(model, "."))
	if len(model) > 128 || strings.ContainsAny(model, "<>\x00\r\n") {
		return ""
	}
	return model
}
