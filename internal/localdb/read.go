// Package localdb provides read-only SQLite snapshots of authorized client files.
package localdb

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

var ErrChanged = errors.New("SQLite snapshot changed while reading")

// ReadOnly uses one transaction and does not create missing WAL sidecars.
// The caller must verify the file path against its own authorization first.
func ReadOnly(ctx context.Context, path string, read func(*sql.Tx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var wal, shm, journal bool
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		info, err := os.Lstat(path + suffix)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if info != nil && !info.Mode().IsRegular() {
			return errors.New("invalid SQLite sidecar")
		}
		switch suffix {
		case "-wal":
			wal = info != nil
		case "-shm":
			shm = info != nil
		case "-journal":
			journal = info != nil
		}
	}
	// mode=ro alone can still create WAL sidecars. Never open a partial
	// pair or let immutable mode hide committed frames in an active WAL.
	if wal != shm {
		return errors.New("incomplete SQLite WAL sidecars")
	}
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/"), RawQuery: "mode=ro"}
	if !wal && !journal {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		var header [20]byte
		_, readErr := io.ReadFull(f, header[:])
		before, statErr := f.Stat()
		f.Close()
		if readErr != nil {
			return readErr
		}
		if statErr != nil {
			return statErr
		}
		if header[18] == 2 || header[19] == 2 {
			uri.RawQuery += "&immutable=1"
			if err := cleanSnapshot(path, before); err != nil {
				return err
			}
			if err := readTx(ctx, uri.String(), read); err != nil {
				return err
			}
			return cleanSnapshot(path, before)
		}
	}
	return readTx(ctx, uri.String(), read)
}

func cleanSnapshot(path string, before os.FileInfo) error {
	after, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return ErrChanged
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			return ErrChanged
		}
	}
	return nil
}

func readTx(ctx context.Context, dsn string, read func(*sql.Tx) error) error {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return read(tx)
}
