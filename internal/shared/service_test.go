package shared

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (*Service, *Service, *store.Store) {
	t.Helper()
	profile := t.TempDir()
	t.Setenv("USERPROFILE", profile)
	t.Setenv("HOME", profile)
	// Windows discovery also checks roaming and local application data.
	// Never mix the developer's real profiles into an isolated fixture.
	t.Setenv("APPDATA", filepath.Join(profile, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(profile, "AppData", "Local"))
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	cfg := config.Default()
	cfg.LLM.Provider = "none"
	cfg.Sync.AutoTrigger = false
	cfg.Collector.Roots = map[string]string{"codex": t.TempDir(), "claude": t.TempDir()}
	check(t, config.Save(home, cfg))
	s := must(New(home, testutil.TempProject(t)))
	other := must(New(home, testutil.TempProject(t)))
	st := must(store.Open(home, config.StateDBPath(home)))
	t.Cleanup(func() { st.Close() })
	check(t, st.UpsertProject(s.current))
	check(t, st.UpsertProject(other.current))
	return s, other, st
}

func TestOpeningProfileIsTheCuratedHeaderNotAllGlobalFacts(t *testing.T) {
	ctx := t.Context()
	home := filepath.Join(t.TempDir(), "unused")
	global := Global(home)
	if must(global.GlobalProfile(ctx, 0, 0)).Available || must(global.Search(ctx, SearchInput{})).Total != 0 || must(global.Settings(ctx)).Enabled {
		t.Fatal("unexpected defaults")
	}
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read created local state")
	}
	s, other, st := fixture(t)
	must(st.AddFact(store.Fact{Content: "unmounted detail", Scope: "global", Category: "fact", Source: "manual"}))
	must(store.WriteBoundedMarkdown(store.GlobalProfilePath(s.home), "# Global Profile\n- 中文🧭\n- 中文🧭\n- 保留原顺序", 10))
	must(store.WriteBoundedMarkdown(store.ProjectNotesPath(s.home, s.ProjectKey()), "private notes", 10))
	var body string
	for pos := 0; ; {
		p := must(other.GlobalProfile(ctx, pos, 3))
		if !p.Available || !p.InjectionEnabled || len([]rune(p.Body)) > 3 {
			t.Fatalf("profile bounds %+v", p)
		}
		body += p.Body
		if p.NextChar == 0 {
			if p.TotalChars != len([]rune(body)) {
				t.Fatal("wrong size")
			}
			break
		}
		if p.NextChar <= pos {
			t.Fatal("stalled")
		}
		pos = p.NextChar
	}
	if body != "# Global Profile\n- 中文🧭\n- 保留原顺序" || must(s.GlobalProfile(ctx, 0, 0)).Body != body {
		t.Fatalf("wrong opening profile %q", body)
	}
	if must(Global(s.home).Search(ctx, SearchInput{})).Total != 1 {
		t.Fatal("missing unmounted fact")
	}
	if _, err := s.GlobalProfile(ctx, len([]rune(body)), 1); err == nil {
		t.Fatal("invalid offset")
	}
	if _, err := s.GlobalProfile(ctx, 0, 4097); err == nil {
		t.Fatal("unbounded profile")
	}
}

