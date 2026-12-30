package historysource

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/store"
)

func toolLog(host, rel string) bool {
	switch host {
	case "gemini":
		return strings.HasPrefix(strings.ToLower(filepath.Base(rel)), "session-") && (strings.EqualFold(filepath.Ext(rel), ".json") || strings.EqualFold(filepath.Ext(rel), ".jsonl"))
	case "kilocode":
		return strings.EqualFold(filepath.Base(rel), "api_conversation_history.json")
	case "grok_bot":
		return strings.EqualFold(filepath.Ext(rel), ".blob") || strings.EqualFold(filepath.Ext(rel), ".kblob")
	default:
		return strings.EqualFold(filepath.Ext(rel), ".jsonl")
	}
}

// Sidecars are fixed siblings of a verified transcript. Never resolve paths
// supplied in messages, tool payloads, attachment URLs or session IDs.
func toolSidecar(host, rel string) (string, bool) {
	var name, side string
	switch host {
	case "kiro":
		name, side = "messages.jsonl", "session.json"
	case "grok":
		name, side = "updates.jsonl", "summary.json"
	case "doubao":
		name, side = "trajectory.jsonl", "assignment.md"
	default:
		return "", true
	}
	return filepath.Join(filepath.Dir(rel), side), strings.EqualFold(filepath.Base(rel), name)
}

type toolSnapshots struct {
	dir       *os.Root
	remaining int64
	opened    []*os.File
	checks    []func() bool
}

func (s *toolSnapshots) close() {
	for _, f := range s.opened {
		_ = f.Close()
	}
}

func (s *toolSnapshots) sidecar(rel string, optional bool) (io.Reader, error) {
	before, err := sourceStat(s.dir, rel)
	if optional && errors.Is(err, os.ErrNotExist) {
		s.checks = append(s.checks, func() bool {
			_, err := sourceStat(s.dir, rel)
			return errors.Is(err, os.ErrNotExist)
		})
		return nil, nil
	}
	if err != nil || before.Size() > 4<<20 || before.Size() > s.remaining {
		return nil, store.ErrHistoryUnavailable
	}
	file, err := s.dir.Open(rel)
	if err != nil {
		return nil, err
	}
	s.opened = append(s.opened, file)
	valid := func(info os.FileInfo, err error) bool {
		return err == nil && os.SameFile(before, info) && FileStamp(before) == FileStamp(info)
	}
	if !valid(file.Stat()) {
		return nil, store.ErrHistoryUnavailable
	}
	s.checks = append(s.checks, func() bool { return valid(sourceStat(s.dir, rel)) })
	s.remaining -= before.Size()
	return io.NewSectionReader(file, 0, before.Size()), nil
}

// A nil input indicates a missing, incomplete, or unsupported origin. Other
// verified copies may still be usable. A race after opening a file, however,
// invalidates the entire result, including statistics from earlier origins.
func (files *toolSnapshots) input(reader *store.Store, root, host, project string, src store.HistorySource) (*native.ToolInput, error) {
	dir := files.dir
	rel := src.RelativePath
	db := native.ToolDatabase(host, rel)
	if src.Incomplete || src.Restricted || src.ChildOnly || (!db && !toolLog(host, rel)) ||
		host == "deepseek_harness" && !strings.HasSuffix(src.Stamp, "|active=true") {
		return nil, nil
	}
	side, ok := toolSidecar(host, rel)
	if !ok {
		return nil, nil
	}
	info, err := sourceStat(dir, rel)
	stamp, _, _ := strings.Cut(src.Stamp, "|")
	if err != nil || !db && info.Size() > files.remaining || stamp == "" || stamp != liveHistoryStamp(dir, rel, info) ||
		!native.SourceMetadataCurrent(host, root, rel, src.Stamp, info) {
		return nil, nil
	}
	f, err := dir.Open(rel)
	if err != nil {
		return nil, nil
	}
	files.opened = append(files.opened, f)
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) || stamp != liveHistoryStamp(dir, rel, current) {
		return nil, store.ErrHistoryUnavailable
	}
	input := native.ToolInput{ReadSeeker: io.NewSectionReader(f, 0, current.Size()), RelativePath: rel, Root: root, Stamp: src.Stamp}
	if db {
		// Scope the budget to the selected rows, not the entire database.
		input.Database = current
	} else {
		files.remaining -= current.Size()
	}
	if host == "cursor" && !db {
		check := func() bool { return native.CursorToolProject(reader, root, rel, project, src.Stamp) }
		if !check() {
			return nil, store.ErrHistoryUnavailable
		}
		files.checks = append(files.checks, check)
	}
	if side != "" {
		input.Metadata, err = files.sidecar(side, host == "doubao")
		if err != nil {
			return nil, store.ErrHistoryUnavailable
		}
	}

	files.checks = append(files.checks, func() bool {
		after, err := sourceStat(dir, rel)
		return err == nil && os.SameFile(current, after) && stamp == liveHistoryStamp(dir, rel, after) && native.SourceMetadataCurrent(host, root, rel, src.Stamp, after)
	})

	return &input, nil
}
