package native

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zker67/pro-memory/internal/redact"
)

// Legacy OpenCode puts one session in storage/session[/<project>]/<id>.json
// and the text in storage/{message,part}. A grant on just session/ never
// implies access to either sibling directory.
func openCodeStorage(root, path string) string {
	dir := filepath.Dir(path)
	if filepath.Base(dir) != "session" {
		dir = filepath.Dir(dir)
	}
	base := filepath.Dir(dir)
	if filepath.Base(dir) != "session" || !within(root, base) {
		return ""
	}
	return base
}

func openCodeFileID(path string) string {
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}

func openCodeFiles(base, kind, id string) ([]string, error) {
	if !filepath.IsLocal(id) || filepath.Base(id) != id || id == "." || strings.ContainsAny(id, ":\\/") {
		return nil, errExportFormat
	}
	folder := filepath.Join(base, kind, id)
	if _, err := os.Lstat(folder); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if !realPath(folder) {
		return nil, errExportFormat
	}
	tree, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	entries, err := fs.ReadDir(tree.FS(), filepath.ToSlash(filepath.Join(kind, id)))
	if err != nil {
		return nil, err
	}
	var files []string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if !entry.Type().IsRegular() {
			return nil, errExportFormat
		}
		files = append(files, filepath.Join(folder, entry.Name()))
	}
	return files, nil
}

// Include child names, sizes, and mtimes in the scanner's normal stamp.
// Unchanged headers must not hide appended or edited parts. Directory and file
// IDs come from physical names, never from untrusted data in the document.
func openCodeMetadataPaths(root, path string) []string {
	base := openCodeStorage(root, path)
	if base == "" {
		return nil
	}
	messages, _ := openCodeFiles(base, "message", openCodeFileID(path))
	paths := slices.Clone(messages)
	for _, message := range messages {
		parts, _ := openCodeFiles(base, "part", openCodeFileID(message))
		paths = append(paths, parts...)
	}
	return paths
}

func readOpenCodeJSON(root, path string, budget *int64) (map[string]any, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, errExportFormat
	}
	f, err := os.OpenInRoot(root, rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > *budget {
		return nil, errExportFormat
	}
	b, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != info.Size() {
		return nil, errChanged
	}
	*budget -= int64(len(b))
	var doc map[string]any
	if json.Unmarshal(b, &doc) != nil || doc == nil {
		return nil, errExportFormat
	}
	return doc, nil
}

func parseOpenCodeFiles(ctx context.Context, root, path string, state exportState, emit func(Record) error) error {
	base := openCodeStorage(root, path)
	if base == "" {
		return errors.New("OpenCode linked messages require the storage directory")
	}
	session := openCodeFileID(path)
	if state.Session != "" && state.Session != session {
		return errExportFormat
	}
	state.Session = redact.Sanitize(session)
	messages, err := openCodeFiles(base, "message", session)
	if err != nil {
		return err
	}
	var records []Record
	budget := int64(maxExportSize)
	for _, message := range messages {
		if err := ctx.Err(); err != nil {
			return err
		}
		row, err := readOpenCodeJSON(root, message, &budget)
		if err != nil {
			return err
		}
		if exportHidden(row) || row["role"] != "user" && row["role"] != "assistant" {
			continue
		}
		if s := extraFirst(row, "sessionID", "sessionId"); s != "" && s != session {
			return errExportFormat
		}
		id := openCodeFileID(message)
		if m := transcriptMeta(row, "id"); m != "" && m != id {
			return errExportFormat
		}
		row["id"] = id
		if exportText(row["content"]) == "" {
			parts, err := openCodeFiles(base, "part", id)
			if err != nil {
				return err
			}
			var body []string
			for _, part := range parts {
				if err := ctx.Err(); err != nil {
					return err
				}
				block, err := readOpenCodeJSON(root, part, &budget)
				if err != nil {
					return err
				}
				if m := extraFirst(block, "messageID", "messageId"); m != "" && m != id {
					return errExportFormat
				}
				if s := extraFirst(block, "sessionID", "sessionId"); s != "" && s != session {
					return errExportFormat
				}
				if block["type"] == "text" {
					if text := exportText(block); text != "" {
						body = append(body, text)
					}
				}
			}
			row["content"] = strings.Join(body, "\n")
		}
		rec := state.message(row)
		if rec.Text != "" {
			rec.Session, rec.ID, rec.Branch = redact.Sanitize(session), redact.Sanitize(id), ""
			if rec.Role == "assistant" {
				recordMetadata(ctx, SessionMetadata{Session: rec.Session, Model: extraFirst(row, "modelID", "modelId")})
			}
			records = append(records, rec)
		}
	}
	slices.SortStableFunc(records, func(a, b Record) int {
		return cmp.Compare(a.Timestamp, b.Timestamp)
	})
	for _, rec := range records {
		if err := emit(rec); err != nil {
			return err
		}
	}
	return nil
}
