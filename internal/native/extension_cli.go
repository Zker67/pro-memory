package native

// Local file formats cross-checked against Wake v0.10.4's kimi, grok,
// codebuddy, qoder and kiro adapters. Only visible turns enter this index.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

func matchCLISource(host, path string) bool {
	name := strings.ToLower(filepath.Base(path))
	if strings.HasPrefix(name, ".") {
		return false
	}
	switch host {
	case "kiro":
		return matchKiroV2(path)
	case "codebuddy":
		return matchLineSource("workbuddy", path)
	case "qoder":
		return cliProjectFile(path, true)
	case "grok":
		if name != "updates.jsonl" {
			return false
		}
		// Only the main update stream belongs to a session. Grok's
		// subagents directories contain a registry, not a second transcript.
		bucket := filepath.Dir(filepath.Dir(path))
		return filepath.Base(bucket) != "subagents" && filepath.Base(filepath.Dir(path)) != "subagents"
	case "kimi":
		agents := filepath.Dir(filepath.Dir(path))
		session := filepath.Base(filepath.Dir(agents))
		return name == "wire.jsonl" && filepath.Base(agents) == "agents" && (strings.HasPrefix(session, "session_") || strings.HasPrefix(session, "ses_"))
	}
	return false
}

func cliMetadataPaths(host, root, path string) []string {
	var file string
	switch host {
	case "kiro":
		file = strings.TrimSuffix(path, filepath.Ext(path)) + ".json"
	case "grok":
		file = filepath.Join(filepath.Dir(path), "summary.json")
		if marker := grokCWDMarker(root, path); marker != "" && within(root, file) {
			return []string{file, marker}
		}
	case "kimi":
		sessions := filepath.Dir(filepath.Dir(kimiSessionDir(path)))
		var paths []string
		index := filepath.Join(filepath.Dir(sessions), "session_index.jsonl")
		if filepath.Base(sessions) == "sessions" && within(root, index) {
			paths = append(paths, index)
		}
		state := filepath.Join(kimiSessionDir(path), "state.json")
		if within(root, state) && filepath.Base(filepath.Dir(path)) == "main" {
			paths = append(paths, state)
		}
		return paths
	default:
		return nil
	}
	if !within(root, file) {
		return nil
	}
	return []string{file}
}

func parseCLISource(ctx context.Context, host, path, root string, start Cursor, size int64, emit func(Record) error) (Cursor, error) {
	if err := ctx.Err(); err != nil {
		return start, err
	}
	if !matchCLISource(host, path) || !within(root, path) || !realPath(path) || start.Offset < 0 || start.Offset > size {
		return start, errExtraFormat
	}
	// WorkBuddy and CodeBuddy share both the project layout and response envelope.
	if host == "codebuddy" {
		return parseLineSource(ctx, "workbuddy", path, root, start, size, emit)
	}
	if host != "kiro" && host != "grok" && start.Offset != 0 {
		return start, errExtraFormat
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return start, err
	}
	f, err := os.OpenInRoot(root, relative)
	if err != nil {
		return start, err
	}
	defer f.Close()
	reader := bufio.NewReaderSize(io.NewSectionReader(f, start.Offset, size-start.Offset), 64<<10)
	next := start
	session := redact.Sanitize(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	var side map[string]any
	if host == "kiro" || host == "grok" {
		if paths := cliMetadataPaths(host, root, path); len(paths) > 0 && realPath(paths[0]) {
			extraMetadata(root, paths[0], &side)
		}
	}
	if host == "kiro" {
		sideMetadata(ctx, host, session, side)
	}
	var replay cliReplay
	var tree qoderTree
	switch host {
	case "kimi":
		replay.session = redact.Sanitize(filepath.Base(kimiSessionDir(path)))
		replay.cwd = kimiWorkspace(ctx, root, path, replay.session)
		kimiTitle(ctx, root, path, replay.session)
		if agent := filepath.Base(filepath.Dir(path)); agent != "main" {
			replay.session += "/" + redact.Sanitize(agent)
			replay.subagent = true
		}
	case "grok":
		replay.session = redact.Sanitize(filepath.Base(filepath.Dir(path)))
		sideMetadata(ctx, host, replay.session, side)
		info, _ := side["info"].(map[string]any)
		replay.cwd = transcriptMeta(info, "cwd")
		if replay.cwd == "" {
			replay.cwd = grokWorkspace(root, path)
		}
		return replay.grok(ctx, f, reader, start, size, emit)
	case "qoder":
		tree.session = cliProjectSession(path)
		tree.subagent = cliSubagentDir(path) != ""
		tree.fileIdentity = tree.subagent || filepath.Base(filepath.Dir(path)) == "transcript" || qwenProject(path)
	}
	for {
		if err := ctx.Err(); err != nil {
			return start, err
		}
		line, err := transcriptLine(reader)
		if err == io.EOF {
			// Fork and branch changes can retract pending messages. A partial or
			// truncated snapshot must never be interpreted as an intentional reset.
			if (host == "qoder" || host == "kimi") && (len(line) != 0 || size == 0) {
				return start, io.ErrUnexpectedEOF
			}
			break
		}
		if err != nil {
			return start, err
		}
		pos := next.Offset
		next.Offset += int64(len(line))
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var row map[string]any
		if json.Unmarshal(line, &row) != nil || row == nil {
			return start, fmt.Errorf("invalid %s event at byte %d", host, pos)
		}
		switch host {
		case "kiro":
			err = kiroMessage(row, pos, session, transcriptMeta(side, "cwd"), emit)
		case "qoder":
			err = tree.add(row, pos)
		case "kimi":
			err = replay.kimi(row, pos)
		}
		if err != nil {
			return start, err
		}
	}
	switch host {
	case "kiro":
		return next, nil
	case "qoder":
		err = tree.publish(ctx, emit)
	default:
		err = replay.publish(ctx, emit)
	}
	if err != nil {
		return start, err
	}
	return Cursor{}, nil
}

var errCLISize = errors.New("conversation exceeds local replay budget")

func kiroMessage(row map[string]any, pos int64, session, cwd string, emit func(Record) error) error {
	var role string
	switch row["kind"] {
	case "Prompt":
		role = "user"
	case "AssistantMessage":
		role = "assistant"
	default:
		return nil
	}
	data, _ := row["data"].(map[string]any)
	meta, _ := data["meta"].(map[string]any)
	blocks, _ := data["content"].([]any)
	var parts []string
	for _, block := range blocks {
		b, _ := block.(map[string]any)
		if b["kind"] == "text" {
			parts = append(parts, transcriptString(b, "data"))
		}
	}
	text := transcriptText(strings.Join(parts, "\n"))
	if text == "" {
		return nil
	}
	id := extraFirst(row, "uuid", "id")
	if id == "" {
		id = transcriptFallbackID(pos, meta, transcriptKey(role, text))
	}
	return emit(Record{ID: id, Session: session, CWD: cwd, Role: role, Text: text, Timestamp: transcriptStamp(meta["timestamp"])})
}
