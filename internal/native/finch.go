package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

func matchFinch(host, path string) bool {
	name := filepath.Base(path)
	return host == "finch" && !strings.HasPrefix(name, ".") && strings.EqualFold(filepath.Ext(name), ".jsonl")
}

// Finch batches several events onto one physical line. The first pass only
// decodes the graph and small header fields, never tool output or message text.
type finchEvent struct {
	Kind, Type, ID, ParentID, CustomType, Namespace, Key, Op string
}

func walkFinchEvents(ctx context.Context, f *os.File, size int64, visit func(int, finchEvent, []byte) error) error {
	seq := 0
	return walkSnapshotLines(ctx, f, size, func(pos int64, line []byte) error {
		event := func(raw []byte) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			var ev finchEvent
			if json.Unmarshal(raw, &ev) != nil {
				return fmt.Errorf("invalid Finch event at byte %d", pos)
			}
			seq++
			return visit(seq, ev, raw)
		}
		if line[0] != '[' {
			return event(line)
		}
		var batch []json.RawMessage
		if json.Unmarshal(line, &batch) != nil {
			return fmt.Errorf("invalid Finch batch at byte %d", pos)
		}
		for _, raw := range batch {
			if err := event(raw); err != nil {
				return err
			}
		}
		return nil
	})
}

type finchNode struct {
	parent string
	seq    int
	active bool
}

type finchIndex struct {
	meta                        SessionMetadata
	cwd, parent, tip, fork      string
	nodes                       map[string]finchNode
	header                      bool
	bytes, forkMarker, titleSeq int
}

func (index *finchIndex) add(seq int, ev finchEvent, raw []byte) error {
	switch ev.Kind {
	case "header":
		if index.header {
			return nil
		}
		index.header = true
	case "entry":
		if ev.ID == "" {
			return nil
		}
		index.bytes += len(ev.ID) + len(ev.ParentID)
		if index.bytes > 32<<20 || len(index.nodes) >= 100000 {
			return errCLISize
		}
		index.nodes[ev.ID] = finchNode{parent: ev.ParentID, seq: seq}
		if ev.Type != "custom" || (ev.CustomType != "finch.session_info" && ev.CustomType != "finch.session_fork_committed") {
			return nil
		}
	case "value":
		if ev.Op != "set" || (ev.Namespace != "pi.session.name" && !(ev.Namespace == "pi.branch.tip" && ev.Key == "main")) {
			return nil
		}
	default:
		return nil
	}
	var row map[string]any
	if err := json.Unmarshal(raw, &row); err != nil {
		return errExtraFormat
	}
	var title string
	switch ev.Kind {
	case "header":
		if id := transcriptMeta(row, "id"); id != "" {
			index.meta.Session = id
		}
		index.cwd, index.parent = transcriptMeta(row, "cwd"), transcriptMeta(row, "parentSessionId")
	case "entry":
		if ev.CustomType == "finch.session_fork_committed" {
			index.fork = metadataField(row, "data", "entryId")
			index.forkMarker = seq
		} else {
			title = metadataField(row, "data", "name")
		}
	case "value":
		if ev.Namespace == "pi.branch.tip" {
			// A null tip is a temporary marker while a response is streaming.
			if id := transcriptString(row, "value"); id != "" {
				index.tip = id
			}
		} else {
			title = transcriptMeta(row, "value")
		}
	}
	if cleanMetadataTitle(title) != "" {
		index.meta.Title = title
		index.titleSeq = seq
	}
	return nil
}

func (index *finchIndex) unconfirmedFork() bool {
	return index.parent != "" && index.parent != index.meta.Session && index.forkMarker == 0
}

