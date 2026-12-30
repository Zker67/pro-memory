package collector

import (
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/redact"
)

const (
	transcriptTailBytes = 512 * 1024
	maxModifiedFiles    = 40
	minTSGraceSeconds   = 60
)

var writeToolNames = map[string]bool{
	"edit":                        true,
	"write":                       true,
	"multiedit":                   true,
	"notebookedit":                true,
	"create":                      true,
	"edit_file":                   true,
	"write_file":                  true,
	"write_to_file":               true,
	"replace_file_content":        true,
	"multi_replace_file_content":  true,
	"str_replace_editor":          true,
	"str_replace_based_edit_tool": true,
	"apply_patch":                 true,
	"patch":                       true,
}

var writePathArgKeys = []string{
	"Path",
	"path",
	"file_path",
	"FilePath",
	"TargetFile",
	"target_file",
	"notebook_path",
	"filepath",
	"AbsolutePath",
	"absolute_path",
}

var writeLineFastMarkers = []string{
	"edit_file",
	"write_file",
	"write_to_file",
	"replace_file_content",
	"multi_replace_file_content",
	"str_replace_editor",
	"apply_patch",
	`"Edit"`,
	`"Write"`,
	`"MultiEdit"`,
	`"NotebookEdit"`,
	`"Create"`,
	"*** Update File:",
	"*** Add File:",
	"*** Delete File:",
	"*** Move to:",
}

var applyPatchFileRe = regexp.MustCompile(`(?m)^\*\*\*\s+(?:Update File|Add File|Delete File|Move to):\s*(.+?)\s*$`)

// ExtractModifiedFilesFromTranscript performs a bounded, read-only tail scan of a JSONL session
// transcript to find file paths actually modified by write/edit/patch tool calls (ignoring read-only tools).
// When minTS > 0 (Unix seconds), lines with explicit timestamps older than minTS-60s are skipped so
// attribution stays focused on the current batch/turn.
func ExtractModifiedFilesFromTranscript(transcriptPath, sessionProjectPath string, minTS int64) []string {
	transcriptPath = strings.TrimSpace(transcriptPath)
	if transcriptPath == "" || strings.Contains(transcriptPath, "#") {
		return nil
	}
	ext := strings.ToLower(filepath.Ext(transcriptPath))
	if ext != ".jsonl" && ext != ".ndjson" && ext != ".json" {
		return nil
	}
	f, err := os.Open(transcriptPath)
	if err != nil {
		return nil
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() || info.Size() == 0 {
		return nil
	}

	offset := int64(0)
	if info.Size() > transcriptTailBytes {
		offset = info.Size() - transcriptTailBytes
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return nil
		}
	}
	raw, err := io.ReadAll(io.LimitReader(f, transcriptTailBytes+64*1024))
	if err != nil || len(raw) == 0 {
		return nil
	}

	content := string(raw)
	if offset > 0 {
		// Drop potentially truncated first line after seeking into the middle of the file.
		if idx := strings.IndexByte(content, '\n'); idx >= 0 {
			content = content[idx+1:]
		}
	}

	var out []string
	for _, line := range strings.Split(content, "\n") {
		if !lineHasWriteMarker(line) {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			continue
		}
		if minTS > 0 {
			if ts := extractLineTimestamp(obj); ts > 0 && ts < minTS-minTSGraceSeconds {
				continue
			}
		}
		out = AppendModifiedPaths(out, obj, sessionProjectPath)
		if len(out) >= maxModifiedFiles {
			break
		}
	}
	return out
}

func lineHasWriteMarker(line string) bool {
	if len(line) < 16 {
		return false
	}
	for _, m := range writeLineFastMarkers {
		if strings.Contains(line, m) {
			return true
		}
	}
	return false
}