func TestCrossClientCorrectionIsolationAndForget(t *testing.T) {
	ctx := t.Context()
	s, other, st := fixture(t)
	peer := must(New(s.home, s.current.Root))
	in := SuggestInput{Agent: "claude", Content: "交付使用英文", Evidence: "这份项目的文档用英语", Category: "decision"}
	if _, err := peer.Suggest(ctx, in); !errors.Is(err, errPolicy) {
		t.Fatal("intake should default to off")
	}
	check(t, s.Enable(ctx, true))
	p := must(s.Suggest(ctx, in))
	in.Agent = "codex"
	if replay := must(peer.Suggest(ctx, in)); p != replay {
		t.Fatal("different client doubled evidence")
	}
	if must(peer.Search(ctx, SearchInput{})).Total != 0 {
		t.Fatal("pending fact visible")
	}
	if _, err := other.Proposal(ctx, p.ID); err == nil {
		t.Fatal("private proposal visible across projects")
	}
	if _, err := Global(s.home).Proposals(ctx, "all", 10, 0); err == nil {
		t.Fatal("unscoped proposal listing")
	}
	original := must(peer.Decide(ctx, p.ID, true))
	if again := must(s.Decide(ctx, p.ID, true)); again.FactID != original.FactID {
		t.Fatal("replay")
	}
	old := must(s.Search(ctx, SearchInput{ID: original.FactID})).Items[0]
	if old.Origin != "reviewed" || old.Category != "decision" || must(other.Search(ctx, SearchInput{ID: old.ID})).Total != 0 {
		t.Fatal("origin or isolation")
	}
	change := SuggestInput{TargetID: old.ID, TargetVersion: old.Version, Agent: "codex", Content: "交付使用法文", Evidence: "这份项目文档改用法文"}
	if _, err := other.Suggest(ctx, change); err == nil {
		t.Fatal("cross-project correction")
	}
	correction := must(peer.Suggest(ctx, change))
	preview := must(s.Proposal(ctx, correction.ID))
	if preview.OldContent != old.Content || preview.Evidence != change.Evidence {
		t.Fatal("incomplete preview")
	}
	check(t, s.Enable(ctx, false))
	if _, err := peer.Decide(ctx, correction.ID, true); err == nil {
		t.Fatal("approval while disabled")
	}
	check(t, s.Enable(ctx, true))
	updated := must(s.Decide(ctx, correction.ID, true))
	if updated.FactID == old.ID || must(peer.Search(ctx, SearchInput{ID: old.ID})).Total != 0 || must(peer.Search(ctx, SearchInput{})).Items[0].Content != change.Content {
		t.Fatal("old value still effective")
	}
	if n := len(must(st.FactLineage(updated.FactID))); n != 2 {
		t.Fatalf("lineage %d", n)
	}
	must(st.ForgetFactsByID([]string{updated.FactID}))
	again := must(s.Suggest(ctx, SuggestInput{Agent: "codex", Content: change.Content, Evidence: "重复确认同一内容"}))
	if _, err := peer.Decide(ctx, again.ID, true); err == nil {
		t.Fatal("forgotten fact restored without permission")
	}
	must(st.RestoreFact(updated.FactID))
	if must(peer.Search(ctx, SearchInput{})).Total != 1 {
		t.Fatal("restore")
	}
}

func TestNativeSourceRecheckAndReplacement(t *testing.T) {
	ctx := t.Context()
	s, other, _ := fixture(t)
	check(t, s.Enable(ctx, true))
	grantFile := func(agent, name string) (Grant, string, string) {
		file := filepath.Join(t.TempDir(), name)
		check(t, os.WriteFile(file, []byte("原生样本仅供核对"), 0600))
		g := must(s.Grant(ctx, agent, file, "project"))
		ref := must(s.NativeList(ctx, NativeInput{Grant: g.ID})).Items[0].Ref
		return g, file, ref
	}
	a, file, ref := grantFile("claude", "MEMORY.md")
	b, _, bref := grantFile("codex", "MEMORY.md")
	rule, _, rref := grantFile("codex", "AGENTS.md")
	if _, err := s.Suggest(ctx, SuggestInput{Content: "规则冒充偏好", NativeGrant: rule.ID, NativeRef: rref}); err == nil {
		t.Fatal("instruction accepted as user evidence")
	}
	in := SuggestInput{Content: "项目决定", NativeGrant: a.ID, NativeRef: ref}
	p := must(s.Suggest(ctx, in))
	in.NativeGrant, in.NativeRef = b.ID, bref
	if replay := must(s.Suggest(ctx, in)); p.ID != replay.ID {
		t.Fatal("valid sources should deduplicate")
	}
	if must(other.Sources(ctx)).Items == nil || len(must(other.Sources(ctx)).Items) != 0 {
		t.Fatal("foreign source")
	}
	if _, err := other.NativeRead(ctx, ReadInput{Grant: a.ID, Ref: ref}); err == nil {
		t.Fatal("foreign read")
	}
	if err := other.Revoke(ctx, a.ID); err == nil {
		t.Fatal("foreign revoke")
	}
	check(t, os.WriteFile(file, []byte("内容已变更"), 0600))
	if _, err := s.Decide(ctx, p.ID, true); err == nil {
		t.Fatal("approved stale evidence")
	}
	if got := must(s.Proposal(ctx, p.ID)); strings.Contains(got.Evidence, "原生样本") || got.NativeRef != "" {
		t.Fatal("stale source disclosed")
	}
	replacement := must(s.Suggest(ctx, in))
	if replacement.ID == p.ID {
		t.Fatal("stale citation blocked live origin")
	}
	check(t, s.Revoke(ctx, b.ID))
	if _, err := s.Decide(ctx, replacement.ID, true); err == nil {
		t.Fatal("revoked citation")
	}
	if must(s.Decide(ctx, replacement.ID, false)).Status != "rejected" {
		t.Fatal("rejection")
	}
	if must(s.Search(ctx, SearchInput{})).Total != 0 {
		t.Fatal("imported native memory unexpectedly")
	}
}

