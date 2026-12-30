package nativememory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/redact"
)

type EditInput struct {
	Grant   string `json:"grant" jsonschema:"ID of the explicitly writable native grant."`
	Ref     string `json:"ref" jsonschema:"Grant-bound native memory reference."`
	Version string `json:"version" jsonschema:"Exact current version from native detail."`
	Action  string `json:"action" jsonschema:"append, replace (one exact match), or restore."`
	Old     string `json:"old,omitempty" jsonschema:"Unique original text for replace only."`
	Text    string `json:"text,omitempty" jsonschema:"New plain text for append or replace, up to 4096 characters."`
	Confirm string `json:"confirm,omitempty" jsonschema:"Omit to preview. Repeat the exact request with its one-time token only after approval."`
	Backup  string `json:"backup,omitempty" jsonschema:"Backup ID for restore only."`
}

type EditResult struct {
	Action         string `json:"action"`
	Version        string `json:"version"`
	Confirm        string `json:"confirm,omitempty"`
	Backup         string `json:"backup,omitempty"`
	Before         string `json:"before"`
	After          string `json:"after"`
	BeforeChars    int    `json:"before_chars"`
	AfterChars     int    `json:"after_chars"`
	PreviewPartial bool   `json:"preview_partial"`
	Applied        bool   `json:"applied"`
}

type EditBackup struct {
	ID        string `json:"id"`
	CreatedAt int64  `json:"created_at"`
}

var (
	errVersion = errors.New("原生记忆已变化，请重新读取并预览")
	errEdit    = errors.New("无法安全写回，请检查写回权限、文件类型、备份和占用情况")
	errInput   = errors.New("编辑内容无效、包含敏感信息或超出限制")
	errConfirm = errors.New("确认凭证无效、过期或预览内容已变化，请重新预览")
	errBackup  = errors.New("备份不存在、已损坏或不属于该记忆")
)

// Editable indicates format and authorization only. Physical checks are
// repeated when previewing and again before committing a change.
func Editable(g Grant, item Item) bool {
	name := item.Title
	if !g.Writable || g.ID == "" || item.Grant != g.ID || item.Agent != g.Agent || item.ProjectKey != g.ProjectKey ||
		item.Kind != "memory" || !strings.EqualFold(filepath.Ext(name), ".md") || strings.EqualFold(name, "raw_memories.md") ||
		!safeName(name) || !filepath.IsLocal(name) || filepath.Base(name) != name || g.reference(name) != item.Ref {
		return false
	}
	path := editPath(g, name)
	if fileKind(g, path) != "memory" {
		return false
	}
	dir := filepath.Dir(path)
	// A caller must not relabel the standard Codex store as a writable
	// Hermes "memories" directory, even with an individual file grant.
	if strings.EqualFold(filepath.Base(dir), "memories") && strings.EqualFold(filepath.Base(filepath.Dir(dir)), ".codex") {
		return false
	}
	switch g.Agent {
	case "codex":
		return strings.EqualFold(filepath.Base(dir), "notes") && directoryKind(g, dir) == "memory"
	case "alma":
		if !strings.EqualFold(name, "memory.md") {
			return false
		}
		if strings.EqualFold(filepath.Base(filepath.Dir(dir)), "bots") {
			dir = filepath.Dir(filepath.Dir(dir))
		}
		return strings.EqualFold(filepath.Base(dir), "alma") && strings.EqualFold(filepath.Base(filepath.Dir(dir)), ".config")
	case "gemini":
		tmp := filepath.Dir(filepath.Dir(dir))
		return g.ProjectKey != "" && directoryKind(g, dir) == "memory" && strings.EqualFold(filepath.Base(tmp), "tmp") &&
			strings.EqualFold(filepath.Base(filepath.Dir(tmp)), ".gemini") && !strings.EqualFold(name, "memory.md") && !strings.EqualFold(name, "gemini.md")
	case "claude", "qoder", "codebuddy":
		return directoryKind(g, dir) != ""
	case "hermes":
		return directoryKind(g, dir) == "hermes"
	case "grok":
		return directoryKind(g, dir) == "grok" && strings.EqualFold(name, "MEMORY.md")
	case "opencode":
		if directoryKind(g, dir) != "memory" {
			return false
		}
		// The plugin's global notes live under files/memory. Project notes
		// require a project grant and the same verified root, not just a name.
		base := dir
		if strings.EqualFold(filepath.Base(filepath.Dir(dir)), "projects") {
			if g.ProjectKey == "" {
				return false
			}
			base = filepath.Dir(filepath.Dir(dir))
		}
		switch strings.ToLower(name) {
		case "rules.md", "instructions.md", "index.md", "summary.md", "readme.md":
			return false
		}
		return strings.EqualFold(filepath.Base(base), "memory") && strings.EqualFold(filepath.Base(filepath.Dir(base)), "files")
	case "openclaw":
		workspace := strings.ToLower(filepath.Base(dir))
		return directoryKind(g, dir) == "memory" || workspace == "workspace" || strings.HasPrefix(workspace, "workspace-")
	case "trae_cn":
		return strings.EqualFold(name, "user_profile.md") || strings.EqualFold(name, "project_memory.md") && strings.EqualFold(filepath.Base(filepath.Dir(filepath.Dir(dir))), "memory")
	}
	return false
}

