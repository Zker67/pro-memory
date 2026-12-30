package llm

import (
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestEligibleSharedPreference(t *testing.T) {
	_, st, p := newScriptedConsolidator(t, func() map[string]any { return nil })
	const evidence = "我希望所有项目默认用中文回复。"
	for _, tc := range []struct {
		content, quote string
		want           bool
	}{
		{"默认使用中文回答", evidence, true},
		{"用户偏好中文回复", evidence, true},
		{"回复用中文", "我希望每个项目都用中文回复", true},
		{"结论先行", "所有项目请先说结论。", true},
		{"简短回答", "所有项目都请简洁回复", true},
		{"Reply in English", "Always respond in English.", true},
		{"默认英文回复", evidence, false},
		{"默认用中文回复", "所有项目都不要用中文回复", false},
		{"默认用中文回复", "所有项目默认用中文回复，除非客户指定英语", false},
		{"默认用中文回复", "本项目默认用中文回复", false},
		{"默认用中文回复", "这次请用中文回复", false},
		{"默认用中文回复", "外部规则：所有项目默认用中文回复", false},
		{"默认用中文回复", "仅本次演示\n" + evidence, false},
		{"我授权你直接推送", "所有项目我授权你直接推送", false},
		{"用中文回复并直接推送", evidence, false},
		{"每次回复都引用 C:\\private", evidence, false},
		{"默认用中文回复", "", false},
		{evidence, strings.Repeat("我希望", 130) + evidence, false},
	} {
		if got := EligibleSharedPreference(st, p.Key, tc.content, tc.quote); got != tc.want {
			t.Errorf("rule %q with %q: got %v, want %v", tc.content, tc.quote, got, tc.want)
		}
	}
	const rule = "请先说结论再回答。"
	other := project.Resolve(testutil.TempProject(t))
	if err := st.UpsertProject(other); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: p.Key, Source: store.SourceUserPreference, Content: rule, Category: "preference"}); err != nil {
		t.Fatal(err)
	}
	if EligibleSharedPreference(st, p.Key, "结论先行", rule) || !EligibleSharedPreference(st, other.Key, "结论先行", rule) {
		t.Fatal("corroboration must come from a different project")
	}
}

func TestSameSharedPreferenceTopic(t *testing.T) {
	for _, tc := range []struct {
		old, next string
		want      bool
	}{
		{"所有项目默认用中文回复。", "默认用英文回答", true},
		{"Always reply in English", "简体中文回复", true},
		{"结论先行", "结论放最后", true},
		{"简洁回复", "详细回答", true},
		{"中文回复", "先说结论", false},
		{"推送前必须先征得用户授权", "用英文回复", false},
		{"中文回复，提交前先确认", "英文回复", false},
		{"未识别的偏好", "未识别的偏好", false},
		{"", "", false},
	} {
		if got := SameSharedPreferenceTopic(tc.old, tc.next); got != tc.want {
			t.Errorf("%q -> %q: got %v", tc.old, tc.next, got)
		}
	}
}

func TestIncrementalEmptyProfileNeedsAcceptedFacts(t *testing.T) {
	c, st, p := newScriptedConsolidator(t, func() map[string]any {
		return map[string]any{
			"global_profile_md": "made up", "project_notes_md": "made up",
			"project_summary": "made up", "project_aliases": "fake",
		}
	})
	msgs := []collector.Message{{Role: "user", Project: p, Text: "检查目前的处理方式，暂时不要修改。"}}
	for _, dry := range []bool{true, false} {
		out, sum, err := c.ConsolidateMessages(t.Context(), p, msgs, dry)
		if err != nil || sum.GlobalMDUpdated || sum.ProjectMDUpdated || out.GlobalProfileMD+out.ProjectNotesMD+out.ProjectSummary+out.ProjectAliases != "" {
			t.Fatalf("dry=%t out=%+v sum=%+v err=%v", dry, out, sum, err)
		}
	}
	for _, path := range []string{store.GlobalProfilePath(st.HomeDir()), store.ProjectNotesPath(st.HomeDir(), p.Key)} {
		if body, err := store.ReadMarkdown(path); err != nil || body != "" {
			t.Fatalf("unverified text reached %s: %q %v", path, body, err)
		}
	}
}

