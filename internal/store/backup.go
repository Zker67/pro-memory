package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"modernc.org/sqlite"

	"github.com/Zker67/pro-memory/internal/config"
)

// Serialize the entire legacy snapshot + schema upgrade across processes.
// Holding a write transaction on the source would block its online backup
// and other writers. A separate empty lock file gives SQLite's process-death
// recovery without leaving a stale owner or touching the old WAL.
func (s *Store) lockNativeUpgrade() (func(), error) {
	db, err := sql.Open("sqlite", filepath.Join(s.homeDir, "native-migration.lock"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout=30000; BEGIN IMMEDIATE"); err != nil {
		db.Close()
		return nil, fmt.Errorf("lock native migration: %w", err)
	}
	return func() {
		_, _ = db.Exec("ROLLBACK")
		_ = db.Close()
	}, nil
}

// An interrupted first install may have tables but no version yet. Only
// databases with pro-memory state need the migration boundary and backup.
func (s *Store) needsNativeUpgrade(version int) (bool, error) {
	if version > 8 {
		return false, nil
	}
	var existing bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table'
		AND name IN ('facts','projects','capture_queue','sync_jobs','watermarks'))`).Scan(&existing)
	return existing, err
}

// BackupBeforeNative runs before any migration DDL. Publish the directory
// only after SQLite and every local profile have been copied successfully.
// No credential files, linked folders or external repositories are traversed.
func (s *Store) BackupBeforeNative() error {
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if needed, err := s.needsNativeUpgrade(version); err != nil || !needed {
		return err
	}
	parent := filepath.Join(s.homeDir, "backups")
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	if info, err := os.Lstat(parent); err != nil || !info.IsDir() {
		return errors.New("invalid migration backup directory")
	}
	temp, err := os.MkdirTemp(parent, ".incomplete-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	if err := s.backupSQLite(config.StateDBPath(temp)); err != nil {
		return err
	}
	if err := s.backupProfiles(temp); err != nil {
		return err
	}
	suffix := strings.TrimPrefix(filepath.Base(temp), ".incomplete-")
	dest := filepath.Join(parent, "before-native-v9-"+suffix)
	// Windows may briefly hold the new SQLite file open after a successful
	// backup. Keep the complete backup private until the rename succeeds.
	for attempt := 0; ; attempt++ {
		err := os.Rename(temp, dest)
		if err == nil || runtime.GOOS != "windows" || attempt >= 5 || !errors.Is(err, os.ErrPermission) {
			return err
		}
		time.Sleep((25 * time.Millisecond) << attempt)
	}
}

// The SQLite online backup API captures committed WAL pages and preserves
// implicit row IDs used by the external-content FTS index.
func (s *Store) backupSQLite(path string) error {
	conn, err := s.db.Conn(context.Background())
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.Raw(func(raw any) error {
		driver, ok := raw.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("SQLite backup unavailable")
		}
		backup, err := driver.NewBackup(path)
		if err != nil {
			return err
		}
		_, err = backup.Step(-1)
		return errors.Join(err, backup.Finish())
	}); err != nil {
		return err
	}
	return os.Chmod(path, 0600)
}

func (s *Store) backupProfiles(dest string) error {
	home, err := os.OpenRoot(s.homeDir)
	if err != nil {
		return err
	}
	defer home.Close()
	root := config.MemoryRoot(".")
	projects := filepath.Join(root, "projects")
	for _, dir := range []string{root, filepath.Dir(GlobalProfilePath(".")), projects} {
		info, err := home.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("invalid local memory directory")
		}
	}
	if err := copyLocalProfile(home, dest, GlobalProfilePath(".")); err != nil {
		return err
	}
	dir, err := home.Open(projects)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			if err := copyLocalProfile(home, dest, ProjectNotesPath(".", entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyLocalProfile(home *os.Root, dest, path string) error {
	info, err := home.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("unsupported profile file type")
	}
	in, err := home.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	target := filepath.Join(dest, path)
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Sync(), out.Close())
}
