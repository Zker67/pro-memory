package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Only an explicit home grant covers the desktop task index. A CLI-only
// grant must not probe siblings or any parent of the granted directory.
func zcodeTaskIndex(root, path string) string {
	if !strings.EqualFold(filepath.Base(root), ".zcode") || canonical(path) != canonical(filepath.Join(root, "cli", "db", "db.sqlite")) {
		return ""
	}
	return filepath.Join(root, "v2", "tasks-index.sqlite")
}

func zcodeTaskEvent(root, path string) bool {
	index := zcodeTaskIndex(root, filepath.Join(root, "cli", "db", "db.sqlite"))
	if index == "" {
		return false
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if canonical(path) == canonical(index+suffix) {
			return true
		}
	}
	return false
}

// Include WAL metadata but never use the shared memory's mtime. Readers
// themselves can update it, creating a loop of redundant notifications.
func zcodeTaskStamp(root, path string) string {
	index := zcodeTaskIndex(root, path)
	if index == "" {
		return "standalone"
	}
	if !realPath(root) {
		return "unsafe"
	}
	dir := filepath.Dir(index)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "missing"
	}
	if err != nil || !info.IsDir() || !realPath(dir) {
		return "unsafe"
	}
	var stamp strings.Builder
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		info, err := os.Lstat(index + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return "unsafe"
		}
		if suffix == "-shm" {
			stamp.WriteString("shm")
			continue
		}
		fmt.Fprintf(&stamp, "%s:%d:%d;", suffix, info.Size(), info.ModTime().UnixNano())
	}
	if stamp.Len() == 0 {
		return "missing"
	}
	return stamp.String()
}

const indexedZCode = "zcode:tasks:v1"

// A disappearing or unreadable index after a successful read must not put
// previously deleted or imported turns back in the extraction queue.
func zcodeTaskFilter(ctx context.Context, root, path string, start Cursor) (string, bool, error) {
	switch zcodeTaskStamp(root, path) {
	case "standalone":
		return "", false, nil
	case "missing":
		if start.State == indexedZCode {
			return "", false, errExtraFormat
		}
		return "", false, nil
	case "unsafe":
		return "", false, errExtraFormat
	}
	var ids []string
	err := withNativeDB(ctx, zcodeTaskIndex(root, path), func(tx *sql.Tx) error {
		fields, err := dbColumns(ctx, tx, "tasks")
		if err != nil {
			return err
		}
		if !fields["task_id"] || !fields["deleted"] && !fields["migration_source"] {
			return errExtraFormat
		}
		where := []string{}
		if fields["deleted"] {
			where = append(where, "deleted=1")
		}
		if fields["migration_source"] {
			where = append(where, "migration_source IS NOT NULL AND migration_source<>''")
		}
		rows, err := tx.QueryContext(ctx, "SELECT task_id FROM tasks WHERE "+strings.Join(where, " OR "))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil || id == "" {
				return errExtraFormat
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	if err != nil {
		return "", false, err
	}
	if len(ids) == 0 {
		return "", true, nil
	}
	data, err := json.Marshal(ids)
	return string(data), true, err
}

// Only tasks shown below their parent inherit its visibility. An independent
// fork survives deletion of its source. UNION also terminates on bad cycles.
func zcodeHiddenCTE(fields dbFields) string {
	const seed = "SELECT value FROM json_each(?)"
	if !fields.has("id parent_id") {
		return seed
	}
	children := "SELECT c.id FROM session c JOIN hidden h ON c.parent_id=h.id WHERE c.id IS NOT NULL"
	if fields["task_type"] {
		children += " AND c.task_type IN ('selection_side_chat','subagent_child','workflow_child','nested_workflow_child')"
	}
	return seed + " UNION " + children
}
