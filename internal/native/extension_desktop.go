package native

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

// Craft's workspace transcript and Doubao Work's local trajectory are
// desktop snapshots, not the provider's background tool transcripts.
func matchDesktopSource(host, path string) bool {
	dir, name := filepath.Split(filepath.Clean(path))
	parent := filepath.Clean(dir)
	switch host {
	case "craft":
		return name == "session.jsonl" && filepath.Base(filepath.Dir(parent)) == "sessions"
	case "doubao":
		return name == "trajectory.jsonl" && filepath.Base(parent) == "system" && filepath.Base(filepath.Dir(filepath.Dir(parent))) == "agents"
	}
	return false
}

// Craft serializes both project and workspace paths in portable notation.
// Read only the header. Resolving a name does not grant access to the target.
func craftDirectory(header map[string]any, sessionDir string) string {
	dir := extraFirst(header, "workingDirectory", "workspaceRootPath")
	portable := strings.ReplaceAll(dir, "\\", "/")
	for _, prefix := range []string{"~", "{{SESSION_PATH}}"} {
		if portable != prefix && !strings.HasPrefix(portable, prefix+"/") {
			continue
		}
		root := sessionDir
		if prefix == "~" {
			var err error
			root, err = os.UserHomeDir()
			if err != nil {
				return ""
			}
		}
		rel := filepath.FromSlash(strings.TrimPrefix(strings.TrimPrefix(portable, prefix), "/"))
		if rel != "" && !filepath.IsLocal(rel) {
			return ""
		}
		return redact.Sanitize(filepath.Join(root, rel))
	}
	return dir
}

func doubaoSession(path, role string) (session string, subagent bool) {
	agent := filepath.Dir(filepath.Dir(path))
	name := filepath.Base(agent)
	session = redact.Sanitize(filepath.Base(filepath.Dir(filepath.Dir(agent))) + "/" + name)
	if role != "" {
		return session, role != "main"
	}
	return session, !strings.HasPrefix(name, "m_")
}

func parseDesktopSource(ctx context.Context, host, path, root string, start Cursor, size int64, emit func(Record) error) (Cursor, error) {
	if !within(root, path) || !realPath(path) || !matchDesktopSource(host, path) {
		return start, errExtraFormat
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return start, errExtraFormat
	}
	f, err := os.OpenInRoot(root, rel)
	if err != nil {
		return start, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(io.NewSectionReader(f, 0, size), 64<<10)
	sessionDir := filepath.Dir(path)
	var session, cwd, owner, branchPoint, prev string
	var assigned []Record
	step := 0
	sub := false
	if host == "doubao" {
		var role string
		assigned, role, err = doubaoAssignments(root, filepath.Join(sessionDir, "assignment.md"))
		if err != nil {
			return start, err
		}
		session, sub = doubaoSession(path, role)
		if len(assigned) > 0 && assigned[0].Text != "" {
			rec := assigned[0]
			rec.ID, rec.Session, rec.Role, rec.Subagent = "assignment", session, "user", sub
			if err := emit(rec); err != nil {
				return start, err
			}
			prev = rec.ID
		}
	}
	for n := 0; ; n++ {
		if err := ctx.Err(); err != nil {
			return start, err
		}
		line, err := transcriptLine(r)
		if err == io.EOF && len(line) == 0 {
			break
		}
		if err != nil && err != io.EOF {
			return start, err
		}
		// Craft atomically replaces a complete snapshot without a final newline.
		if err == io.EOF && host == "doubao" {
			return start, io.ErrUnexpectedEOF
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var row map[string]any
		if json.Unmarshal(line, &row) != nil || row == nil {
			return start, errExtraFormat
		}
		if host == "craft" && session == "" {
			if row["type"] != nil {
				return start, errExtraFormat
			}
			if row["hidden"] == true || row["taskDraft"] == true {
				return Cursor{}, nil
			}
			rel, err := filepath.Rel(root, sessionDir)
			if err != nil {
				return start, err
			}
			session = redact.Sanitize(filepath.ToSlash(rel))
			cwd = craftDirectory(row, sessionDir)
			extensionEventMetadata(ctx, host, session, row)
			branchPoint = transcriptMeta(row, "branchFromMessageId")
			// The same SDK transcript may also be collected through Claude. Keep
			// the presentation copy for browsing, with a single extraction owner.
			if sdk := transcriptMeta(row, "sdkSessionId"); sdk != "" && !strings.HasPrefix(transcriptString(row, "model"), "pi/") {
				owner = "claude/" + sdk
			}
			continue
		}
		role := transcriptString(row, "type")
		ts := transcriptStamp(row["timestamp"])
		if host == "doubao" {
			role = transcriptString(row, "role")
			if role == "user" {
				step++
			}
			if step < len(assigned) {
				ts = assigned[step].Timestamp
			}
		} else if role == "plan" {
			role = "assistant"
		}
		id := transcriptMeta(row, "id")
		if id == "" {
			id = "row-" + strconv.Itoa(n)
		}
		origin := owner
		if branchPoint != "" {
			origin = "inherited/" + branchPoint
			if id == branchPoint {
				branchPoint = ""
			}
		}
		if (role != "user" && role != "assistant") || row["hidden"] == true || row["isStreaming"] == true || transcriptString(row, "parentToolUseId") != "" {
			continue
		}
		body := transcriptContent(row["content"])
		if body == "" {
			continue
		}
		rec := Record{ID: id, Session: session, CWD: cwd, Role: role, Text: body, Timestamp: ts, Parent: prev, Subagent: sub, OwnerSession: origin}
		if err := emit(rec); err != nil {
			return start, err
		}
		prev = id
	}
	if session == "" {
		return start, errExtraFormat
	}
	return Cursor{}, nil
}

// Only the first request is missing from trajectory.jsonl. Later sections
// supply timestamps, never a second copy of the corresponding user turn.
func doubaoAssignments(root, path string) ([]Record, string, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, "", errExtraFormat
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	if !info.Mode().IsRegular() || !realPath(path) || info.Size() > 4<<20 {
		return nil, "", errExtraFormat
	}
	f, err := os.OpenInRoot(root, rel)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4<<20))
	if err != nil {
		return nil, "", err
	}
	sections, role := parseDoubaoAssignments(data, false)
	return sections, role, nil
}

func parseDoubaoAssignments(data []byte, headerOnly bool) ([]Record, string) {
	var sections []Record
	var role string
	var first strings.Builder
	for line := range strings.SplitSeq(string(data), "\n") {
		if len(sections) == 0 {
			if value, ok := strings.CutPrefix(line, "- Role:"); ok {
				role = strings.ToLower(strings.TrimSpace(value))
			}
		}
		if header, ok := strings.CutPrefix(line, "## ["); ok {
			date, _, closed := strings.Cut(header, "]")
			if ts := transcriptStamp(date); closed && ts > 0 {
				if headerOnly {
					return nil, role
				}
				sections = append(sections, Record{Timestamp: ts})
				continue
			}
		}
		if len(sections) == 1 {
			first.WriteString(line)
			first.WriteByte('\n')
		}
	}
	if len(sections) > 0 {
		sections[0].Text = transcriptText(first.String())
	}
	return sections, role
}
