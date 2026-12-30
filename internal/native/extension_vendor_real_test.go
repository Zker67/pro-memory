package native

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Explicit opt-in. Never retain source text, paths or conversation IDs.
func TestRealMiMoReadOnly(t *testing.T) {
	if os.Getenv("PRO_MEMORY_TEST_REAL_MIMO") != "1" {
		t.Skip("local MiMo audit disabled")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal("home directory unavailable")
	}
	root := filepath.Join(home, ".local", "share", "mimocode")
	p := filepath.Join(root, "mimocode.db")
	f, err := os.Stat(p)
	if os.IsNotExist(err) {
		t.Skip("MiMo database not present")
	}
	if err != nil {
		t.Fatal("MiMo database unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	seen := map[[32]byte]bool{}
	sessions := map[[32]byte]bool{}
	var users, answers, unassigned, missingTime int
	stampBefore := stamp("mimo", root, p, f)
	start := time.Now()
	mark, err := parseVendorSource(ctx, "mimo", p, root, Cursor{}, f.Size(), func(r Record) error {
		id := sha256.Sum256([]byte(r.Session + "\x00" + r.ID))
		if seen[id] || r.Text == "" || r.ID == "" || r.Session == "" {
			return errExtraFormat
		}
		seen[id] = true
		sessions[sha256.Sum256([]byte(r.Session))] = true
		if r.CWD == "" {
			unassigned++
		}
		if r.Timestamp <= 0 {
			missingTime++
		}
		switch r.Role {
		case "user":
			users++
		case "assistant":
			answers++
		default:
			return errExtraFormat
		}
		return nil
	})
	if err != nil {
		t.Fatalf("MiMo read failed (%T)", err)
	}
	if len(sessions) == 0 || users == 0 || answers == 0 {
		t.Fatal("expected nonempty local turns")
	}
	t.Logf("sessions=%d users=%d answers=%d duplicate=0 unassigned=%d missingTime=%d elapsed=%s", len(sessions), users, answers, unassigned, missingTime, time.Since(start))
	if after, e := os.Stat(p); e != nil || !os.SameFile(f, after) || stamp("mimo", root, p, after) != stampBefore {
		t.Skip("client updated database while auditing")
	}
	start = time.Now()
	replay := 0
	_, err = parseVendorSource(ctx, "mimo", p, root, mark, f.Size(), func(r Record) error { replay++; return nil })
	if err != nil {
		t.Fatalf("MiMo replay failed (%T)", err)
	}
	t.Logf("replayed=%d elapsed=%s", replay, time.Since(start))
	if after, e := os.Stat(p); e != nil || !os.SameFile(f, after) || stamp("mimo", root, p, after) != stampBefore {
		t.Skip("client updated database during replay")
	}
	if replay != 0 {
		t.Fatal("MiMo snapshot changed during replay")
	}
}

func TestRealDevinReadOnly(t *testing.T) {
	if os.Getenv("PRO_MEMORY_TEST_REAL_DEVIN") != "1" {
		t.Skip("opt in to a read-only check")
	}
	home, _ := os.UserHomeDir()
	for _, base := range []string{os.Getenv("APPDATA"), filepath.Join(home, ".local", "share")} {
		if !filepath.IsAbs(base) {
			continue
		}
		root := filepath.Join(base, "devin", "cli")
		path := filepath.Join(root, "sessions.db")
		info, err := os.Stat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal("cannot inspect local db")
		}
		var users, answers int
		seen := map[[32]byte]bool{}
		threads := map[[32]byte]bool{}
		mark, err := parseVendorSource(t.Context(), "devin", path, root, Cursor{}, info.Size(), func(r Record) error {
			id := sha256.Sum256([]byte(r.Session + "\x00" + r.ID))
			if seen[id] || r.Text == "" || r.ID == "" || r.Session == "" {
				return errExtraFormat
			}
			seen[id] = true
			threads[sha256.Sum256([]byte(r.Session))] = true
			if r.Role == "user" {
				users++
			} else if r.Role == "assistant" {
				answers++
			} else {
				return errExtraFormat
			}
			return nil
		})
		if err != nil {
			t.Fatalf("Devin read failed (%T)", err)
		}
		n := 0
		_, err = parseVendorSource(t.Context(), "devin", path, root, mark, info.Size(), func(Record) error { n++; return nil })
		if err != nil || n != 0 {
			t.Fatalf("Devin replay changed: %d, error %T", n, err)
		}
		t.Logf("sessions=%d users=%d answers=%d duplicate=0 replayed=%d", len(threads), users, answers, n)
		return
	}
	t.Skip("no local Devin db")
}
