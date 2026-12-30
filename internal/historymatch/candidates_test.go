package historymatch

import (
	"slices"
	"strings"
	"testing"
)

func TestCandidatesCoverEveryMatch(t *testing.T) {
	for _, test := range []struct {
		query string
		texts []string
	}{
		{"如何恢复项目？", []string{"先恢复指定项目", "主项目已经恢复。"}},
		{"帮我找一下之前的数据库迁移记录？", []string{"数据库迁移记录", "数据库完成迁移，见记录"}},
		{"如何读取app.json文件？", []string{"读取 APP.JSON 时查看文件路径", "按文件指定路径读取 App.Json"}},
		{"之前怎么解决召回超时?", []string{"召回偶尔超时", "超时后调整召回设置"}},
		{"UTF-8 SQL 索引", []string{"SQL 索引适配 utf-8", "索引采用 UTF-8，已写入 sql"}},
		{"A%_1 数据", []string{"数据字段为 a%_1"}},
		{"X X", []string{"只有一个 X"}},
		{"为", []string{"为此"}},
	} {
		m := mustMatcher(t, test.query, false)
		for _, text := range append(test.texts, test.query) {
			if score, _ := m.Match(text); score == 0 {
				t.Errorf("missing match %q in %q", test.query, text)
			}
			requireIndexed(t, m, text)
		}
	}
}

func requireIndexed(t *testing.T, m *Matcher, text string) {
	t.Helper()
	have := strings.ToLower(text)
	for _, group := range m.Candidates() {
		if len(group) > 0 && !slices.ContainsFunc(group, func(w string) bool { return w == "" || !strings.Contains(have, w) }) {
			return
		}
	}
	t.Errorf("candidate groups %q exclude matching document %q", m.Candidates(), text)
}

func TestSearchConcepts(t *testing.T) {
	for _, tt := range []struct {
		query string
		exact bool
		want  []string
	}{
		{"SQL 数据库", true, []string{"sql 数据库"}},
		{"SQL 数据库 SQL", false, []string{"sql", "数据库"}},
		{"上次的数据库迁移怎么做的？", false, []string{"数据库", "迁移"}},
		{"上次如何解决召回超时？", false, []string{"召回", "超时"}},
		{"为什么不用 Hook 采集？", false, []string{"不用", "hook", "采集"}},
	} {
		m := mustMatcher(t, tt.query, tt.exact)
		if m.Exact() != tt.exact || !slices.Equal(m.Words(), tt.want) {
			t.Fatalf("got exact=%t, terms=%q for %q", m.Exact(), m.Words(), tt.query)
		}
		m.Words()[0] = "mutated"
		m.Candidates()[0][0] = "mutated"
		if !slices.Equal(m.Words(), tt.want) {
			t.Fatal("matcher changed through a returned slice")
		}
		requireIndexed(t, m, tt.query)
	}
}

func TestExplicitQuestionOnly(t *testing.T) {
	for _, q := range []string{"为什么不用 Hook 采集？", "之前怎么解决召回超时", "帮我找一下发布 版本", "如何读取app.json文件？", "上次处理 迁移?", "备份 恢复？"} {
		m := mustMatcher(t, q, false)
		if !m.Question() || mustMatcher(t, q, true).Question() {
			t.Errorf("incorrect question flag for %q", q)
		}
		if r := m.Relaxed(); r != nil && !r.Question() {
			t.Errorf("relaxation lost question flag for %q", q)
		}
	}
	for _, q := range []string{"数据库 迁移", "上次的数据库迁移", "之前 模板", "P0 和 P1", "P0 P1", "readme.md", "怎么.txt", "问答.json？", "？", "()/+*", "请问 %%"} {
		if mustMatcher(t, q, false).Question() {
			t.Errorf("adjacent matching must be disabled for %q", q)
		}
	}
}

func TestRelaxedQuestionKeepsNegationAndBothConcepts(t *testing.T) {
	q := "为什么不用 Hook 采集？"
	m := mustMatcher(t, q, false)
	r := m.Relaxed()
	if r == nil || r.Relaxed() != nil || !slices.Contains(r.Words(), "不用") {
		t.Fatal("expected one optional pass retaining the negative intent")
	}
	for _, text := range []string{
		"Hook 保留注入和召回功能，不参与会话采集。",
		"建议不使用 Hook 进行历史采集",
		"不再采用 hook 采集日志",
		"最初用 Hook 采集。后来改为不使用 Hook 进行采集。",
	} {
		if score, _ := m.Match(text); score != 0 {
			t.Errorf("unexpected primary hit for %q", text)
		}
		score, at := r.Match(text)
		if score <= 0 || at != strings.LastIndex(strings.ToLower(text), "hook") {
			t.Errorf("missing relaxed evidence in %q at byte %d", text, at)
		}
		requireIndexed(t, r, text)
	}
	for _, text := range []string{
		"使用 Hook 采集历史记录",
		"不使用 Hook 查看说明",
		"采集通过文件监听完成",
		"不使用旧接口。使用 Hook 采集消息。",
		"禁用旧接口，改用 Hook 采集消息。",
		"并非不使用 Hook 采集。",
		"不能不用 Hook 采集。",
	} {
		if score, _ := r.Match(text); score != 0 {
			t.Errorf("false relaxed evidence in %q", text)
		}
	}
}

