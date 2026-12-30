package native

import (
	"context"
	"database/sql"
	"errors"
	"os"

	"github.com/Zker67/pro-memory/internal/localdb"
)

// All native databases use one read transaction. Neither querying an idle
// WAL database nor a missing file should create anything in a client profile.
func withNativeDB(ctx context.Context, path string, read func(*sql.Tx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err != nil {
		return err
	} else if !info.Mode().IsRegular() || !realPath(path) {
		return errExtraFormat
	}
	err := localdb.ReadOnly(ctx, path, read)
	if errors.Is(err, localdb.ErrChanged) {
		return errChanged
	}
	return err
}

type dbFields map[string]bool

func dbColumns(ctx context.Context, tx *sql.Tx, table string) (dbFields, error) {
	rows, err := tx.QueryContext(ctx, "SELECT lower(name) FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	fields := dbFields{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		fields[name] = true
	}
	return fields, rows.Err()
}
