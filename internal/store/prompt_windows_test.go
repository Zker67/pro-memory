package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenSlotRespectsBudget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	done := make(chan struct{})
	defer close(done)
	held := make(chan bool, promptOpenSlots)
	for range promptOpenSlots {
		go func() {
			release, queued, err := promptOpenSlot(context.Background(), path)
			held <- err == nil && release != nil && !queued
			if release != nil {
				<-done
				release()
			}
		}()
	}
	for range promptOpenSlots {
		if !<-held {
			t.Fatal("could not reserve mutex")
		}
	}
	for _, group := range []string{historyStateOpen, historyIndexOpen} {
		release, queued, err := windowsOpenSlot(t.Context(), group, path)
		if release == nil || err != nil || queued {
			t.Fatal("history reader shared prompt admission", err)
		}
		release()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	if release, queued, err := promptOpenSlot(ctx, path); release != nil || !queued || !errors.Is(err, context.DeadlineExceeded) {
		if release != nil {
			release()
		}
		t.Fatal("unexpected admission after budget", err)
	}
}

func TestReceiptWriterIndependentOfPromptOpen(t *testing.T) {
	home := t.TempDir()
	done := make(chan struct{})
	defer close(done)
	held := make(chan bool, 1)
	go func() {
		release, err := receiptWriteSlot(t.Context(), home)
		held <- release != nil && err == nil
		if release != nil {
			<-done
			release()
		}
	}()
	if !<-held {
		t.Fatal("cannot reserve receipt writer")
	}
	release, queued, err := promptOpenSlot(t.Context(), filepath.Join(home, "state.db"))
	if release == nil || err != nil || queued {
		t.Fatal("receipt writer blocked first prompt", err)
	}
	release()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	if release, err := receiptWriteSlot(ctx, home); release != nil || !errors.Is(err, context.DeadlineExceeded) {
		if release != nil {
			release()
		}
		t.Fatal("expected bounded wait for writer", err)
	}
}
