package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
)

func mirrorWrite(t *testing.T, s *Store, host, root, file string, rows ...NativeMessage) {
	t.Helper()
	for i := range rows {
		m := &rows[i]
		m.Host, m.Root = host, root
		m.UID = file + "-" + m.MessageID
		m.Status = "pending"
		m.CWD = "/sample"
		if m.Role == "" {
			m.Role = "user"
		}
	}
	if _, _, err := s.CommitNative(t.Context(), NativeFile{Key: file, Stamp: "complete"}, rows); err != nil {
		t.Fatal(err)
	}
}

func mirrorPending(t *testing.T, s *Store, grants map[string]string, want int) []NativeMessage {
	t.Helper()
	n, err := s.NativePendingFor(grants)
	if err != nil || n != int64(want) {
		t.Fatalf("count %d expected %d err %v", n, want, err)
	}
	b, err := s.NativeBatch(grants, 20, 0)
	if err != nil || len(b) != want {
		t.Fatalf("got %d expected %d err %v", len(b), want, err)
	}
	return b
}

func TestAlmaACPClaimBothDirections(t *testing.T) {
	for _, first := range []string{"alma", "codex", "both"} {
		t.Run(first, func(t *testing.T) {
			s := historyFixture(t)
			roots := map[string]string{"codex": "c", "alma": "a"}
			a := NativeMessage{Session: "thread", MessageID: "alma1", TS: 500, Body: "only once"}
			c := NativeMessage{Session: "rollout", Owner: "alma:thread", MessageID: "codex1", TS: 502, Body: a.Body}
			mirrorWrite(t, s, "codex", "c", "codex", c)
			stale := mirrorPending(t, s, roots, 1)
			mirrorWrite(t, s, "alma", "a", "alma", a)
			if err := s.StageNativeJobs(nil, stale); !errors.Is(err, ErrNativeConflict) {
				t.Fatal("old read accepted", err)
			}
			grants := roots
			if first != "both" {
				grants = map[string]string{first: roots[first]}
			}
			eligible := mirrorPending(t, s, grants, 1)
			if err := s.StageNativeJobs(nil, eligible); err != nil {
				t.Fatal(err)
			}
			mirrorPending(t, s, roots, 0)
			a.MessageID = "alma2"
			a.TS++
			c.MessageID = "codex2"
			c.TS++
			free := c
			free.Owner = ""
			free.Session = "unrelated"
			free.MessageID = "free"
			mirrorWrite(t, s, "alma", "a", "next", a)
			mirrorWrite(t, s, "codex", "c", "more", c, free)
			mirrorPending(t, s, roots, 2)
		})
	}
}

func TestAccountMirrorContinuityAndRevocation(t *testing.T) {
	for _, host := range []string{"claude", "antigravity"} {
		t.Run(host, func(t *testing.T) {
			s := historyFixture(t)
			extra := config.SourceGrantID(host, "extra")
			roots := map[string]string{host: "primary", extra: "extra"}
			a := NativeMessage{Session: "session", MessageID: "m1", TS: 100, Body: strings.Repeat("长句", 40)}
			b := a
			b.MessageID = "m2"
			b.Role = "assistant"
			b.TS++
			b.Body = "same reply"
			short := a
			short.Body = strings.Repeat("长句", 20)
			mirrorWrite(t, s, host, "primary", "one", short, b)
			stale := mirrorPending(t, s, roots, 2)
			mirrorWrite(t, s, extra, "extra", "two", a, b)
			if err := s.StageNativeJobs(nil, stale); !errors.Is(err, ErrNativeConflict) {
				t.Fatal("stale short copy accepted", err)
			}
			selected := mirrorPending(t, s, roots, 2)
			if selected[0].Body != a.Body {
				t.Fatal("short copy won")
			}
			primary := map[string]string{host: "primary"}
			if m := mirrorPending(t, s, primary, 2); m[0].Body != short.Body {
				t.Fatal("revoked long body visible")
			}
			if err := s.StageNativeJobs(nil, selected); err != nil {
				t.Fatal(err)
			}
			mirrorPending(t, s, primary, 0)
			mirrorPending(t, s, map[string]string{extra: "extra"}, 0)
			mirrorPending(t, s, roots, 0)
		})
	}
}

func TestIncompleteMirrorDoesNotBlockCompleteTurn(t *testing.T) {
	for _, h := range []string{"alma", "claude", "antigravity"} {
		t.Run(h, func(t *testing.T) {
			s := historyFixture(t)
			other := config.SourceGrantID(h, "other")
			a := NativeMessage{Session: "session", MessageID: "m", TS: 101, Body: "same reply"}
			b := a
			if h == "alma" {
				other = "codex"
				b.Owner = "alma:session"
				b.Session = "rollout"
			}
			grants := map[string]string{h: "first", other: "other"}
			mirrorWrite(t, s, h, "first", "a", a)
			mirrorWrite(t, s, other, "other", "b", b)
			if _, err := s.db.Exec("UPDATE native_files SET stamp='partial' WHERE file_key='a'"); err != nil {
				t.Fatal(err)
			}
			batch := mirrorPending(t, s, grants, 1)
			if batch[0].Host != other {
				t.Fatal("incomplete copy preferred")
			}
			if err := s.StageNativeJobs(nil, batch); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE native_files SET stamp='complete' WHERE file_key='a'"); err != nil {
				t.Fatal(err)
			}
			mirrorPending(t, s, grants, 0)
		})
	}
}
