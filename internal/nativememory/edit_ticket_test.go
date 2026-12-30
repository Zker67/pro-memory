package nativememory

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestTicketRoundedTimestampAndOneTimeUse(t *testing.T) {
	vault, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	var sum [32]byte
	id, err := issueTicket(vault, sum)
	if err != nil || id == "" {
		t.Fatal("failed to issue ticket", err)
	}
	name := id + ".ticket"
	info, err := vault.Lstat(name)
	if err != nil || info.ModTime().After(time.Now()) {
		t.Fatal("new ticket is not immediately usable", err)
	}
	// Reproduce the upward rounding deterministically, even on filesystems
	// that can represent the exact time. No delay or clock mock is needed.
	tick := time.Now().Truncate(2 * time.Second)
	if err := vault.Chtimes(name, tick, tick); err != nil {
		t.Fatal(err)
	}
	if got, err := finalizeTicket(vault, id, tick.Add(-time.Millisecond)); err != nil || got != id {
		t.Fatal("rounded ticket was not issued", err)
	}
	info, err = vault.Lstat(name)
	if err != nil || !info.ModTime().Equal(tick.Add(-2*time.Second)) {
		t.Fatal("ticket was not rounded down", err)
	}
	if !consumeTicket(vault, id, sum) || consumeTicket(vault, id, sum) {
		t.Fatal("expected exactly one successful confirmation")
	}
}

func TestTicketFinalizationDoesNotTouchLinkedSource(t *testing.T) {
	vault, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	const original = "MEMORY.md"
	if err := vault.WriteFile(original, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	id := editID()
	if err := vault.Link(original, id+".ticket"); err != nil {
		t.Skip("hard links unavailable", err)
	}
	tick := time.Now().Truncate(2 * time.Second)
	if err := vault.Chtimes(original, tick, tick); err != nil {
		t.Fatal(err)
	}
	if got, err := finalizeTicket(vault, id, tick.Add(-time.Millisecond)); err == nil || got != "" {
		t.Fatal("issued a linked ticket")
	}
	info, err := vault.Stat(original)
	if err != nil || !info.ModTime().Equal(tick) {
		t.Fatal("changed the original timestamp", err)
	}
	if raw, err := vault.ReadFile(original); err != nil || string(raw) != "original" {
		t.Fatal("changed the original content", err)
	}
}

func TestTicketFutureTimestampRejected(t *testing.T) {
	vault, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	var sum [32]byte
	id, err := issueTicket(vault, sum)
	if err != nil {
		t.Fatal(err)
	}
	name := id + ".ticket"
	now := time.Now()
	future := now.Add(time.Minute)
	if err := vault.Chtimes(name, future, future); err != nil {
		t.Fatal(err)
	}
	if consumeTicket(vault, id, sum) {
		t.Fatal("future ticket accepted")
	}
	if _, err := vault.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid ticket left in the vault", err)
	}
	id, err = issueTicket(vault, sum)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := finalizeTicket(vault, id, now.Add(-time.Minute)); err == nil || got != "" {
		t.Fatal("unexpected clock change accepted as rounding")
	}
	if _, err := vault.Lstat(id + ".ticket"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed issuance left a valid ticket", err)
	}
}
