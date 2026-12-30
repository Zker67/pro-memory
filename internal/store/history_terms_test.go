package store

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/Zker67/pro-memory/internal/historymatch"
)

func historyTermIndex(t *testing.T, docs ...string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`CREATE VIRTUAL TABLE postings USING fts5(
 tokens,content='',contentless_delete=1,detail=none,tokenize='ascii')`); err != nil {
		t.Fatal(err)
	}
	for i, text := range docs {
		if _, err = db.Exec("INSERT INTO postings(rowid,tokens) VALUES(?,?)", i+1, historyTokens(text)); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func historyTermFound(t *testing.T, db *sql.DB, row int, expression string) bool {
	t.Helper()
	var hit bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM postings WHERE rowid=? AND postings MATCH ?)", row, expression).Scan(&hit); err != nil {
		t.Fatal(err)
	}
	return hit
}

func TestHistoryTermsSubstringRecall(t *testing.T) {
	docs := []string{
		"Why is README.md tied to Go and C#?  字符索引🔎",
		"完整的历史会话，夹着  两个空格\n\t😀𠀁e\u0301，かな。한글",
		"\x00\x00\x00U+FFFD\ufffd another\x00test\r\n👩‍🔧",
		"组合：a-b_c%+ C++ d.e/f\\g -_ != || x:y",
		"AND \"OR\" NOT 'NEAR' + (abc) ^foo* {table} : []",
	}
	db := historyTermIndex(t, docs...)
	for i, text := range docs {
		rs := []rune(text)
		for start := range rs {
			for end := start + 2; end <= min(start+9, len(rs)); end++ {
				q := string(rs[start:end])
				expr := historyExpression([][]string{{q}})
				if expr == "" || !historyTermFound(t, db, i+1, expr) {
					t.Fatalf("lost literal %q at row %d", q, i+1)
				}
			}
		}
	}
	if !historyTermFound(t, db, 1, historyExpression([][]string{{"readME.MD", "GO", "c#"}})) {
		t.Fatal("ASCII case folding lost identifier")
	}
	if historyTermFound(t, db, 2, historyExpression([][]string{{"README.md"}})) {
		t.Fatal("an unrelated row passed all candidate terms")
	}
}

func TestHistoryTermsDisjunctionAndLimits(t *testing.T) {
	db := historyTermIndex(t, "消息中包含两个词 Go, 索引。", "GitHub 以及符号 %_", "无关记录")
	expr := historyExpression([][]string{{"X", "GO", "索引"}, {"github", "%_"}})
	for row := 1; row <= 3; row++ {
		if historyTermFound(t, db, row, expr) != (row <= 2) {
			t.Fatalf("bad candidate for row %d", row)
		}
	}
	for _, groups := range [][][]string{nil, {{}}, {{"ABC"}, {"字", "X", ""}}, {{"🔎"}}} {
		if historyExpression(groups) != "" {
			t.Fatalf("cannot safely filter %q", groups)
		}
	}
	var many [][]string
	var text strings.Builder
	for i := 0; i < maxHistoryPredicates; i++ {
		word := fmt.Sprintf("%03d标签xyz", i)
		many = append(many, []string{word})
		text.WriteString(word)
	}
	db = historyTermIndex(t, text.String(), many[len(many)-1][0])
	if !historyTermFound(t, db, 2, historyExpression(many)) {
		t.Fatal("lost the last OR branch")
	}
	for _, groups := range [][][]string{many, {{text.String(), "xyz"}}} {
		query := historyExpression(groups)
		predicates := strings.Count(query, " AND ") + strings.Count(query, " OR ") + 1
		if predicates > maxHistoryPredicates || query == "" || !historyTermFound(t, db, 1, query) {
			t.Fatalf("unsafe bound on %d predicates", predicates)
		}
	}
	if historyExpression(append(many, []string{"tail"})) != "" {
		t.Fatal("too many OR branches should request the full scan")
	}
}

func TestHistoryTermsRefresh(t *testing.T) {
	db := historyTermIndex(t, "old content", "a")
	if _, err := db.Exec("DELETE FROM postings WHERE rowid IN (1,2)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO postings(rowid,tokens) VALUES(1,?)", historyTokens("new content")); err != nil {
		t.Fatal(err)
	}
	if historyTermFound(t, db, 1, historyExpression([][]string{{"old"}})) ||
		!historyTermFound(t, db, 1, historyExpression([][]string{{"new"}})) {
		t.Fatal("contentless index returned stale terms after editing a message")
	}
}

func TestHistoryTermsMatcherContract(t *testing.T) {
	docs := []string{
		"关于记忆的采集与增量补扫，优先检查日志。",
		"先安装 CLI，接着导出文件，记录操作时间戳。",
		"Hook 处理召回，历史采集不用 Hook。",
		"修复数据库查询失败，命中 app.json，但跳过另一个文件。",
		"导出 时间戳 以及修改过的路径",
	}
	db := historyTermIndex(t, docs...)
	for _, q := range []string{"导出 时间戳", "文件 a", "cLi 时间戳", "历史采集", "之前怎么解决数据库失败？", "为什么不用 Hook 采集？", "如何读取app.json文件", "检查日志"} {
		for _, exact := range []bool{false, true} {
			m, err := historymatch.New(q, exact)
			if err != nil {
				t.Fatal(err)
			}
			for _, pass := range []*historymatch.Matcher{m, m.Relaxed()} {
				if pass == nil {
					continue
				}
				expr := historyExpression(pass.Candidates())
				for i, text := range docs {
					if score, _ := pass.Match(text); score != 0 && expr != "" && !historyTermFound(t, db, i+1, expr) {
						t.Fatalf("lost %q in row %d (exact=%v)", q, i+1, exact)
					}
				}
			}
		}
	}
}

func BenchmarkHistoryTokens(b *testing.B) {
	text := strings.Repeat("Project/settings/README.md 已更新。终端的一条消息，使用中文与常用的 Go/C++ 标识符。\n", 20)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	for b.Loop() {
		historyTokens(text)
	}
}