func editPath(g Grant, name string) string {
	if filepath.Base(g.Path) == name {
		return g.Path
	}
	return filepath.Join(g.Path, name)
}

func editVersion(item Item, raw string) string {
	sum := sha256.Sum256([]byte(item.Ref + "\x00" + item.Kind + "\x00" + item.Title + "\x00" + raw))
	return hex.EncodeToString(sum[:])
}

func Edit(ctx context.Context, home string, g Grant, in EditInput, recheck func() error, commitGuard ...func(func() error) error) (EditResult, error) {
	var result EditResult
	if len(commitGuard) > 1 || len(commitGuard) == 1 && commitGuard[0] == nil || recheck == nil || !g.Writable || in.Grant != g.ID || !filepath.IsAbs(home) {
		return result, errGrant
	}
	g, err := validatePath(g)
	if err != nil {
		return result, errGrant
	}
	d, err := Read(ctx, g, in.Ref, 0, 1)
	if err != nil {
		return result, err
	}
	if !Editable(g, d.Item) {
		return result, errEdit
	}
	if d.Version != in.Version {
		return result, errVersion
	}
	path := editPath(g, d.Title)
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return result, errEdit
	}
	defer root.Close()
	raw, info, err := editSource(root, d.Title)
	if err != nil {
		return result, err
	}
	if editVersion(d.Item, raw) != in.Version {
		return result, errVersion
	}
	if !safeDocument(g, raw) {
		return result, errInput
	}
	vault, err := editVault(home, in.Ref, true)
	if err != nil {
		return result, errEdit
	}
	defer vault.Close()
	next, err := editContent(vault, raw, in, g.Agent == "hermes")
	if err != nil {
		return result, err
	}
	if !safeDocument(g, next) || !unchangedHeader(raw, next) {
		return result, errInput
	}
	if g.Agent == "hermes" {
		if err := checkHermesEdit(d.Title, raw, next, in); err != nil {
			return result, err
		}
	}
	before, after := safeText(raw), safeText(next)
	if before == after {
		return result, errInput
	}
	diff := 0
	for diff < len(before) && diff < len(after) && before[diff] == after[diff] {
		diff++
	}
	for diff > 0 && diff < len(before) && !utf8.RuneStart(before[diff]) {
		diff--
	}
	hit := utf8.RuneCountInString(before[:diff])
	preview := EditResult{Action: in.Action, Version: in.Version}
	preview.Before, _ = excerpt(before, hit)
	preview.After, _ = excerpt(after, hit)
	original := strings.ReplaceAll(raw, "\r\n", "\n")
	edited := strings.ReplaceAll(next, "\r\n", "\n")
	preview.BeforeChars = utf8.RuneCountInString(original)
	preview.AfterChars = utf8.RuneCountInString(edited)
	preview.PreviewPartial = preview.Before != strings.TrimSpace(original) || preview.After != strings.TrimSpace(edited)
	version := editVersion(d.Item, next)
	token := in.Confirm
	in.Confirm = ""
	request, _ := json.Marshal(in)
	sum := sha256.Sum256(append(request, version+g.WriteEpoch...))
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if token == "" {
		if recheck() != nil {
			return result, errGrant
		}
		preview.Confirm, err = issueTicket(vault, sum)
		if err != nil {
			return result, errEdit
		}
		return preview, nil
	}
	if !consumeTicket(vault, token, sum) {
		return result, errConfirm
	}
	backup, err := commitEdit(ctx, root, vault, d.Title, info, raw, next, g.Agent == "hermes", func() error {
		if recheck() != nil {
			return errGrant
		}
		// A directory grant can become invalid if a project marker appeared.
		current, err := Read(ctx, g, in.Ref, 0, 1)
		if err != nil || current.Version != in.Version {
			return errVersion
		}
		return nil
	}, commitGuard...)
	if err != nil {
		return result, err
	}
	preview.Version = version
	preview.Backup = backup
	preview.Applied = true
	return preview, nil
}

