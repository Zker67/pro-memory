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

	"github.com/klauspost/compress/zstd"
)

func harnessGeneration(name string) (int, bool) {
	stem, ok := strings.CutSuffix(strings.TrimSuffix(strings.ToLower(name), ".zstd"), ".jsonl")
	if !ok {
		return 0, false
	}
	if stem == "session" {
		return 0, true
	}
	raw, ok := strings.CutPrefix(stem, "session.v")
	if !ok || raw == "" || raw[0] < '1' || raw[0] > '9' {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	return n, err == nil
}

// A migration leaves the previous generation on disk. Only consider regular
// sibling logs. Never resolve an attachment or a path from the transcript.
func currentHarnessLog(path string) (bool, error) {
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	latest, version := "", -1
	var modified int64
	for _, entry := range entries {
		n, ok := harnessGeneration(entry.Name())
		if !ok || n < version || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return false, err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			continue
		}
		ts := info.ModTime().UnixNano()
		if n > version || ts > modified || ts == modified && strings.HasSuffix(strings.ToLower(entry.Name()), ".zstd") {
			version, modified, latest = n, ts, entry.Name()
		}
	}
	return latest == "" || strings.EqualFold(latest, filepath.Base(path)), nil
}

type harnessState struct {
	Version               int
	Next, SeedLength, Cut int64
	Sequenced, Seeded     bool
	Owner                 string
}

func (s *lineSourceState) harnessEvent(row map[string]any, path string) (Record, error) {
	h := &s.Harness
	kind := transcriptString(row, "type")
	if s.Number == 1 {
		version, _ := harnessGeneration(filepath.Base(path))
		id := transcriptMeta(row, "id")
		if kind != "session" || id == "" || version > 4 ||
			(row["version"] != nil && row["version"] != float64(version)) {
			return Record{}, errExtraFormat
		}
		s.Session, s.CWD = id, transcriptMeta(row, "cwd")
		depth, _ := row["delegationDepth"].(float64)
		s.Subagent = row["origin"] == "subagent" || row["isSubagent"] == true || depth > 0
		h.Version, h.Sequenced = version, version == 4
		h.Owner = extraFirst(row, "parentSession", "parentSessionId")
		h.Seeded = row["isSeeded"] == true
		if length, _ := row["seedLength"].(float64); h.Owner != "" && length > 0 {
			h.SeedLength = int64(length)
		}
		if h.Seeded && (h.Owner == "" || h.Owner == id) {
			h.Owner = "inherited:" + id
		}
		return Record{}, nil
	}
	if kind == "session" {
		return Record{}, errors.New("duplicate harness header")
	}
	seq, ok := row["seq"].(float64)
	if ok {
		if seq < 0 || seq > 1<<53-1 || seq != float64(int64(seq)) || h.Sequenced && int64(seq) != h.Next {
			return Record{}, errors.New("non-contiguous harness events")
		}
		h.Next, h.Sequenced = int64(seq)+1, true
	} else if h.Version == 4 {
		return Record{}, errors.New("missing harness event sequence")
	}
	data, _ := row["data"].(map[string]any)
	if data == nil {
		data = row
	}
	if kind == "session/end-seed" && data["inherited"] == true && s.Number >= h.Cut {
		h.Seeded = false
	}
	// A replacement is an abbreviated view for the model, not a new turn.
	if op, _ := row["surfaceOp"].(map[string]any); op["op"] == "replace" {
		return Record{}, nil
	}
	role := ""
	switch kind {
	case "user/message":
		role = "user"
	case "assistant/message":
		role = "assistant"
		if msg, _ := data["message"].(map[string]any); msg != nil {
			data = msg
		}
	case "message":
		role = transcriptString(row, "role")
	}
	if role != "user" && role != "assistant" {
		return Record{}, nil
	}
	if op := row["surfaceOp"]; op != nil && op != "append" {
		return Record{}, errors.New("unknown harness message operation")
	}
	if role == "user" {
		source, _ := data["source"].(map[string]any)
		if source["kind"] != nil && source["kind"] != "user" {
			return Record{}, nil
		}
		if source["kind"] == nil && row["surfaceOp"] == "append" {
			return Record{}, errors.New("missing harness user source")
		}
	}
	body := data["content"]
	if body == nil {
		body = data["text"]
	}
	r := Record{ID: transcriptMeta(data, "id"), Role: role, Text: transcriptContent(body)}
	if r.ID == "" && ok {
		r.ID = "event:" + strconv.FormatInt(int64(seq), 10)
	}
	for _, field := range []string{"time", "timestamp", "createdAt"} {
		if ts := transcriptStamp(row[field]); ts != 0 {
			r.Timestamp = ts
			break
		}
	}
	if h.Seeded || h.SeedLength > 0 && (!ok || int64(seq) < h.SeedLength) {
		r.OwnerSession = h.Owner
	}
	return r, nil
}

// Nested forks copy the parent's seed markers, too. Locate the last marker
// before releasing any turns. Only seeded sessions need this metadata pass.
// Use the same open file, including markers beyond a first JSONL scan slice.
func inheritedBoundary(ctx context.Context, f *os.File, packed bool) (int64, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	var src io.Reader = io.NewSectionReader(f, 0, info.Size())
	if packed {
		dec, err := zstd.NewReader(src, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return 0, err
		}
		defer dec.Close()
		src = dec
	}
	br := bufio.NewReaderSize(src, 64<<10)
	var offset, number, last int64
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		line, err := transcriptLine(br)
		if err == io.EOF {
			return last, nil
		}
		if err != nil {
			return 0, err
		}
		offset += int64(len(line))
		if packed && offset > 256<<20 {
			return 0, errors.New("expanded session exceeds 256 MiB")
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		number++
		if !bytes.Contains(line, []byte("end-seed")) {
			continue
		}
		var event struct {
			Type string
			Data struct{ Inherited bool }
		}
		if json.Unmarshal(line, &event) == nil && event.Type == "session/end-seed" && event.Data.Inherited {
			last = number
		}
	}
}
