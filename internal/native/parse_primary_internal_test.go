package native

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

const codexReviewPrompt = `{"type":"event_msg","payload":{"type":"user_message","message":"/review 看一下分支"}}` + "\n"
const codexReviewAnswer = `{"type":"response_item","payload":{"type":"message","role":"assistant","content":"审查结论"}}` + "\n"

func TestCodexInternalThreadHeaders(t *testing.T) {
	dir := t.TempDir()
	for i, meta := range []string{
		`"source":{"internal":"guardian"}`,
		`"source":{"internal":{"memory_consolidation":{}}}`,
		`"source":{"subagent":"review"}`,
		`"source":{"subagent":"compact"}`,
		`"source":{"subagent":{"other":"guardian"}}`,
		`"source":{"subagent":{"memory_consolidation":{}}}`,
		`"thread_source":"guardian_review"`,
		`"thread_source":"memory_consolidation"`,
		`"thread_source":"subagent"`,
	} {
		head := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"hidden",%s}}`+"\n", meta)
		body := head + codexReviewPrompt
		p := filepath.Join(dir, fmt.Sprintf("rollout-%d.jsonl", i))
		cur, msg := primaryFixture(t, p, "codex", body, Cursor{})
		if len(msg) > 0 || cur.Offset != int64(len(body)) || strings.Contains(cur.State, "看一下分支") {
			t.Fatalf("unexpected output for %s", meta)
		}
		_, msg = primaryFixture(t, p, "codex", body+codexReviewAnswer, cur)
		if len(msg) > 0 {
			t.Fatalf("appended internal reply leaked for %s", meta)
		}
		_, msg = primaryFixture(t, p+".zst", "codex", body+codexReviewAnswer, Cursor{})
		if len(msg) > 0 {
			t.Fatalf("compressed internal thread leaked for %s", meta)
		}
	}
}

func TestCodexVisibleReviewAndSpawn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout-child.jsonl")
	for _, tt := range []struct {
		meta  string
		child bool
	}{
		{`"source":"cli"`, false},
		{`"source":"exec","thread_source":"custom-review"`, false},
		{`"source":{"future_category":"custom"}`, false},
		{`"source":{"subagent":{"thread_spawn":{"parent_thread_id":"main"}}},"thread_source":"subagent"`, true},
		{`"source":{"subagent":{"parent_thread_id":"main"}}`, true},
	} {
		head := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"child","session_id":"main",%s}}`+"\n", tt.meta)
		// A copied header in a replay must never change the source of its host.
		inherited := `{"type":"session_meta","payload":{"id":"old","source":{"subagent":"review"}}}` + "\n"
		_, rs := primaryFixture(t, path, "codex", head+codexReviewPrompt+inherited+codexReviewAnswer, Cursor{})
		if len(rs) != 2 || rs[0].Text != "/review 看一下分支" || rs[1].Text != "审查结论" || rs[0].Subagent != tt.child || rs[1].Subagent != tt.child || tt.child && rs[0].Session != "child" {
			t.Fatalf("wrong review record: %+v", rs)
		}
	}
}

func TestCodexLegacyCursorReclassifiesOnlyHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.jsonl")
	for _, tc := range []struct {
		source string
		hidden bool
	}{
		{`"cli"`, false},
		{`{"subagent":{"thread_spawn":{"parent_thread_id":"main"}}}`, false},
		{`{"subagent":{"other":"guardian"}}`, true},
	} {
		original := fmt.Sprintf("\n"+`{"type":"session_meta","payload":{"id":"session","source":%s}}`+"\n", tc.source) + codexReviewPrompt
		old := Cursor{Offset: int64(len(original)), State: `{"Session":"session","Sequence":13,"Last":"already-read"}`}
		body := original + codexReviewAnswer
		cur, rs := primaryFixture(t, path, "codex", body, old)
		if cur.Offset != int64(len(body)) {
			t.Fatal("legacy offset lost")
		}
		if tc.hidden {
			if len(rs) != 0 {
				t.Fatal("legacy internal continuation leaked")
			}
		} else if len(rs) != 1 || rs[0].Text != "审查结论" || rs[0].Parent != "already-read" {
			t.Fatalf("legacy cursor skipped or replayed turns: %+v", rs)
		}
	}
}
