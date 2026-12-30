package store

import (
	"errors"
	"slices"
	"testing"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/config"
)

func TestAccountSlotUsesNativeMessageIdentity(t *testing.T) {
	for _, host := range []string{"claude", "antigravity"} {
		for _, status := range []string{"history", "queued", "filtered"} {
			for _, reverse := range []bool{false, true} {
				label := "primary-to-extra"
				if reverse {
					label = "extra-to-primary"
				}
				t.Run(host+"/"+status+"/"+label, func(t *testing.T) {
					st := historyFixture(t)
					const root = "same-directory"
					first, second := host, config.SourceGrantID(host, root)
					if reverse {
						first, second = second, first
					}
					old := NativeMessage{Session: "session", MessageID: "u", TS: 100, Role: "user", Body: "Original message from workspace A."}
					mirrorWrite(t, st, first, root, "before", old)
					if _, err := st.db.Exec("UPDATE native_messages SET status=?,cwd='/workspace/A' WHERE uid='before-u'", status); err != nil {
						t.Fatal(err)
					}
					replayed := old
					replayed.TS = 200
					replayed.Body = "Corrected message from workspace B."
					newTurn := replayed
					newTurn.MessageID = "later"
					newTurn.Body = "Fresh message after the workspace correction."
					mirrorWrite(t, st, second, root, "after", replayed, newTurn)
					grants := map[string]string{second: root}
					eligible := mirrorPending(t, st, grants, 1)
					if eligible[0].TS != 200 || eligible[0].Body != newTurn.Body {
						t.Fatalf("wrong turn %+v", eligible)
					}
					if err := st.StageNativeJobs(nil, eligible); err != nil {
						t.Fatal(err)
					}
					mirrorPending(t, st, grants, 0)
					// A separate directory must keep its own project and timestamps.
					independent := config.SourceGrantID(host, "independent")
					mirrorWrite(t, st, independent, "independent", "independent", replayed)
					mirrorPending(t, st, map[string]string{independent: "independent"}, 1)
				})
			}
		}
	}
}

func accountConversation(full bool) []NativeMessage {
	rows := []NativeMessage{
		{Session: "thread", MessageID: "u1", Role: "user", TS: 100, Body: "Please describe the release process for this project."},
		{Session: "thread", MessageID: "a1", Role: "assistant", Parent: "u1", TS: 101, Body: "First create a signed build artifact for the deployment."},
		{Session: "thread", MessageID: "u2", Role: "user", Parent: "a1", TS: 102, Body: "Please describe the release process for this project."},
		{Session: "thread", MessageID: "a2", Role: "assistant", Parent: "u2", TS: 103, Body: "Then verify the build against our staging configuration."},
	}
	if full {
		rows[1].Body += " Preserve the diagnostics before publishing."
		rows[3].Body += " Obtain approval before promoting to production."
	}
	return rows
}

// Preserve actual source identity as the native sync entry does. Normalizing
// only the text hides accidental cross-grant splits of user/assistant pairs.
func checkAccountConversation(t *testing.T, batch []NativeMessage, grant, root string, full bool) {
	t.Helper()
	var messages []collector.Message
	for _, r := range batch {
		clean, ok := collector.PrepareForConsolidation(r.Role, r.Body)
		if !ok {
			t.Fatalf("unexpected signal filter: %q", r.Body)
		}
		messages = append(messages, collector.Message{Source: "native", OriginRoot: r.Root, AgentID: r.Host, SessionKey: r.Session, Role: r.Role, Text: clean, Timestamp: r.TS, CursorID: r.ID})
	}
	for _, finalOnly := range []bool{false, true} {
		got := collector.NormalizeMessages(slices.Clone(messages), finalOnly)
		want := accountConversation(full)
		if len(got) != len(want) {
			t.Fatalf("finalOnly=%v got %d normalized turns, want %d: %+v", finalOnly, len(got), len(want), got)
		}
		for i, row := range got {
			if row.AgentID != grant || row.OriginRoot != root || row.Role != want[i].Role || row.Text != want[i].Body {
				t.Fatalf("normalized turn %d: %+v", i, row)
			}
		}
	}
}

func TestAccountMirrorsKeepCompleteConversation(t *testing.T) {
	for _, base := range []string{"claude", "antigravity"} {
		for _, fullExtra := range []bool{false, true} {
			shortGrant, fullGrant := config.SourceGrantID(base, "short"), base
			if fullExtra {
				shortGrant, fullGrant = base, config.SourceGrantID(base, "full")
			}
			t.Run(base+"/"+fullGrant, func(t *testing.T) {
				st := historyFixture(t)
				all := map[string]string{shortGrant: "short", fullGrant: "full"}
				onlyShort := map[string]string{shortGrant: "short"}
				onlyFull := map[string]string{fullGrant: "full"}
				mirrorWrite(t, st, shortGrant, "short", "short", accountConversation(false)...)
				stale := mirrorPending(t, st, all, 4)
				mirrorWrite(t, st, fullGrant, "full", "full", accountConversation(true)...)
				if err := st.StageNativeJobs(nil, stale[:1]); !errors.Is(err, ErrNativeConflict) {
					t.Fatalf("stale first question accepted: %v", err)
				}
				checkAccountConversation(t, mirrorPending(t, st, onlyShort, 4), shortGrant, "short", false)
				checkAccountConversation(t, mirrorPending(t, st, onlyFull, 4), fullGrant, "full", true)
				batch := mirrorPending(t, st, all, 4)
				checkAccountConversation(t, batch, fullGrant, "full", true)
				if err := st.StageNativeJobs(nil, batch[:2]); err != nil {
					t.Fatal(err)
				}
				remaining := mirrorPending(t, st, all, 2)
				if remaining[0].Host != fullGrant || remaining[1].Host != fullGrant {
					t.Fatal("ranking changed after a partial claim")
				}
				if err := st.StageNativeJobs(nil, remaining); err != nil {
					t.Fatal(err)
				}
				for _, grants := range []map[string]string{all, onlyFull, onlyShort} {
					mirrorPending(t, st, grants, 0)
				}
			})
		}
	}
}

