package shell

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui/command"
)

func TestRankPaletteQualityAndStableOrder(t *testing.T) {
	items := []command.Item{
		{ID: "fuzzy", Title: "Pro Workbench"},
		{ID: "middle", Title: "Theprowser"},
		{ID: "keyword", Title: "项目", Keywords: "proj proWorkspace"},
		{ID: "start", Title: "ProWing", Disabled: true},
		{ID: "word", Title: "new-prow"},
		{ID: "camel", Title: "openProwPanel"},
		{ID: "exactAlias", Title: "仓库", Keywords: "PROW"},
		{ID: "exact", Title: "Prow"},
		{ID: "detailOnly", Title: "其他", Detail: "prow"},
	}
	before := slices.Clone(items)
	got := rankPalette(items, "  pRoW ")
	want := []string{"exact", "exactAlias", "start", "word", "camel", "keyword", "middle", "fuzzy"}
	checkPaletteOrder(t, got, want...)
	if !got[2].Disabled || !slices.Equal(before, items) {
		t.Fatal("changed command metadata or input order")
	}
	if !slices.Equal(before, rankPalette(items, " \t ")) {
		t.Fatal("empty query changed default commands")
	}
}

func TestRankPaletteChineseAliasesAndMultipleTerms(t *testing.T) {
	items := []command.Item{
		{ID: "both", Title: "原生记忆", Keywords: "Codex 客户端"},
		{ID: "alias", Title: "客户端", Keywords: "旧项目，原生记忆，Codex"},
		{ID: "one", Title: "原生记忆"},
		{ID: "wrongOrder", Title: "忆记生原", Keywords: "codex"},
		{ID: "phrase", Title: "原生记忆   CODEX"},
	}
	checkPaletteOrder(t, rankPalette(items, "原生记忆  \t CoDex"), "phrase", "both", "alias")
	checkPaletteOrder(t, rankPalette(items, "原忆"), "both", "one", "phrase", "alias")
	checkPaletteOrder(t, rankPalette(items, "客户端 旧项"), "alias")
	checkPaletteOrder(t, rankPalette(items, "原生记忆 Gemini"))
}

func checkPaletteOrder(t *testing.T, items []command.Item, want ...string) {
	t.Helper()
	got := make([]string, len(items))
	for i, item := range items {
		got[i] = item.ID
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