func TestSharedBoundariesAndExpiry(t *testing.T) {
	s, _, st := fixture(t)
	ctx := t.Context()
	check(t, s.Enable(ctx, true))
	for _, in := range []SuggestInput{
		{Agent: "codex", Evidence: "我希望所有项目默认用中文回复。", Content: "用中文回复", Scope: "global"},
		{Agent: "cli", Evidence: "secret", Content: "password=syntheticCredential"},
		{Agent: "cli", Evidence: "secret", Content: "第一行\n- 额外条目"},
		{Agent: "cli", Evidence: "内容", Content: "有多个来源", MessageID: 2},
		{Agent: "cli", Evidence: "内容", Content: "项目", Scope: "all"},
	} {
		if _, err := s.Suggest(ctx, in); err == nil {
			t.Fatal("unsafe suggestion")
		}
	}
	for _, in := range []SearchInput{{Scope: "all"}, {Offset: -1}, {Limit: 51}, {Query: " "}, {ID: " "}} {
		if _, err := s.Search(ctx, in); err == nil {
			t.Fatal("invalid search")
		}
	}
	must(st.AddFact(store.Fact{Scope: "project", ProjectKey: s.ProjectKey(), Category: "planned", Content: "已过期", ExpiresAt: time.Now().Unix() - 100}))
	if must(s.Search(ctx, SearchInput{})).Total != 0 {
		t.Fatal("expired fact")
	}
	in := SuggestInput{Content: "项目约定", Agent: "codex", Evidence: "约定"}
	p := must(s.Suggest(ctx, in))
	rec := must(st.GetProjectByKey(s.ProjectKey()))
	rec.Role = project.RoleReference
	must(st.UpsertProjectRecord(rec))
	if _, err := s.Decide(ctx, p.ID, true); err == nil {
		t.Fatal("write into reference")
	}
	if _, err := s.Suggest(ctx, in); err == nil {
		t.Fatal("suggest into reference")
	}
}

