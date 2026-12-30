package native

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// A rollover keeps the session UUID and gives each new physical file a
// separate thread UUID. Only consider sibling names in the authorised folder.
// The map is scoped to one scan; a later sweep must discover new volumes.
type primaryVolumes map[string][]string

var rolloutVolumeName = regexp.MustCompile(`^rollout-.+-([0-9a-fA-F-]{36})(?:_([0-9a-fA-F-]{36}))?\.jsonl(?:\.zst)?$`)
var errVolumeBoundary = errors.New("invalid Codex volume boundary")

type volumeCut struct {
	Session string `json:"-"`
	Thread  string `json:"thread_id"`
	Offset  int64  `json:"end_byte_offset"`
	End     int64  `json:"end_ordinal_exclusive"`
}

func (volumes primaryVolumes) boundary(path string) (*volumeCut, error) {
	parts := rolloutVolumeName.FindStringSubmatch(filepath.Base(path))
	if parts == nil {
		return nil, nil
	}
	session, thread := parts[1], parts[2]
	if thread == "" {
		thread = session
	}
	dir := filepath.Dir(path)
	names, ok := volumes[dir]
	if !ok {
		list, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range list {
			if !entry.Type().IsRegular() || !strings.Contains(entry.Name(), "_") {
				continue
			}
			if p := rolloutVolumeName.FindStringSubmatch(entry.Name()); p != nil && p[2] != "" {
				names = append(names, entry.Name())
			}
		}
		if volumes != nil {
			volumes[dir] = names
		}
	}
	var cut *volumeCut
	for _, name := range names {
		if name == filepath.Base(path) || !strings.Contains(name, session+"_") {
			continue
		}
		child, err := readVolumeHeader(dir, name, session)
		if err != nil {
			return nil, err
		}
		if child == nil || child.Thread != thread {
			continue
		}
		if cut != nil && *cut != *child {
			return nil, errVolumeBoundary
		}
		cut = child
	}
	if cut != nil {
		cut.Session = session
	}
	return cut, nil
}

func readVolumeHeader(dir, name, session string) (*volumeCut, error) {
	f, err := os.OpenInRoot(dir, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var src io.Reader = f
	if strings.HasSuffix(name, ".zst") {
		dec, err := zstd.NewReader(f, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return nil, err
		}
		defer dec.Close()
		src = dec
	}
	// An incomplete or malformed successor must not release the rollback
	// suffix as fresh conversation. A later notification retries the read.
	line, err := bufio.NewReader(io.LimitReader(src, 4<<20)).ReadBytes('\n')
	if err != nil {
		return nil, errVolumeBoundary
	}
	var head struct {
		Type    string
		Ordinal int64
		Payload struct {
			Session string     `json:"session_id"`
			Cut     *volumeCut `json:"history_base"`
		}
	}
	if json.Unmarshal(line, &head) != nil || head.Type != "session_meta" {
		return nil, errVolumeBoundary
	}
	cut := head.Payload.Cut
	if cut != nil && (head.Payload.Session != session || cut.Offset <= 0 || cut.End <= 0 || cut.End != head.Ordinal || cut.Thread == "") {
		return nil, errVolumeBoundary
	}
	return cut, nil
}
