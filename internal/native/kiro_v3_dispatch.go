package native

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
)

// A batch belongs to exactly one authorized Kiro source. The walker and
// notification router group each parent with its children. Only one parent's
// sanitized prompts need to stay in memory, and none enter a checkpoint.
type kiroBatchKey struct{}
type kiroBatch struct {
	root  string
	scan  *scanner
	path  string
	info  os.FileInfo
	tag   string
	index *kiroDispatchIndex
	err   error
}

type kiroDispatch struct {
	prompt Record
	title  string
}

type kiroDispatchIndex struct {
	byID    map[string]kiroDispatch
	digests map[string]string
	bytes   int
}

func newKiroDispatchIndex() *kiroDispatchIndex {
	return &kiroDispatchIndex{byID: make(map[string]kiroDispatch), digests: make(map[string]string)}
}

func (idx *kiroDispatchIndex) add(raw []byte) error {
	var row map[string]any
	if json.Unmarshal(raw, &row) != nil {
		return errExtraFormat
	}
	p, _ := row["payload"].(map[string]any)
	id := transcriptString(p, "subSessionId")
	if p["type"] != "sub_agent_start" || !kiroV3ID(id) || exportHidden(row) || exportHidden(p) {
		return nil
	}
	if _, ok := idx.byID[id]; ok {
		return nil
	}
	title := transcriptMeta(p, "explanation")
	text := transcriptString(p, "prompt")
	if text == "" {
		args, _ := p["toolArgs"].(map[string]any)
		text = transcriptString(args, "prompt")
	}
	prompt := Record{ID: "dispatch:" + id, Role: "user", Text: transcriptText(text), Timestamp: transcriptStamp(row["timestamp"])}
	idx.bytes += len(prompt.ID) + len(prompt.Text) + len(title)
	if idx.bytes > 32<<20 || len(idx.byID) >= 100000 {
		return errCLISize
	}
	idx.byID[id] = kiroDispatch{prompt, title}
	idx.digests[key(id)] = key(prompt.Text, title, strconv.FormatInt(prompt.Timestamp, 10))
	return nil
}

func kiroBatchFor(ctx context.Context, root string) *kiroBatch {
	if b, _ := ctx.Value(kiroBatchKey{}).(*kiroBatch); b != nil && b.root == root {
		return b
	}
	return &kiroBatch{root: root}
}

func (b *kiroBatch) remember(path string, info os.FileInfo, idx *kiroDispatchIndex, err error) {
	b.path, b.info, b.index, b.err = path, info, idx, err
	b.tag = stamp("kiro", b.root, path, info)
}

func (b *kiroBatch) lookup(ctx context.Context, src kiroV3Source, body bool) (*kiroDispatchIndex, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path := filepath.Join(src.dir, "messages.jsonl")
	if !within(b.root, path) {
		return nil, errGrant
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errExtraFormat
	}
	tag := stamp("kiro", b.root, path, info)
	if b.path == path && b.info != nil && os.SameFile(b.info, info) && b.tag == tag {
		if b.err != nil || !body || b.index.byID != nil {
			return b.index, b.err
		}
	}
	if !realPath(path) {
		return nil, errGrant
	}
	// A warm sweep needs only the signature of this child's dispatch.
	// Trust it only while the parent checkpoint matches the file on disk.
	if !body && b.scan != nil {
		progress, err := b.scan.st.NativeProgress(ctx, key("kiro", canonical(b.root), canonical(path)))
		if err != nil {
			return nil, err
		}
		if !progress.Failed && progress.Stamp == tag && progress.State != "" {
			idx := &kiroDispatchIndex{}
			if json.Unmarshal([]byte(progress.State), &idx.digests) == nil && idx.digests["workspace"] != "" {
				b.remember(path, info, idx, nil)
				return idx, nil
			}
		}
	}
	// A child-only notification or an older checkpoint may require the
	// parent. Resolve every dispatch in this one pass, including misses.
	if s := b.scan; s != nil && !Granted(s.st.HomeDir(), s.cfg, "kiro", b.root) {
		return nil, errGrant
	}
	idx := newKiroDispatchIndex()
	side, err := src.sidecar(b.root)
	if err != nil {
		return nil, err
	}
	idx.digests["workspace"] = key(kiroV3Workspace(side), transcriptMeta(side, "modelId"))
	f, size, err := openTranscriptSnapshot(b.root, path)
	if err == nil {
		defer f.Close()
		if size > 0 {
			err = walkSnapshotLines(ctx, f, size, func(_ int64, raw []byte) error {
				if !json.Valid(raw) {
					return errExtraFormat
				}
				if bytes.Contains(raw, []byte("sub_agent_start")) {
					return idx.add(raw)
				}
				return nil
			})
		}
	}
	b.remember(path, info, idx, err)
	return idx, err
}

func (src kiroV3Source) dispatch(ctx context.Context, root string) (Record, string, error) {
	idx, err := kiroBatchFor(ctx, root).lookup(ctx, src, true)
	if err != nil || idx == nil {
		return Record{}, "", err
	}
	task := idx.byID[src.session]
	return task.prompt, task.title, nil
}

func kiroChildStamp(ctx context.Context, root string, src kiroV3Source) string {
	idx, err := kiroBatchFor(ctx, root).lookup(ctx, src, false)
	if err != nil {
		return "|kiro-dispatch:retry"
	}
	if idx == nil {
		return "|kiro-orphan"
	}
	return "|kiro-dispatch-v2:" + idx.digests["workspace"] + ":" + idx.digests[key(src.session)]
}