const maxEditLines = 16384

func safeDocument(g Grant, raw string) bool {
	if g.Agent == "alma" && len(raw) > 1<<20 {
		return false
	}
	lines := strings.Count(raw, "\n")
	if !strings.HasSuffix(raw, "\n") {
		lines++
	}
	if len(raw) > maxDocument || !utf8.ValidString(raw) || lines > maxEditLines ||
		redact.Sanitize(raw) != raw || strings.Contains(raw, redact.InjectOpenTag) || strings.Contains(raw, redact.InjectCloseTag) ||
		privateKey.MatchString(raw) || extraSecret.MatchString(raw) {
		return false
	}
	s := strings.ReplaceAll(strings.TrimPrefix(raw, "\ufeff"), "\r\n", "\n")
	return s == withoutControls(s)
}

// A plain body edit must not change routing metadata in front matter.
func unchangedHeader(raw, next string) bool {
	header := func(s string) string {
		s = strings.TrimPrefix(s, "\ufeff")
		s = strings.ReplaceAll(s, "\r\n", "\n")
		if !strings.HasPrefix(s, "---\n") {
			return ""
		}
		end := strings.Index(s[3:]+"\n", "\n---\n")
		if end < 0 {
			return s
		}
		return s[:end+7]
	}
	return header(raw) == header(next)
}

func editContent(vault *os.Root, raw string, in EditInput, hermes bool) (string, error) {
	if in.Action == "restore" && in.Old == "" && in.Text == "" {
		return readBackup(vault, in.Ref, in.Backup)
	}
	if in.Backup != "" || (in.Action != "replace" && in.Action != "append") || (in.Action == "replace") != (in.Old != "") {
		return "", errInput
	}
	sep := "\n"
	if strings.Contains(raw, "\r\n") {
		sep = "\r\n"
	}
	for _, part := range []*string{&in.Text, &in.Old} {
		if *part == "" && part == &in.Old {
			continue
		}
		s := strings.ReplaceAll(*part, "\r\n", "\n")
		if !utf8.ValidString(s) || utf8.RuneCountInString(s) > 4096 || strings.TrimSpace(s) == "" ||
			safeText(s) != strings.TrimSpace(s) || withoutControls(s) != s || strings.Contains(s, "[REDACTED]") ||
			strings.Contains(s, "[私有位置]") || strings.Contains(s, "](") || strings.Contains(s, redact.InjectCloseTag) {
			return "", errInput
		}
		*part = strings.ReplaceAll(s, "\n", sep)
	}
	if in.Action == "append" {
		if hermes {
			in.Text = strings.TrimSpace(in.Text)
			if strings.TrimSpace(raw) != "" {
				in.Text = "§" + sep + in.Text
			}
		}
		if raw == "" || raw == "\ufeff" || strings.HasSuffix(raw, "\n") {
			return raw + strings.TrimSuffix(in.Text, sep) + sep, nil
		}
		return raw + sep + in.Text, nil
	}
	if sep == "\r\n" && strings.Contains(in.Old, "\n") && strings.Contains(strings.ReplaceAll(raw, sep, ""), "\n") {
		return "", errInput
	}
	at := strings.Index(raw, in.Old)
	visible := safeText(raw)
	old := strings.TrimSpace(strings.ReplaceAll(in.Old, "\r\n", "\n"))
	if at < 0 || strings.Contains(raw[at+1:], in.Old) || !strings.Contains(visible, old) {
		return "", errors.New("原文未找到或匹配多处，请提供唯一的原文片段")
	}
	return raw[:at] + in.Text + raw[at+len(in.Old):], nil
}
