package llm

import (
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/nativeclaim"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestConsolidationLinksOnlyCurrentInput(t *testing.T) {
	const quote = "项目导出用 UTF-8 编码。"
	const older = "旧版本使用 GBK 编码。"
	var calls atomic.Int32
	var oldID string
	c, st, project := newScriptedConsolidator(t, func() map[string]any {
		calls.Add(1)
		return map[string]any{
			"add_facts": []FactProposal{{Scope: "project", Category: "fact", Content: "导入端可兼容旧编码。", UserQuote: "虚构的原话"}},
			"supersede": []SupersedeProposal{{OldID: oldID, Scope: "project", Category: "decision", Replacement: "导出格式使用 UTF-8。", UserQuote: quote}},
		}
	})
	old, err := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: project.Key, Content: older, Category: "decision"})
	if err != nil {
		t.Fatal(err)
	}
	oldID = old.ID
	ctx := t.Context()
	input := []store.NativeMessage{
		{UID: "u1", Host: "codex", Root: "one", Session: "demo", Role: "user", CWD: project.Root, Body: quote, TS: 1, Status: "pending"},
		{UID: "u2", Host: "codex", Root: "one", Session: "demo", Role: "user", CWD: project.Root, Body: "旧文件仍需兼容读取。", TS: 2, Status: "pending"},
		{UID: "a", Host: "codex", Root: "one", Session: "demo", Role: "assistant", CWD: project.Root, Body: "我会检查兼容方案。", TS: 3, Status: "pending"},
	}
	if _, _, err := st.CommitNative(ctx, store.NativeFile{Key: "f", Stamp: "ok"}, input); err != nil {
		t.Fatal(err)
	}
	rows, err := st.NativeBatch(map[string]string{"codex": "one"}, 10, 0)
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	var msgs []collector.Message
	for _, m := range rows {
		claim := nativeclaim.Row{ID: m.ID, Revision: m.Revision, Digest: nativeclaim.Material(m.Host, m.Root, m.Session, m.CWD, m.Role, m.Body, m.Subagent, m.Files)}
		msgs = append(msgs, collector.Message{Source: "native", NativeRows: []nativeclaim.Row{claim}, AgentID: m.Host, SessionKey: m.Session, Project: project, Text: m.Body, Role: m.Role})
	}
	msgs = collector.NormalizeMessages(msgs, true)
	if len(msgs) != 2 {
		t.Fatal("test must cover a merged user turn")
	}
	for _, dry := range []bool{true, false} {
		_, summary, err := c.ConsolidateMessages(ctx, project, msgs, dry)
		if err != nil || summary.AddedFacts != 2 {
			t.Fatal(summary, err)
		}
		back, err := st.FactEvidence(ctx, project.Key, "", rows[0].ID, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if dry {
			if len(back) != 0 {
				t.Fatal("preview persisted citations")
			}
			continue
		}
		if len(back) != 2 || back[0].Kind != "history" || back[1].Kind != "batch" {
			t.Fatal(back)
		}
		edited, err := st.GetFact(oldID)
		if err != nil || edited.SupersededBy != back[0].FactID {
			t.Fatal(edited, err)
		}
		for i, link := range back {
			sources, err := st.FactEvidence(ctx, project.Key, link.FactID, 0, 10, 0)
			if err != nil || len(sources) != []int{1, 3}[i] {
				t.Fatal(sources, err)
			}
		}
	}
	if calls.Load() != 2 {
		t.Fatal("extra provider call", calls.Load())
	}
}

func TestEvidenceWindowExcludesOmittedTurnsAndSpans(t *testing.T) {
	var msgs []collector.Message
	for i := 0; i < 200; i++ {
		msgs = append(msgs, collector.Message{Role: "user", AgentID: "codex", Text: strconv.Itoa(i) + "\n" + strings.Repeat("x", 500) + "\nomitted literal\n" + strings.Repeat("x", 500)})
	}
	text, shown := transcriptWindow(strings.Repeat("x", 20000), msgs)
	if len(shown) >= len(msgs) || len(shown) == 0 || !strings.HasPrefix(shown[len(shown)-1].Text, "199\n") || strings.Contains(text, "omitted literal") {
		t.Fatal(len(shown))
	}
	for i, m := range shown {
		if strings.Contains(m.Text, "omitted literal") || !strings.Contains(text, m.Text) {
			t.Fatal(i)
		}
	}
	if !strings.Contains(msgs[199].Text, "omitted literal") {
		t.Fatal("mutated input")
	}
}
