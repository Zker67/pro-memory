package native

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var errUnrelatedAlmaThread = errors.New("not an Alma thread")

func almaExport(ctx context.Context, root, filename string, size int64, emit func(Record) error) error {
	f, available, err := openTranscriptSnapshot(root, filename)
	if err != nil {
		return err
	}
	defer f.Close()
	if available != size {
		return errChanged
	}
	snapshot := io.NewSectionReader(f, 0, size)
	var src io.Reader = snapshot
	if strings.EqualFold(filepath.Ext(filename), ".zip") {
		member, err := almaArchive(snapshot, size)
		if err != nil {
			return err
		}
		defer member.Close()
		src = member
	} else if size > maxExportSize {
		return errExportFormat
	}
	limit := &io.LimitedReader{R: src, N: maxExportSize + 1}
	reader := bufio.NewReader(limit)
	if prefix, _ := reader.Peek(3); bytes.Equal(prefix, []byte("\xef\xbb\xbf")) {
		_, _ = reader.Discard(3)
	}
	for {
		b, err := reader.ReadByte()
		if err != nil {
			return errExportFormat
		}
		if b != ' ' && b != '\n' && b != '\r' && b != '\t' {
			if err := reader.UnreadByte(); err != nil {
				return err
			}
			break
		}
	}
	first, _ := reader.Peek(1)
	if len(first) == 0 || first[0] != '[' && first[0] != '{' {
		return errExportFormat
	}
	batch := first[0] == '['
	dec := json.NewDecoder(reader)
	if batch {
		if _, err := dec.Token(); err != nil {
			return errExportFormat
		}
	}
	// Keep only sanitized, selected turns. Validate the entire archive and
	// its checksum before publishing anything to the scanner.
	var threads []*almaThread
	var unrelated, recognized bool
	// A known but private/native thread owns its copied prefix even when
	// this export cannot publish the parent itself.
	visible := make(map[string]bool)
	for !batch || dec.More() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var item map[string]any
		if err := dec.Decode(&item); err != nil {
			return errExportFormat
		}
		t, err := almaExportThread(ctx, item)
		// A mixed backup can contain another client's conversations.
		// Do not interpret those as Alma, even when they share a title.
		if batch && errors.Is(err, errUnrelatedAlmaThread) {
			unrelated = true
			continue
		}
		if err != nil {
			return err
		}
		recognized = true
		id := transcriptString(item, "id")
		if _, exists := visible[id]; exists {
			return errExportFormat
		}
		visible[id] = t != nil
		if t != nil {
			threads = append(threads, t)
		}
		if !batch {
			break
		}
	}
	if batch {
		if end, err := dec.Token(); err != nil || end != json.Delim(']') {
			return errExportFormat
		}
	}
	if unrelated && !recognized {
		return errExportFormat
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); err != io.EOF || limit.N == 0 {
		return errExportFormat
	}
	// A current local thread owns its branch and its title even if it has
	// no public turns. Filter here as well as at commit so stale export
	// metadata never replaces a native rename.
	db := filepath.Join(root, almaDB)
	if _, err := os.Lstat(db); err == nil {
		err = withNativeDB(ctx, db, func(tx *sql.Tx) error {
			ids := make([]string, 0, len(threads))
			for _, thread := range threads {
				ids = append(ids, thread.id)
				if thread.parent != "" {
					ids = append(ids, thread.parent)
				}
			}
			encoded, err := json.Marshal(ids)
			if err != nil {
				return err
			}
			rows, err := tx.QueryContext(ctx, "SELECT id FROM chat_threads WHERE id IN (SELECT value FROM json_each(?))", string(encoded))
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					return err
				}
				visible[id] = false
			}
			return rows.Err()
		})
		if err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, thread := range threads {
		if !visible[thread.id] {
			continue
		}
		canShow, known := visible[thread.parent]
		if err := thread.deliver(ctx, almaParent{present: known, visible: canShow}, emit); err != nil {
			return err
		}
	}
	return nil
}

// Open exactly one local threads.json in memory. Ignore media and other
// backups, including macOS metadata directories. No member is extracted.
func almaArchive(src io.ReaderAt, size int64) (io.ReadCloser, error) {
	if size > 512<<20 {
		return nil, errExportFormat
	}
	z, err := zip.NewReader(src, size)
	if err != nil {
		return nil, errExportFormat
	}
	var member *zip.File
	for _, f := range z.File {
		if !strings.EqualFold(path.Base(f.Name), "threads.json") || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		if member != nil || !f.Mode().IsRegular() || strings.ContainsAny(f.Name, "\\:") ||
			!filepath.IsLocal(filepath.FromSlash(f.Name)) || path.Clean(f.Name) != f.Name || f.UncompressedSize64 > maxExportSize {
			return nil, errExportFormat
		}
		member = f
	}
	if member == nil {
		return nil, errExportFormat
	}
	return member.Open()
}

func almaExportThread(ctx context.Context, item map[string]any) (*almaThread, error) {
	id := transcriptString(item, "id")
	rows, ok := item["messages"].([]any)
	if !ok || !almaID(id) || item["mapping"] != nil || item["chat_messages"] != nil || item["chat_session_id"] != nil {
		return nil, errUnrelatedAlmaThread
	}
	if almaHidden(item) {
		return nil, nil
	}
	meta, err := almaMeta(item["metadata"])
	if err != nil {
		return nil, err
	}
	if almaHidden(meta) {
		return nil, nil
	}
	if meta == nil {
		meta = make(map[string]any)
	}
	for _, name := range []string{"activePath", "personalRun", "branchOf"} {
		if meta[name] == nil && item[name] != nil {
			meta[name] = item[name]
		}
	}
	t, err := newAlmaThread(id, transcriptString(item, "title"), transcriptMeta(item, "model"), extraFirst(item, "parentThreadId", "parent_thread_id"), meta)
	if err != nil {
		return nil, err
	}
	recognized := false
	for i, v := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row, _ := v.(map[string]any)
		msg, _ := row["message"].(map[string]any)
		// A single-thread export wraps UIMessage, a backup flattens it
		// and preserves the database key and creation timestamp.
		if msg != nil && transcriptString(row, "threadId") != "" {
			if _, ok := msg["parts"].([]any); !ok {
				continue
			}
		} else if transcriptString(row, "_dbId") != "" && row["_createdAt"] != nil && (row["parts"] != nil || row["content"] != nil) {
			msg = row
		} else {
			continue
		}
		recognized = true
		if thread, ok := row["threadId"]; ok && thread != id || almaHidden(row) {
			continue
		}
		mid := extraFirst(row, "_dbId", "id")
		if mid == "" {
			mid = transcriptMeta(msg, "id")
		}
		if mid == "" {
			mid = extraSnapshotID(row, i, "")
		}
		var stamp int64
		for _, field := range []string{"timestamp", "_createdAt", "createdAt"} {
			if stamp = almaStamp(row[field]); stamp > 0 {
				break
			}
		}
		info, err := almaMeta(row["metadata"])
		if err != nil {
			return nil, err
		}
		if err := t.add(mid, stamp, 0, msg, info); err != nil {
			return nil, err
		}
	}
	if !recognized && len(rows) > 0 {
		return nil, errUnrelatedAlmaThread
	}
	return t, nil
}
