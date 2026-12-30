package nativememory

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The vault is per grant-bound reference. Never resolve caller-supplied
// names here, and never follow links in the snapshots hierarchy.
func editVault(home, ref string, create bool) (*os.Root, error) {
	if !filepath.IsAbs(home) || strings.HasPrefix(filepath.ToSlash(home), "//") {
		return nil, errEdit
	}
	home = filepath.Clean(home)
	info, err := localStat(home)
	if err != nil || !info.IsDir() {
		return nil, errEdit
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, errEdit
	}
	if opened, e := root.Stat("."); e != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, errEdit
	}
	for _, name := range []string{"snapshots", "native", ref} {
		if create {
			if e := root.Mkdir(name, 0700); e != nil && !errors.Is(e, os.ErrExist) {
				root.Close()
				return nil, errEdit
			}
		}
		child, e := root.Lstat(name)
		if e != nil || !child.IsDir() || linked(child) {
			root.Close()
			if errors.Is(e, os.ErrNotExist) {
				return nil, os.ErrNotExist
			}
			return nil, errEdit
		}
		sub, e := root.OpenRoot(name)
		root.Close()
		if e != nil {
			return nil, errEdit
		}
		root = sub
		if opened, e := root.Stat("."); e != nil || !os.SameFile(child, opened) {
			root.Close()
			return nil, errEdit
		}
	}
	return root, nil
}

func writeExclusive(root *os.Root, name, raw string, mode os.FileMode, matchPermissionsOf string) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errEdit
	}
	if mode != 0600 {
		err = f.Chmod(mode)
	}
	// Do not put even temporary plaintext under a broader inherited ACL.
	if err == nil && matchPermissionsOf != "" {
		err = checkEditSecurity(root, matchPermissionsOf, name)
	}
	if err == nil {
		_, err = f.WriteString(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil {
		root.Remove(name)
		return errEdit
	}
	return nil
}

func editRead(root *os.Root, name string, limit int64) (string, os.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || linked(info) || info.Size() > limit {
		return "", nil, errEdit
	}
	f, err := root.Open(name)
	if err != nil {
		return "", nil, errEdit
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !singleLink(f) {
		return "", nil, errEdit
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != info.Size() {
		return "", nil, errEdit
	}
	final, err := root.Lstat(name)
	if err != nil || linked(final) || !os.SameFile(info, final) || !info.ModTime().Equal(final.ModTime()) || !singleLink(f) {
		return "", nil, errEdit
	}
	return string(data), info, nil
}

func editID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

const ticketTTL = 5 * time.Minute

func pruneTickets(vault *os.Root) {
	dir, err := vault.Open(".")
	if err != nil {
		return
	}
	defer dir.Close()
	names, _ := dir.Readdirnames(-1)
	for _, name := range names {
		id, ok := strings.CutSuffix(name, ".ticket")
		if !ok || len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
			continue
		}
		info, e := vault.Lstat(name)
		if e == nil && info.Mode().IsRegular() && !linked(info) && time.Since(info.ModTime()) >= ticketTTL {
			vault.Remove(name)
		}
	}
}

// Tokens work across CLI processes. The private ticket contains only a
// request fingerprint. Successful removal is required before accepting it.
func issueTicket(vault *os.Root, sum [32]byte) (string, error) {
	pruneTickets(vault)
	id := editID()
	name := id + ".ticket"
	if err := writeExclusive(vault, name, hex.EncodeToString(sum[:]), 0600, ""); err != nil {
		return "", err
	}
	return finalizeTicket(vault, id, time.Now())
}

// FAT-family volumes may round a file's last write up to the next even
// second. Correct only a newly issued ticket within that rounding interval.
// Never grant clock skew tolerance when accepting an existing ticket.
func finalizeTicket(vault *os.Root, id string, now time.Time) (string, error) {
	name := id + ".ticket"
	// Apply the same link and file identity checks as consumption before
	// adjusting metadata. Never leave a failed issuance available for use.
	_, info, err := editRead(vault, name, 64)
	if err == nil && !info.ModTime().After(now) {
		return id, nil
	}
	const resolution = 2 * time.Second
	stamp := now.Truncate(resolution)
	if err == nil && !info.ModTime().After(stamp.Add(resolution)) && vault.Chtimes(name, stamp, stamp) == nil {
		fixed, err := vault.Lstat(name)
		if err == nil && !linked(fixed) && os.SameFile(info, fixed) && fixed.ModTime().Equal(stamp) {
			return id, nil
		}
	}
	vault.Remove(name)
	return "", errEdit
}

func consumeTicket(vault *os.Root, id string, sum [32]byte) bool {
	if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
		return false
	}
	name := id + ".ticket"
	raw, info, err := editRead(vault, name, 64)
	if err != nil || raw != hex.EncodeToString(sum[:]) {
		return false
	}
	age := time.Since(info.ModTime())
	return vault.Remove(name) == nil && age >= 0 && age < ticketTTL
}

func backupID(ref, stamp, raw string) string {
	sum := sha256.Sum256([]byte(ref + "\x00" + stamp + "\x00" + raw))
	return stamp + "-" + hex.EncodeToString(sum[:])
}

func backupTime(id string) (time.Time, bool) {
	if len(id) != 84 || id[19] != '-' || strings.Trim(id[20:], "0123456789abcdef") != "" {
		return time.Time{}, false
	}
	ns, err := strconv.ParseInt(id[:19], 10, 64)
	return time.Unix(0, ns), err == nil && ns > 0
}

func readBackup(vault *os.Root, ref, id string) (string, error) {
	if _, ok := backupTime(id); !ok {
		return "", errBackup
	}
	raw, _, err := editRead(vault, id+".bak", maxDocument)
	if err != nil || backupID(ref, id[:19], raw) != id {
		return "", errBackup
	}
	return raw, nil
}

// EditBackups returns no paths or bodies. Restore separately requires a
// fresh preview and the current document version.
func EditBackups(ctx context.Context, home string, g Grant, ref string) ([]EditBackup, error) {
	if !g.Writable {
		return nil, errGrant
	}
	d, err := Read(ctx, g, ref, 0, 1)
	if err != nil {
		return nil, err
	}
	if !Editable(g, d.Item) {
		return nil, errEdit
	}
	vault, err := editVault(home, ref, false)
	if errors.Is(err, os.ErrNotExist) {
		return []EditBackup{}, nil
	}
	if err != nil {
		return nil, errEdit
	}
	defer vault.Close()
	dir, err := vault.Open(".")
	if err != nil {
		return nil, errEdit
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, errEdit
	}
	slices.Sort(names)
	result := []EditBackup{}
	for i := len(names) - 1; i >= 0 && len(result) < 10; i-- {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		id, ok := strings.CutSuffix(names[i], ".bak")
		if !ok {
			continue
		}
		when, ok := backupTime(id)
		if !ok {
			continue
		}
		if _, e := readBackup(vault, ref, id); e == nil {
			result = append(result, EditBackup{ID: id, CreatedAt: when.Unix()})
		}
	}
	return result, nil
}
