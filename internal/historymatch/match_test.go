package historymatch

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func mustMatcher(t testing.TB, query string, exact bool) *Matcher {
	t.Helper()
	m, err := New(query, exact)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestLiteralAndKeywords(t *testing.T) {
	for _, tt := range []struct {
		query, body string
		exact       bool
		want        string
	}{
		{"索引", "为原文添加索引。", false, "索引"},
		{"SQLITE WAL", "🙂使用sqlite wal模式", true, "sqlite wal"},
		{"SQLITE WAL", "🙂使用sqlite 的 WAL 模式", true, ""},
		{"SQLITE WAL", "先看 WAL，再比较 SQLite。", false, "WAL"},
		{"Foo_v1.go", "改在 src/Foo_v1.GO。", false, "Foo_v1.GO"},
		{"Foo_v1.go", "另有 foo-v1.go 作参考", false, ""},
		{"10.0.0.1:8080", "10.0.0.1:9090 端口切到 8080", false, ""},
		{"A%_1", "a00_1 a%X1", true, ""},
		{"A%_1", "x😀a%_1", true, "a%_1"},
		{"(a+b)*", "只含 abba", false, ""},
		{"(a+b)*", "正则 (a+b)* 的含义", false, "(a+b)*"},
		{"查询 迁移", "查询了模板，并未涉及状态合并。", false, ""},
		{"归档 迁移", "迁移之后再归档", false, "迁移"},
		{"归档 迁移", "迁移之后再归档", true, ""},
		{"怎么解决卡顿？", "处理卡顿时要先留意 CPU 信息。", true, ""},
		{"如何恢复项目？", "重启后恢复当前项目。", false, "恢复"},
		{"如何恢复项目？", "恢复账号后，" + strings.Repeat("无关记录；", 40) + "检查项目启动。", false, ""},
		{"请问什么时候？", "请关注未来产品。", false, ""},
		{"如何读取app.json文件？", "文件路径为 app.json，读取时注意缓存。", false, "文件"},
		{"如何读取app.json文件？", "文件路径为 app.yaml，读取时注意缓存。", false, ""},
		{"问答", "前言中文问答", true, "问答"},
		{"之前.txt", "只是之后.txt", false, ""},
		{"之前 模板", "模板使用方法", false, ""},
		{"提取机器码", "提取失败，机器码缺失", false, ""},
	} {
		m := mustMatcher(t, tt.query, tt.exact)
		score, at := m.Match(tt.body)
		if tt.want == "" {
			if score != 0 || at != -1 {
				t.Errorf("unexpected hit for %q on %q = (%d,%d)", tt.query, tt.body, score, at)
			}
		} else if score <= 0 || score > 1200 || at != strings.Index(tt.body, tt.want) {
			t.Errorf("bad hit for %q on %q = (%d,%d), want offset of %q", tt.query, tt.body, score, at, tt.want)
		}
	}
}

func TestASCIIIndexMatchesLiteralReference(t *testing.T) {
	for _, q := range []string{"a", "AbaBaB", "aabA", "Agents.md", "接入AaaA", "a🇨🇳Now", "目录_1.json", "AaB", strings.Repeat("A", 254) + "ab"} {
		m := mustMatcher(t, q, true)
		for _, body := range []string{"", q, strings.Repeat("中文 abcABababa", 300) + strings.ToUpper(q), strings.Repeat("a", 800) + "agentS.md", "abaBabaB", "前缀" + strings.ToUpper(q) + "文件", "前缀" + strings.Repeat("a", 65536) + "B 下一轮"} {
			want := strings.Index(strings.ToLower(body), strings.ToLower(q))
			if _, at := m.Match(body); at != want {
				t.Fatalf("query %q, got %d, want %d", q, at, want)
			}
		}
	}
}

func TestQueriesAreBounded(t *testing.T) {
	for _, s := range []string{"", "\n\t ", "a\x00b", "\xff", strings.Repeat("问", 257), strings.Repeat("ab ", 17)} {
		if _, err := New(s, false); err == nil {
			t.Errorf("invalid query accepted %q", s)
		}
	}
	mustMatcher(t, strings.Repeat("问", 256), false)
	mustMatcher(t, strings.Repeat("ab ", 17), true)
}

func TestRankAndSnippet(t *testing.T) {
	filename := mustMatcher(t, "file.py", false)
	backup, _ := filename.Match("file.py.bak")
	file, _ := filename.Match("使用 file.py 来" + strings.Repeat("处理数据", 120))
	if backup >= file {
		t.Fatal("a backup displaced a standalone filename")
	}
	m := mustMatcher(t, "中文 路由", false)
	literal, _ := m.Match(strings.Repeat("历史", 256) + "中文 路由")
	near, _ := m.Match("路由支持中文")
	far, _ := m.Match("中文" + strings.Repeat("记录", 50) + "路由")
	if !(literal > near && near > far && far > 0) {
		t.Fatalf("literal %d, near %d, far %d", literal, near, far)
	}

	pre := "中文" + strings.Repeat("边界情况🙂", 120)
	body := pre + "路由现在支持中文。  \t\n" + "后文" + strings.Repeat("后", 800)
	_, start := m.Match(body)
	if start != len(pre) {
		t.Fatalf("earlier stray word stole snippet at %d", start)
	}
	got := m.Snippet(body, start)
	if utf8.RuneCountInString(got) > 120 || !utf8.ValidString(got) || !strings.Contains(got, "路由现在支持中文。 后文") ||
		!strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") {
		t.Fatalf("bad snippet %q", got)
	}
	for _, s := range []int{-20, 1, len(pre) - 1, len(body), len(body) + 20} {
		if excerpt := m.Snippet(body, s); !utf8.ValidString(excerpt) || utf8.RuneCountInString(excerpt) > 120 {
			t.Fatalf("bad UTF-8 at %d", s)
		}
	}
}