func extractLineTimestamp(obj map[string]any) int64 {
	for _, key := range []string{"created_at", "timestamp", "ts"} {
		v, ok := obj[key]
		if !ok || v == nil {
			continue
		}
		switch val := v.(type) {
		case string:
			tStr := strings.TrimSpace(val)
			if tStr == "" {
				continue
			}
			for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
				if parsed, err := time.Parse(layout, tStr); err == nil {
					return parsed.Unix()
				}
			}
		case float64:
			if val > 0 {
				if val >= 1_000_000_000_000 {
					return int64(val) / 1000
				}
				return int64(val)
			}
		}
	}
	return 0
}

// AppendModifiedPaths extracts only file names from an already decoded
// event. Native collectors must not retain the arguments or reopen the log.
func AppendModifiedPaths(paths []string, obj map[string]any, cwd string) []string {
	if len(paths) >= maxModifiedFiles {
		return paths
	}
	for _, raw := range extractWritePathsFromRecord(obj) {
		path := normalizeModifiedFilePath(raw, cwd)
		if path == "" || len(path) > 4096 || strings.ContainsAny(path, "\x00\r\n") || redact.Sanitize(path) != path {
			continue
		}
		if slices.ContainsFunc(paths, func(old string) bool { return strings.EqualFold(old, path) }) {
			continue
		}
		paths = append(paths, path)
		if len(paths) >= maxModifiedFiles {
			break
		}
	}
	return paths
}

func extractWritePathsFromRecord(obj map[string]any) []string {
	var paths []string

	// 1) Antigravity / OpenAI style: top-level tool_calls[]
	if calls, ok := obj["tool_calls"].([]any); ok {
		for _, item := range calls {
			tc, ok := item.(map[string]any)
			if !ok {
				continue
			}
			name, args := unwrapToolCall(tc)
			paths = append(paths, extractPathsForTool(name, args)...)
		}
	}

	// 2) Claude Code / Factory style: message.content[] with type=="tool_use"
	if msg, ok := obj["message"].(map[string]any); ok {
		if blocks, ok := msg["content"].([]any); ok {
			for _, item := range blocks {
				b, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if typ, _ := b["type"].(string); typ != "tool_use" {
					continue
				}
				name, _ := b["name"].(string)
				paths = append(paths, extractPathsForTool(name, b["input"])...)
			}
		}
	}

	// 3) Codex style: response_item.payload (custom_tool_call / function_call)
	if payload, ok := obj["payload"].(map[string]any); ok {
		pType, _ := payload["type"].(string)
		if pType == "custom_tool_call" || pType == "function_call" {
			name, _ := payload["name"].(string)
			argVal := payload["input"]
			if argVal == nil {
				argVal = payload["arguments"]
			}
			paths = append(paths, extractPathsForTool(name, argVal)...)
		}
	}

	// 4) Generic single tool-event record (e.g. tool_name + tool_input)
	if name, ok := obj["tool_name"].(string); ok && name != "" {
		argVal := obj["tool_input"]
		if argVal == nil {
			argVal = obj["input"]
		}
		paths = append(paths, extractPathsForTool(name, argVal)...)
	}

	return paths
}

func unwrapToolCall(tc map[string]any) (string, any) {
	name, _ := tc["name"].(string)
	if fn, ok := tc["function"].(map[string]any); ok {
		if name == "" {
			name, _ = fn["name"].(string)
		}
		if args, ok := fn["arguments"]; ok && args != nil {
			return name, args
		}
	}
	for _, k := range []string{"arguments", "args", "input"} {
		if v, ok := tc[k]; ok && v != nil {
			return name, v
		}
	}
	return name, nil
}