func TestHistoryEvidenceGlobalAndLocalException(t *testing.T) {
	ctx := t.Context()
	s, other, st := fixture(t)
	cfg := must(config.Load(s.home))
	check(t, s.Enable(ctx, true))
	rows := []store.NativeMessage{
		{UID: "user-1", Role: "user", Body: "我希望所有项目默认用中文回复。"},
		{UID: "user-2", Role: "user", Body: "我希望所有项目默认用英文回复。"},
		{UID: "user-3", Role: "user", Body: "本次用简体中文回答。"},
		{UID: "user-4", Role: "assistant", Body: "我希望所有项目默认用日语回复。"},
		{UID: "user-5", Role: "user", Body: "我希望所有项目默认用繁体中文回复。", Owner: "elsewhere"},
	}
	for i := range rows {
		m := &rows[i]
		m.CWD, m.Host, m.Root, m.Session, m.TS, m.Status = s.current.Root, "claude", cfg.Collector.Roots["claude"], m.UID, int64(i+1), "history"
	}
	_, _, err := st.CommitNative(ctx, store.NativeFile{Key: "fixture", Stamp: "ok"}, rows)
	check(t, err)
	reader := must(history.New(s.home, s.current.Root, "project"))
	citation := func(query, content string) SuggestInput {
		t.Helper()
		hits := must(reader.Search(ctx, history.SearchInput{Query: query, Exact: true}))
		if len(hits.Sessions) != 1 {
			t.Fatalf("history matches for %q: %d", query, hits.Total)
		}
		hit := hits.Sessions[0]
		return SuggestInput{Scope: "global", Category: "preference", Content: content, MessageID: hit.MessageID, Session: hit.Ref}
	}
	for _, bad := range []SuggestInput{citation("本次用", "默认用简体中文回复"), citation("日语", "默认用日语回复"), citation("繁体", "默认用繁体中文回复")} {
		if _, err := s.Suggest(ctx, bad); err == nil {
			t.Fatal("untrusted global source")
		}
	}
	zh := citation("默认用中文回复", "默认使用中文回答")
	if _, err := other.Suggest(ctx, zh); err == nil {
		t.Fatal("foreign history")
	}
	lang := must(s.Suggest(ctx, zh))
	if _, err := other.Proposal(ctx, lang.ID); err == nil {
		t.Fatal("global evidence visible outside submitting project")
	}
	approved := must(s.Decide(ctx, lang.ID, true))
	fact := must(other.Search(ctx, SearchInput{ID: approved.FactID})).Items[0]
	if fact.Scope != "global" || fact.ProjectKey != "" || !strings.Contains(must(other.GlobalProfile(ctx, 0, 0)).Body, fact.Content) {
		t.Fatal("global fact not projected")
	}
	ex := must(s.Suggest(ctx, SuggestInput{Agent: "codex", Content: "本项目交付日文", Evidence: "当前项目文档使用日文"}))
	must(s.Decide(ctx, ex.ID, true))
	en := citation("默认用英文回复", "默认用英文回答")
	for _, category := range []string{"preference", "workflow"} {
		unrelated := must(st.AddFact(store.Fact{Scope: "global", Category: category, Content: "先说结论" + strings.Repeat("。", len(category))}))
		en.TargetID, en.TargetVersion = unrelated.ID, store.SharedVersion(unrelated)
		if _, err := s.Suggest(ctx, en); err == nil {
			t.Fatal("cross-topic global correction")
		}
	}
	en.TargetID, en.TargetVersion = fact.ID, fact.Version
	replace := must(s.Suggest(ctx, en))
	cfg.Collector.Roots["claude"] = t.TempDir()
	check(t, config.Save(s.home, cfg))
	if _, err := s.Decide(ctx, replace.ID, true); err == nil {
		t.Fatal("revoked prompt")
	}
	if strings.Contains(must(s.Proposal(ctx, replace.ID)).Evidence, "英文回复") {
		t.Fatal("revoked evidence visible")
	}
	cfg.Collector.Roots["claude"] = rows[0].Root
	check(t, config.Save(s.home, cfg))
	must(s.Decide(ctx, replace.ID, true))
	profile := must(other.GlobalProfile(ctx, 0, 0))
	if strings.Contains(profile.Body, zh.Content) || !strings.Contains(profile.Body, en.Content) || strings.Contains(profile.Body, "日文") {
		t.Fatalf("bad shared profile: %q", profile.Body)
	}
	if must(other.Search(ctx, SearchInput{Query: "日文"})).Total != 0 || must(s.Search(ctx, SearchInput{Query: "日文"})).Total != 1 {
		t.Fatal("project exception lost or exported")
	}
}
