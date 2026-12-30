package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The most recent twenty Codex entries reproduce an inventory dominated by
// summaries. Only the mixed thread ("studio") is linked to a real sample chat.
func seedNativeThreads(home string, now time.Time) {
	// A newer inactive file must never override an explicit profile choice.
	check(os.WriteFile(filepath.Join(home, "config.toml"), []byte("[memories]\nversion = \"v1\"\n"), 0600))
	inactive := filepath.Join(home, "memories_v2", "extensions", "ad_hoc", "notes", "inactive.md")
	check(os.MkdirAll(filepath.Dir(inactive), 0700))
	check(os.WriteFile(inactive, []byte("未启用的补充笔记"), 0600))
	rules := filepath.Join(home, "rules", "timestamps.rules")
	check(os.MkdirAll(filepath.Dir(rules), 0700))
	check(os.WriteFile(rules, []byte("所有时间戳保留来源偏移量。"), 0600))
	check(os.Chtimes(rules, now, now))
	db, err := sql.Open("sqlite", filepath.Join(home, "memories_1.sqlite"))
	check(err)
	defer db.Close()
	tx, err := db.Begin()
	check(err)
	_, err = tx.Exec(`CREATE TABLE stage1_outputs (
		thread_id TEXT PRIMARY KEY, rollout_slug TEXT, rollout_summary TEXT,
		raw_memory TEXT, generated_at INTEGER)`)
	check(err)
	put, err := tx.Prepare("INSERT INTO stage1_outputs VALUES (?, ?, ?, ?, ?)")
	check(err)
	defer put.Close()
	add := func(id, title, summary, memory string, age time.Duration) {
		_, err := put.Exec(id, title, summary, memory, now.Add(-age).Unix())
		check(err)
	}
	add("studio", "时区与日期字段约定", "讨论了跨设备排序、旧记录缺失时间和同秒多条记录的处理方式。",
		"**保留原始时间戳**，只在显示时按本地时区转换。\n\n"+
			"### 写入规则\n\n"+
			"- 时间统一为 UTC，保留原有精度。\n"+
			"- 缺失的日期保持空白，避免混入今天的日期。\n"+
			"- 同一时刻的记录按原始序号排序。\n\n"+
			"### 格式化示例\n\n```go\nfunc formatTime(t time.Time) string {\n    if t.IsZero() {\n        return \"\"\n    }\n    return t.UTC().Format(time.RFC3339Nano)\n}\n```\n\n"+
			"### 核对方法\n\n使用不同时区的两台设备打开同一份记录，核对条数和先后顺序。", time.Second)

	notes := [][2]string{
		{"离线工作区的恢复顺序", "先校验工作区编号，再恢复上次打开的条目和阅读位置。"},
		{"跨设备同步与冲突处理", "同一条记录若有两次修改，先核对更新时间和来源。"},
		{"长列表的键盘导航", "使用方向键移动，回车打开详情，按 Esc 收起最上层面板。"},
		{"文档阅读器的字号与间距", "正文行距使用字号的 1.65 倍，代码块允许换行。"},
		{"搜索结果如何回到原文", "保存来源引用和命中处的字符偏移，以便返回。"},
		{"归档与恢复的边界", "归档后保留引用信息。恢复前重新检查所属工作区。"},
		{"多语言文件名排序", "按当前语言排序，名称相同时以完整相对路径区分。"},
		{"合并重复记录的条件", "同名文件可能来自不同工作区。先验证所属项目和内容。"},
	}
	var guide strings.Builder
	for i := 0; i < 32; i++ {
		note := notes[i%len(notes)]
		fmt.Fprintf(&guide, "### %s\n\n%s\n\n在工作区 %d 复核列表、阅读位置和返回路径。\n\n", note[0], note[1], i+1)
	}
	guide.WriteString("### 验收记录\n\n末段定位成功后，核对阅读位置是否保留。")
	add("reading-guide", "工作区验收手册", "", guide.String(), 2*time.Minute+10*time.Second)
	for i := range 1024 {
		note := notes[i%len(notes)]
		title := note[0]
		age := time.Duration(i+2) * time.Second
		body, summary := "", note[1]
		if i >= 18 {
			age = time.Duration(i-17)*time.Hour + 10*time.Minute
			if i%4 == 0 || i < 26 {
				body, summary = note[1], ""
			}
			if i%11 == 0 {
				summary = "核对过工作区设置与当前设备上的显示效果。"
			}
		}
		if i < 18 || i >= 26 {
			title = fmt.Sprintf("%s · %s", title, now.Add(-age).Format("01-02 15:04:05"))
		}
		add(fmt.Sprintf("thread-%04d", i), title, summary, body, age)
	}
	check(tx.Commit())
}