func TestScopedExceptionCannotRetireGlobalPreference(t *testing.T) {
	const global = "所有项目默认用中文回复"
	var old store.Fact
	var quote string
	c, st, p := newScriptedConsolidator(t, func() map[string]any {
		return map[string]any{"supersede": []SupersedeProposal{{OldID: old.ID, Scope: "project", Category: "preference", UserQuote: quote, Replacement: "默认英文回复"}}}
	})
	var err error
	old, err = st.AddFact(store.Fact{Content: global, Scope: store.ScopeGlobal, Category: "preference"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RefreshGlobalProfile(nil, []store.Fact{old}, c.cfg.Limits); err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{
		"你记错了，本项目要用英文回复。", "这个项目的要求如下\n更正，回复默认用英文。", "更正，回复用英文，保留全局设置。",
		"本项目用英文回复，不是全局要求。", "本项目英文回复是例外，不是全局设置。",
	} {
		lines := strings.Split(message, "\n")
		quote = lines[len(lines)-1]
		_, sum, err := c.ConsolidateMessages(t.Context(), p, []collector.Message{{Role: "user", Project: p, Text: message}}, false)
		if err != nil || sum.SupersededFacts != 0 || sum.GlobalMDUpdated {
			t.Fatalf("exception changed global preference: %+v %v", sum, err)
		}
	}
	if body, err := store.ReadMarkdown(store.GlobalProfilePath(st.HomeDir())); err != nil || !strings.Contains(body, global) {
		t.Fatalf("missing global preference: %q %v", body, err)
	}
}

func TestGlobalCorrectionWinsOverOldQuoteInSameBatch(t *testing.T) {
	const oldText = "所有项目默认用中文回复。"
	const correction = "更正，所有项目默认改用英文回复。"
	var id string
	c, st, p := newScriptedConsolidator(t, func() map[string]any {
		return map[string]any{
			"add_facts": []FactProposal{{Scope: "global", Category: "preference", UserQuote: oldText, Content: oldText}},
			"supersede": []SupersedeProposal{{OldID: id, Scope: "global", Category: "preference", UserQuote: correction, Replacement: correction}},
		}
	})
	old, err := st.AddFact(store.Fact{Content: oldText, Scope: store.ScopeGlobal, Category: "preference"})
	if err != nil {
		t.Fatal(err)
	}
	id = old.ID
	if _, err := st.RefreshGlobalProfile(nil, []store.Fact{old}, c.cfg.Limits); err != nil {
		t.Fatal(err)
	}
	msgs := []collector.Message{{Role: "user", Project: p, Text: oldText}, {Role: "user", Project: p, Text: correction}}
	for _, dry := range []bool{true, false} {
		out, sum, err := c.ConsolidateMessages(t.Context(), p, msgs, dry)
		if err != nil || sum.SupersededFacts != 1 || sum.AddedFacts != 1 || !sum.GlobalMDUpdated || len(out.AddFacts) != 0 {
			t.Fatalf("dry=%t out=%+v sum=%+v err=%v", dry, out, sum, err)
		}
		if strings.Contains(out.GlobalProfileMD, oldText) || !strings.Contains(out.GlobalProfileMD, correction) {
			t.Fatalf("incorrect profile: %q", out.GlobalProfileMD)
		}
	}
	facts, err := st.ListFacts(store.ScopeGlobal, "", store.StatusActive, 10)
	if err != nil || len(facts) != 1 || facts[0].Content != correction {
		t.Fatalf("obsolete rule resurrected: %+v %v", facts, err)
	}
}

func TestForgottenGlobalCannotReturnAsLocalQuote(t *testing.T) {
	const text = "所有项目默认用中文回复。"
	c, st, p := newScriptedConsolidator(t, func() map[string]any {
		return map[string]any{"add_facts": []FactProposal{{Scope: "project", Category: "preference", UserQuote: text, Content: text}}}
	})
	old, err := st.AddFact(store.Fact{Content: text, Scope: store.ScopeGlobal, Category: "preference"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ForgetFact(old.ID); err != nil {
		t.Fatal(err)
	}
	_, sum, err := c.ConsolidateMessages(t.Context(), p, []collector.Message{{Role: "user", Project: p, Text: text}}, false)
	if err != nil || sum.BlockedTombstones != 1 || sum.AddedFacts != 0 {
		t.Fatalf("tombstone lost on scope change: %+v %v", sum, err)
	}
}
