package nativememory

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Zker67/pro-memory/internal/store"
)

func editSource(root *os.Root, name string) (string, os.FileInfo, error) {
	here, err := localStat(root.Name())
	if err != nil {
		return "", nil, errEdit
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(here, opened) {
		return "", nil, errEdit
	}
	raw, info, err := editRead(root, name, maxDocument)
	if err != nil || info.Mode().Perm()&0222 == 0 || info.Mode()&os.ModeType != 0 {
		return "", nil, errEdit
	}
	return raw, info, nil
}

// The bounded writer normalizes line endings, repeated blank lines and
// trailing whitespace. Verify its complete output in private staging, then
// retain the client’s exact formatting only if no content was truncated.
func checkBounded(vault *os.Root, raw string) error {
	name := "stage-" + editID()
	if vault.Mkdir(name, 0700) != nil {
		return errEdit
	}
	defer vault.Remove(name)
	stage, err := vault.OpenRoot(name)
	if err != nil {
		return errEdit
	}
	defer stage.Close()
	here, err := localStat(stage.Name())
	if err != nil {
		return errEdit
	}
	if opened, e := stage.Stat("."); e != nil || !os.SameFile(opened, here) {
		return errEdit
	}
	defer stage.Remove("memory.md")
	defer stage.Remove("memory.md.tmp")
	count, err := store.WriteBoundedMarkdownWithBytes(filepath.Join(stage.Name(), "memory.md"), raw, maxEditLines, maxDocument)
	if err != nil {
		return errEdit
	}
	lines, size := store.MeasureMarkdown(raw)
	data, _, err := editRead(stage, "memory.md", maxDocument)
	if err != nil || count != lines || len(data) != size {
		return errInput
	}
	return nil
}

func commitEdit(ctx context.Context, root, vault *os.Root, name string, info os.FileInfo, raw, next string, hermes bool, recheck func() error, commitGuard ...func(func() error) error) (string, error) {
	if err := checkBounded(vault, next); err != nil {
		return "", err
	}
	tmp := ".pro-memory-" + editID() + ".tmp"
	if err := writeExclusive(root, tmp, next, info.Mode().Perm(), name); err != nil {
		return "", err
	}
	defer root.Remove(tmp)
	if err := recheck(); err != nil {
		return "", err
	}
	if hermes {
		sidecar, e := lockHermes(root, name)
		if e != nil {
			return "", e
		}
		if sidecar != nil {
			defer sidecar.Close()
		}
	}
	lock, err := lockEdit(root, name)
	if err != nil {
		return "", errEdit
	}
	defer lock.Close()
	locked, err := lock.Stat()
	if err != nil || !os.SameFile(info, locked) || !singleLink(lock) {
		return "", errVersion
	}
	backup := backupID(filepath.Base(vault.Name()), strconv.FormatInt(time.Now().UnixNano(), 10), raw)
	if err := writeExclusive(vault, backup+".bak", raw, 0600, ""); err != nil {
		return "", err
	}
	applied := false
	defer func() {
		if !applied {
			vault.Remove(backup + ".bak")
		}
	}()
	if err := recheck(); err != nil {
		return "", err
	}
	var commitErr error
	commit := func() error {
		if applied || commitErr != nil {
			return errEdit
		}
		commitErr = replaceEdit(ctx, root, name, tmp, info, raw, next)
		applied = commitErr == nil
		return commitErr
	}
	if len(commitGuard) == 0 {
		if err := commit(); err != nil {
			return "", err
		}
	} else {
		// A guard validates the grant generation in a local write transaction.
		// Once renamed, the external file change cannot be rolled back by SQL.
		_ = commitGuard[0](commit)
		if !applied {
			if commitErr != nil {
				return "", commitErr
			}
			return "", errGrant
		}
	}
	return backup, nil
}

func replaceEdit(ctx context.Context, root *os.Root, name, tmp string, info os.FileInfo, raw, next string) error {
	current, final, err := editSource(root, name)
	if err != nil || !os.SameFile(info, final) || current != raw || info.Mode() != final.Mode() {
		return errVersion
	}
	staged, stageInfo, err := editRead(root, tmp, maxDocument)
	if err != nil || staged != next || stageInfo.Mode().Perm() != info.Mode().Perm() {
		return errEdit
	}
	if err := checkEditSecurity(root, name, tmp); err != nil {
		return errEdit
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if root.Rename(tmp, name) != nil {
		return errEdit
	}
	return nil
}
