package store

import (
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
)

func TestAccountMirrorsRequireContinuousHistory(t *testing.T) {
	for _, tc := range []struct {
		name  string
		alter func([]NativeMessage) []NativeMessage
	}{
		{"different earlier ID", func(rows []NativeMessage) []NativeMessage { rows[0].MessageID = "other"; return rows }},
		{"different earlier timestamp", func(rows []NativeMessage) []NativeMessage { rows[0].TS--; return rows }},
		{"missing earlier question", func(rows []NativeMessage) []NativeMessage { return rows[1:] }},
		{"different parent", func(rows []NativeMessage) []NativeMessage { rows[1].Parent = "other"; return rows }},
		{"different previous branch", func(rows []NativeMessage) []NativeMessage { rows[0].Branch = "other"; return rows }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := historyFixture(t)
			host := "claude"
			extra := config.SourceGrantID(host, "extra")
			roots := map[string]string{host: "primary", extra: "extra"}
			original := []NativeMessage{
				{Session: "shared", MessageID: "a", TS: 100, Body: "original question"},
				{Session: "shared", MessageID: "b", Parent: "a", Role: "assistant", TS: 102, Body: "common reply"},
			}
			other := tc.alter(append([]NativeMessage(nil), original...))
			mirrorWrite(t, s, host, "primary", "a", original...)
			mirrorWrite(t, s, extra, "extra", "b", other...)
			batch, err := s.NativeBatch(roots, 20, 0)
			if err != nil {
				t.Fatal(err)
			}
			replies := 0
			for _, row := range batch {
				if row.Role == "assistant" {
					replies++
				}
			}
			if replies != 2 {
				t.Fatalf("independent accounts lost a reply: %d", replies)
			}
			if err := s.StageNativeJobs(nil, batch); err != nil {
				t.Fatal(err)
			}
			mirrorPending(t, s, roots, 0)
		})
	}
}

func TestAccountMirrorsShortPrefixAndRegrant(t *testing.T) {
	for _, h := range []string{"claude", "antigravity"} {
		t.Run(h, func(t *testing.T) {
			s := historyFixture(t)
			other := config.SourceGrantID(h, "extra")
			roots := map[string]string{h: "primary", other: "extra"}
			user := NativeMessage{Session: "s", MessageID: "u", TS: 100, Body: "同一条提问"}
			long := NativeMessage{Session: "s", MessageID: "a", Role: "assistant", Parent: "u", TS: 101, Body: "这里保留完整回答和后续说明"}
			short := long
			short.Body = "这里保留完整回答"
			mirrorWrite(t, s, other, "extra", "short", user, short)
			mirrorWrite(t, s, h, "primary", "full", user, long)
			selected := mirrorPending(t, s, roots, 2)
			if selected[1].Body != long.Body {
				t.Fatal("truncated copy displaced full answer")
			}
			if err := s.StageNativeJobs(nil, selected); err != nil {
				t.Fatal(err)
			}
			mirrorPending(t, s, map[string]string{other: "extra"}, 0)
			mirrorPending(t, s, map[string]string{h: "primary"}, 0)
			mirrorPending(t, s, roots, 0)
		})
	}
}

func TestAccountSwitchDoesNotPromoteRecordedHistory(t *testing.T) {
	for _, host := range []string{"claude", "antigravity"} {
		t.Run(host, func(t *testing.T) {
			s := historyFixture(t)
			root := "same-directory"
			extra := config.SourceGrantID(host, root)
			past := NativeMessage{Session: "s", MessageID: "u", TS: 100, Body: "originally indexed only"}
			mirrorWrite(t, s, host, root, "first", past)
			if _, err := s.db.Exec("UPDATE native_messages SET status='history'"); err != nil {
				t.Fatal(err)
			}
			fresh := NativeMessage{Session: "s", MessageID: "b", TS: 200, Body: "new arrival"}
			mirrorWrite(t, s, extra, root, "after", past, fresh)
			batch := mirrorPending(t, s, map[string]string{extra: root}, 1)
			if batch[0].Body != fresh.Body {
				t.Fatal("the role change submitted a historical message")
			}
			// The same content under an independent, newly authorized path
			// does not inherit the first account's history-only policy.
			mirrorWrite(t, s, host, "unrelated", "other", past)
			mirrorPending(t, s, map[string]string{host: "unrelated"}, 1)
		})
	}
}