// Small, labelled synthetic fixture for reproducible regressions, not an
// estimate of recall for unseen real-world queries. Keep distractors near
// the targets and include both technical identifiers and Chinese phrasing.
func TestLabelledRanking(t *testing.T) {
	docs := []string{
		"查看 export.go.bak 的兼容性测试，核对时间。",
		"导出逻辑在 export.go，按本地时间转换。",
		"索引已经重建，定期进行磁盘清理。",
		"数据库需要迁移，结束后再重建索引。",
		"迁移后只保留旧文档的链接。",
		"接口 /v1/task_2 返回 403。",
		"接口 /v1/task-2 返回 404。",
		"正式环境的主机名已更新，8080 仅供开发。",
		"正式环境只开放 443 端口，开发服务监听 8080。",
		"为每个文件增加超时控制，防止请求阻塞。",
		"召回偶尔会超时，先排查锁竞争。",
		"设置了召回次数上限，超过则停止。",
		"写入完成后重建用户卡片。",
		"备份策略从每周更换为每天执行。",
		"备份完成后定期检查恢复流程。",
		"缓存失效和跨平台导出的问题，留待下次。",
		"已决定逐步脱离客户端依赖，全部使用本地服务。",
		"客户端依赖的目录只保留常用文件。",
		"找到了 trace_2.jsonl 中的异常。",
		"trace-2.jsonl 使用旧版格式。",
		"新方案将绘图移入后台线程，解决窗口缩放时的卡顿。",
	}
	queries := []struct {
		q    string
		want int
	}{
		{"export.go", 1},
		{"数据库 迁移 索引", 3},
		{"之前的数据库迁移怎么做的？", 3},
		{"/v1/task_2", 5},
		{"404 接口", 6},
		{"正式环境 443", 8},
		{"为什么召回会超时", 10},
		{"请问召回超时？", 10},
		{"用户卡片", 12},
		{"上次的备份策略是什么？", 13},
		{"恢复 备份", 14},
		{"跨平台导出", 15},
		{"我们为什么决定脱离客户端依赖？", 16},
		{"TRACE_2.JSONL", 18},
		{"trace-2.jsonl", 19},
		{"之前那个解决窗口缩放卡顿的方案", 20},
		{"trace.2.jsonl", -1},
		{"导出 403", -1},
		{"之前的数据库备份方案是什么？", -1},
		{"客户端 429", -1},
		{"召回超时 队列", -1},
		{"如何解决渲染卡顿？", -1},
		{"恢复 卡片", -1},
	}
	var top1, top3, positive, rejected int
	for _, q := range queries {
		m := mustMatcher(t, q.q, false)
		type hit struct{ id, score int }
		var hits []hit
		for i, doc := range docs {
			if score, _ := m.Match(doc); score > 0 {
				hits = append(hits, hit{i, score})
			}
		}
		slices.SortStableFunc(hits, func(a, b hit) int { return b.score - a.score })
		if q.want == -1 {
			if len(hits) == 0 {
				rejected++
			} else {
				t.Errorf("unexpected results for %q: %v", q.q, hits)
			}
			continue
		}
		positive++
		if len(hits) > 0 && hits[0].id == q.want {
			top1++
		} else {
			t.Errorf("wrong first result for %q, want %d: %v", q.q, q.want, hits)
		}
		for _, h := range hits[:min(3, len(hits))] {
			if h.id == q.want {
				top3++
				break
			}
		}
	}
	t.Logf("%d synthetic turns: top1=%d/%d top3=%d/%d no-match=%d/%d", len(docs), top1, positive, top3, positive, rejected, len(queries)-positive)
}

func BenchmarkMatch(b *testing.B) {
	docs := make([]string, 20000)
	for i := range docs {
		s := fmt.Sprintf("第 %d 条消息。", i) + strings.Repeat("合成消息 myproject/feature.go 原文与技术说明，保留过滤条件。", 7)
		if i%200 == 0 {
			s += "查询了索引，数据库更新后才完成迁移。"
		}
		docs[i] = s
	}
	for _, q := range []string{"索引", "Feature.go", "索引 数据库", "之前的数据库迁移怎么做的？", "previous.gO"} {
		b.Run(q, func(b *testing.B) {
			m := mustMatcher(b, q, false)
			b.SetBytes(int64(len(docs) * len(docs[0])))
			b.ReportAllocs()
			for b.Loop() {
				found := 0
				for _, doc := range docs {
					if score, _ := m.Match(doc); score > 0 {
						found++
					}
				}
				if q == "Feature.go" && found != 20000 || q == "previous.gO" && found != 0 || q != "Feature.go" && q != "previous.gO" && found != 100 {
					b.Fatal(found)
				}
			}
		})
	}
}