func (index *finchIndex) selectBranch() (int, error) {
	// Older journals have no usable tip. Preserve their committed entries
	// in file order instead of discarding the entire session.
	if _, ok := index.nodes[index.tip]; !ok {
		index.tip = ""
	}
	for id := index.tip; id != ""; {
		node, ok := index.nodes[id]
		if !ok {
			break
		}
		if node.active {
			return 0, errors.New("cyclic Finch branch")
		}
		node.active = true
		index.nodes[id] = node
		id = node.parent
	}
	if index.parent == "" || index.parent == index.meta.Session {
		return 0, nil
	}
	index.meta.ParentSession, index.meta.Relation = index.parent, "fork"
	// A watcher may see copied turns before the commit marker arrives.
	// Until then the transcript is readable only as inherited history.
	// The next append is a new full snapshot with a verifiable cutoff.
	if index.unconfirmedFork() {
		index.meta.Title = ""
		return 0, nil
	}
	cut := index.forkMarker
	if node, ok := index.nodes[index.fork]; ok {
		// Switching to an earlier ancestor can remove the original cut
		// from the active branch. The inherited entries remain copies.
		cut = node.seq
	}
	if index.titleSeq <= cut {
		index.meta.Title = ""
	}
	return cut, nil
}

func parseFinch(ctx context.Context, host, path, root string, start Cursor, size int64, emit func(Record) error) (Cursor, error) {
	if err := ctx.Err(); err != nil {
		return start, err
	}
	if !matchFinch(host, path) || start.Offset != 0 {
		return start, errExtraFormat
	}
	f, available, err := openTranscriptSnapshot(root, path)
	if err != nil {
		return start, err
	}
	defer f.Close()
	if size > available {
		return start, io.ErrUnexpectedEOF
	}
	err = readFinch(ctx, f, path, size, emit)
	return Cursor{}, err
}

func backfillFinch(ctx context.Context, root, path string) error {
	f, size, err := openTranscriptSnapshot(root, path)
	if err != nil {
		return err
	}
	defer f.Close()
	return readFinch(ctx, f, path, size, nil)
}

func readFinch(ctx context.Context, f *os.File, path string, size int64, emit func(Record) error) error {
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	index := finchIndex{nodes: make(map[string]finchNode)}
	index.meta.Session = redact.Sanitize(stem[strings.LastIndexByte(stem, '_')+1:])
	if err := walkFinchEvents(ctx, f, size, index.add); err != nil {
		return err
	}
	cut, err := index.selectBranch()
	if err != nil {
		return err
	}
	var previous string
	err = walkFinchEvents(ctx, f, size, func(seq int, ev finchEvent, raw []byte) error {
		node := index.nodes[ev.ID]
		if ev.Kind != "entry" || ev.Type != "message" || seq != node.seq || seq <= cut || index.tip != "" && !node.active {
			return nil
		}
		var row map[string]any
		if json.Unmarshal(raw, &row) != nil {
			return errExtraFormat
		}
		msg, _ := row["message"].(map[string]any)
		role := transcriptString(msg, "role")
		if role != "user" && role != "assistant" || exportHidden(row) || exportHidden(msg) || msg["runtimeContextCarrier"] == true {
			return nil
		}
		if role == "assistant" && !index.unconfirmedFork() {
			if model := transcriptMeta(msg, "model"); model != "" {
				index.meta.Model = model
			}
			usage, _ := msg["usage"].(map[string]any)
			index.meta.Tokens += min(metadataTokens(usage, "totalTokens"), math.MaxInt64-index.meta.Tokens)
		}
		if emit == nil {
			return nil
		}
		text := snapshotVisibleText(msg["content"])
		if text == "" {
			return nil
		}
		ts := transcriptStamp(row["timestamp"])
		if ts == 0 {
			ts = transcriptStamp(msg["timestamp"])
		}
		r := Record{Session: index.meta.Session, ID: transcriptMeta(row, "id"), CWD: index.cwd, Parent: previous, Role: role, Text: text, Timestamp: ts}
		if index.unconfirmedFork() {
			r.OwnerSession, r.HistoryOnly = index.parent, true
		}
		previous = r.ID
		return emit(r)
	})
	if err == nil {
		recordMetadata(ctx, index.meta)
	}
	return err
}