func TestQuestionRequiresBothTermsAfterRemovingScaffolding(t *testing.T) {
	for _, q := range []string{"为什么把 缓存 和 索引 一起用？", "之前 缓存 和 索引 同时出现 吗？"} {
		alt := mustMatcher(t, q, false).Relaxed()
		if alt == nil {
			t.Fatal(q)
		}
		if n, _ := alt.Match("索引需要缓存"); n == 0 {
			t.Fatal(q)
		}
		if n, _ := alt.Match("只讨论缓存"); n != 0 {
			t.Fatal("dropped a required concept")
		}
	}
}

func TestLimitedQuestionRelaxation(t *testing.T) {
	for _, q := range []string{"如何处理数据库迁移问题？", "你还记得上次提到过的数据库迁移方案吗"} {
		r := mustMatcher(t, q, false).Relaxed()
		if r == nil || !slices.Equal(r.Words(), []string{"数据库", "迁移"}) {
			t.Fatalf("no two-concept retry for %q", q)
		}
		if score, _ := r.Match("先备份数据库，再迁移。"); score == 0 {
			t.Errorf("missed relaxed question %q", q)
		}
		if score, _ := r.Match("数据库连接说明"); score != 0 {
			t.Errorf("single-concept false positive %q", q)
		}
	}
	for _, q := range []string{"之前.txt", "之前 模板", "如何处理 API 问题？", "为什么不用 Hook？", "导出 403", "提交方案", "如何处理器 温度 数据？"} {
		if mustMatcher(t, q, false).Relaxed() != nil {
			t.Errorf("unexpected relaxation for %q", q)
		}
	}
	if mustMatcher(t, "为什么不用 Hook 采集？", true).Relaxed() != nil {
		t.Fatal("exact query may not relax")
	}
}

func TestTechnicalQuestionPreservesLiteralParts(t *testing.T) {
	if s, _ := mustMatcher(t, "之前.txt?", false).Match("另一个.txt"); s != 0 {
		t.Fatal("standalone filename with an ASCII question mark was relaxed")
	}
	m := mustMatcher(t, "如何处理.sql 解析问题？", false).Relaxed()
	if m == nil {
		t.Fatal("expected a fallback retaining the filename")
	}
	if s, _ := m.Match("按列解析 修复.sql"); s != 0 {
		t.Fatal("relaxation dropped the basename")
	}
	if s, _ := m.Match("按列解析 处理.sql"); s == 0 {
		t.Fatal("lost the intended filename")
	}
}

func TestCompactOrderedEvidenceRanksFirst(t *testing.T) {
	m := mustMatcher(t, "导出 时间戳", false)
	target, _ := m.Match("导出时转换时间戳")
	reverse, _ := m.Match("时间戳转换后导出")
	noise, _ := m.Match(strings.Repeat("其他日志内容。", 80) + "导出时转换时间戳")
	if target <= reverse || target <= noise {
		t.Fatalf("target %d, reversed %d, noise %d", target, reverse, noise)
	}
}

func TestLookupConnectorsNeverRewriteLiteralIdentifiers(t *testing.T) {
	for _, q := range []string{"帮我查一下 时间戳 与 导出", "还记得之前提到 时间戳 和 导出 吗？"} {
		m := mustMatcher(t, q, false)
		if score, _ := m.Match("导出时记得保留时间戳"); score == 0 {
			t.Fatal(q)
		}
		if score, _ := m.Match("仅有导出"); score != 0 {
			t.Fatal("lost a concept")
		}
	}
	if v, _ := mustMatcher(t, "时间戳 和 导出", false).Match("导出时保留时间戳"); v != 0 {
		t.Fatal("literal AND lost term")
	}
	if v, _ := mustMatcher(t, "如何读取 关于.go？", false).Match("读取 test.go"); v != 0 {
		t.Fatal("lost filename")
	}
}