func TestAccountMirrorsLatestTailDoesNotSplitEarlierTurns(t *testing.T) {
	for _, host := range []string{"claude", "antigravity"} {
		t.Run(host, func(t *testing.T) {
			st := historyFixture(t)
			extra := config.SourceGrantID(host, "other")
			roots := map[string]string{host: "short", extra: "other"}
			short := append(accountConversation(false), NativeMessage{Session: "thread", MessageID: "u3", Role: "user", Parent: "a2", TS: 104, Body: "Please write a third release note with a separate changelog."})
			mirrorWrite(t, st, host, "short", "short", short...)
			mirrorWrite(t, st, extra, "other", "full", accountConversation(true)...)
			batch := mirrorPending(t, st, roots, 5)
			checkAccountConversation(t, batch[:4], extra, "other", true)
			if batch[4].Host != host || batch[4].Body != short[4].Body {
				t.Fatalf("missing independent tail %+v", batch[4])
			}
			if err := st.StageNativeJobs(nil, batch); err != nil {
				t.Fatal(err)
			}
			mirrorPending(t, st, roots, 0)
		})
	}
}

func TestAccountMirrorsHiddenAndPartialConversation(t *testing.T) {
	for _, state := range []string{"hidden", "partial"} {
		t.Run(state, func(t *testing.T) {
			st := historyFixture(t)
			const host = "antigravity"
			extra := config.SourceGrantID(host, "other")
			roots := map[string]string{host: "full", extra: "other"}
			mirrorWrite(t, st, extra, "other", "short", accountConversation(false)...)
			mirrorWrite(t, st, host, "full", "full", accountConversation(true)...)
			setAvailable := func(available bool) {
				t.Helper()
				var err error
				if state == "partial" {
					stamp := "partial"
					if available {
						stamp = "complete"
					}
					_, err = st.db.Exec("UPDATE native_files SET stamp=? WHERE file_key='full'", stamp)
				} else {
					_, err = st.db.Exec("UPDATE native_origins SET hidden=? WHERE file_key='full'", !available)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			setAvailable(false)
			stale := mirrorPending(t, st, roots, 4)
			checkAccountConversation(t, stale, extra, "other", false)
			setAvailable(true)
			if err := st.StageNativeJobs(nil, stale[:1]); !errors.Is(err, ErrNativeConflict) {
				t.Fatalf("obsolete claim: %v", err)
			}
			checkAccountConversation(t, mirrorPending(t, st, roots, 4), host, "full", true)
			setAvailable(false)
			if err := st.StageNativeJobs(nil, mirrorPending(t, st, roots, 4)); err != nil {
				t.Fatal(err)
			}
			setAvailable(true)
			mirrorPending(t, st, roots, 0)
		})
	}
}

func TestAccountMirrorsThreeDivergingCopiesKeepSharedQuestion(t *testing.T) {
	st := historyFixture(t)
	roots := map[string]string{}
	for i, root := range []string{"one", "two", "three"} {
		host := config.SourceGrantID("claude", root)
		if i == 0 {
			host = "claude"
		}
		roots[host] = root
		rows := []NativeMessage{{Session: "thread", MessageID: "q", Role: "user", TS: 100, Body: "shared question"}}
		// Each root has a longer copy of one answer and a shorter copy
		// of a different one. Pairwise eliminations would drop all questions.
		for j, id := range []string{"a", "b", "c"} {
			if j == (i+1)%3 {
				continue
			}
			answer := "reply"
			if j == i {
				answer += " more"
			}
			rows = append(rows, NativeMessage{Session: "thread", MessageID: id, Role: "assistant", TS: 101 + int64(j), Body: answer})
		}
		mirrorWrite(t, st, host, root, root, rows...)
	}
	batch, err := st.NativeBatch(roots, 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	var questions int
	for _, row := range batch {
		if row.Role == "user" {
			questions++
		}
	}
	if questions != 1 {
		t.Fatalf("selected %d copies of the shared question: %+v", questions, batch)
	}
}

func TestAccountHistoryOnlyRegrantDoesNotHideIndependentPending(t *testing.T) {
	st := historyFixture(t)
	host := "antigravity"
	other := config.SourceGrantID(host, "original")
	message := NativeMessage{Session: "thread", MessageID: "u", Role: "user", TS: 100, Body: "A request in an independent grant."}
	mirrorWrite(t, st, host, "original", "old", message)
	if _, err := st.db.Exec("UPDATE native_messages SET status='history'"); err != nil {
		t.Fatal(err)
	}
	mirrorWrite(t, st, other, "original", "same", message)
	mirrorWrite(t, st, host, "new", "new", message)
	batch := mirrorPending(t, st, map[string]string{host: "new", other: "original"}, 1)
	if batch[0].Root != "new" {
		t.Fatal("historical copy displaced an independently granted message")
	}
}