func extractPathsForTool(toolName string, rawArgs any) []string {
	normName := strings.ToLower(strings.TrimSpace(toolName))
	if idx := strings.LastIndexAny(normName, ".:/"); idx >= 0 && idx+1 < len(normName) {
		normName = normName[idx+1:]
	}

	// Codex `exec` wrapper can invoke tools.apply_patch("*** Begin Patch\n...") inside its input string.
	if normName == "exec" {
		if s, ok := rawArgs.(string); ok && strings.Contains(s, "apply_patch") {
			return extractApplyPatchPaths(s)
		}
		return nil
	}

	if !writeToolNames[normName] {
		return nil
	}

	if normName == "apply_patch" || normName == "patch" {
		switch v := rawArgs.(type) {
		case string:
			return extractApplyPatchPaths(v)
		case map[string]any:
			for _, k := range []string{"patch", "input", "diff", "content"} {
				if s, ok := v[k].(string); ok && s != "" {
					if ps := extractApplyPatchPaths(s); len(ps) > 0 {
						return ps
					}
				}
			}
		}
	}

	var argMap map[string]any
	switch v := rawArgs.(type) {
	case map[string]any:
		argMap = v
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "{") {
			_ = json.Unmarshal([]byte(trimmed), &argMap)
		} else if strings.Contains(trimmed, "*** ") {
			return extractApplyPatchPaths(trimmed)
		}
	}
	if argMap == nil {
		return nil
	}
	var out []string
	for _, key := range writePathArgKeys {
		if s, ok := argMap[key].(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	// MultiEdit or nested edits list may occasionally carry per-item file paths.
	if edits, ok := argMap["edits"].([]any); ok {
		for _, item := range edits {
			if em, ok := item.(map[string]any); ok {
				for _, key := range writePathArgKeys {
					if s, ok := em[key].(string); ok && strings.TrimSpace(s) != "" {
						out = append(out, s)
					}
				}
			}
		}
	}
	return out
}

func extractApplyPatchPaths(text string) []string {
	normalized := unescapePatchText(text)
	matches := applyPatchFileRe.FindAllStringSubmatch(normalized, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		p := strings.TrimSpace(m[1])
		p = strings.Trim(p, `"'`)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// unescapePatchText decodes paired escape sequences left-to-right so Windows paths like
// `C:\\Vibe_Coding\\next-search\\readme.md` decode `\\` into `\` before inspecting `\n`/`\r`.
func unescapePatchText(text string) string {
	if !strings.ContainsRune(text, '\\') {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+1 < len(text) {
			next := text[i+1]
			switch next {
			case '\\':
				b.WriteByte('\\')
				i++
				continue
			case 'n':
				b.WriteByte('\n')
				i++
				continue
			case 'r':
				if i+3 < len(text) && text[i+2] == '\\' && text[i+3] == 'n' {
					b.WriteByte('\n')
					i += 3
					continue
				}
				b.WriteByte('\n')
				i++
				continue
			case '"':
				b.WriteByte('"')
				i++
				continue
			}
		}
		b.WriteByte(text[i])
	}
	return b.String()
}

func normalizeModifiedFilePath(rawPath, sessionProjectPath string) string {
	s := strings.TrimSpace(rawPath)
	s = strings.Trim(s, `"'`)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		if u, err := url.Parse(s); err == nil && u.Path != "" {
			s = u.Path
		} else {
			s = strings.TrimPrefix(strings.TrimPrefix(s, "file://"), "FILE://")
		}
		if unesc, err := url.PathUnescape(s); err == nil {
			s = unesc
		}
	}
	// Normalize "/C:/..." URI-style Windows path.
	if len(s) >= 3 && (s[0] == '/' || s[0] == '\\') && isASCIIAlphaByte(s[1]) && s[2] == ':' {
		s = s[1:]
	}
	if !isAbsPathCrossPlatform(s) {
		base := strings.TrimSpace(sessionProjectPath)
		if base == "" {
			return ""
		}
		s = filepath.Join(base, s)
	}
	if len(s) >= 2 && isASCIIAlphaByte(s[0]) && s[1] == ':' {
		s = strings.ToUpper(s[:1]) + s[1:]
		if runtime.GOOS == "windows" {
			s = filepath.FromSlash(s)
		}
	}
	return filepath.Clean(s)
}

func isAbsPathCrossPlatform(p string) bool {
	if filepath.IsAbs(p) {
		return true
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\\`) {
		return true
	}
	if len(p) >= 3 && isASCIIAlphaByte(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		return true
	}
	return false
}

func isASCIIAlphaByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
