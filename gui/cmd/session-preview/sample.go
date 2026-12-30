package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
	"github.com/Zker67/pro-memory/pkg/app"
)

// Each sample is written in the corresponding native storage format, then
// discovered by the same scanner used for real history. No row is pre-indexed.
func writeSamples(root string) map[string]string {
	ws := filepath.Join(root, "workspace")
	for _, dir := range []string{"alpha", "beta"} {
		check(os.MkdirAll(filepath.Join(ws, dir, ".git"), 0700))
	}
	roots := map[string]string{}
	now := time.Now().UTC().Add(-time.Hour)
	topics := [][2]string{
		{"怎样让两台设备的记录对得上？", "给每条记录保留稳定的编号，并在合并前核对修改时间。"},
		{"改一下命令行的输出格式", "默认只显示结果和必要提示。详细的运行过程可以用 --verbose 查看。"},
		{"怎么验证导出的内容有没有漏项？", "先核对条数，再逐条比对原始序号、角色、时间与正文。"},
		{"给旧版本的迁移加上回归测试", "覆盖空数据、重复执行和中途中断三种情况，确认恢复时从上次进度继续。"},
		{"列表里的中文文件名怎么排序？", "按本地语言规则排序。遇到同名文件时，把完整路径作为第二排序条件。"},
		{"离线时还能查之前的讨论吗？", "保留本地索引，搜索时只读已有记录。恢复连接后再同步新增内容。"},
		{"把搜索结果带回原来的对话位置", "记录命中的消息编号，打开详情时定位到这一条，同时展示前后几轮。"},
		{"如何让深色界面里的代码更容易读？", "区分代码块与正文的背景色，语法高亮之外保留缩进和换行。"},
		{"给长列表加个键盘操作", "上下方向键选择记录，回车打开详情，按 Esc 回到原来的搜索位置。"},
		{"启动后先恢复哪些内容？", "优先恢复所选项目和会话，再按需加载原文。切换项目时取消上一个查询。"},
	}
	for i, spec := range app.Sources() {
		base := filepath.Join(root, "demo-"+spec.ID)
		if spec.ID == "codex" {
			// One synthetic account owns both the transcript and its native thread.
			base = filepath.Join(root, "isolated-hooks", ".codex")
			check(os.MkdirAll(filepath.Dir(base), 0700))
		}
		roots[spec.ID] = base
		topic := topics[i%len(topics)]
		q := topic[0]
		if i >= len(topics) {
			q = fmt.Sprintf("%s · %s", spec.Name, q)
		}
		project := filepath.Join(ws, []string{"alpha", "beta"}[i%2])
		check(clients.Write(base, spec.ID, project, q, topic[1], now.Add(-time.Duration(i+1)*time.Hour).Unix()))
	}
	codex := roots["codex"]
	check(os.MkdirAll(filepath.Join(codex, "archived_sessions"), 0700))
	write := func(folder, project, id string, ts time.Time, turns ...string) {
		file, err := os.Create(filepath.Join(folder, id+".jsonl"))
		check(err)
		defer file.Close()
		rows := json.NewEncoder(file)
		cwd := filepath.Join(ws, project)
		meta := obj{"id": id, "cwd": cwd}
		if id == "studio" {
			meta["model"] = "gpt-5"
			meta["source"] = "cli"
			meta["git"] = obj{"branch": "feature/export"}
			meta["title"] = "如何在导出时保留原始时间？"
		}
		check(rows.Encode(obj{"type": "session_meta", "payload": meta}))
		for i, body := range turns {
			kind := "user_message"
			if i%2 == 1 {
				kind = "agent_message"
			}
			at := ts.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
			check(rows.Encode(obj{"type": "event_msg", "timestamp": at, "payload": obj{"type": kind, "message": body}}))
		}
		if id == "studio" {
			check(rows.Encode(obj{"type": "event_msg", "payload": obj{"type": "token_count", "info": obj{"total_token_usage": obj{"total_tokens": 1836}}}}))
		}
	}
	messages := []string{
		"如何在导出时保留原始时间？",
		"可以把原始时间和显示时间分开。**存储时使用 UTC**，展示时再按本地时区转换。" +
			"\n\n1. 保留原始时间戳，便于去重。\n2. 只在界面里格式化日期，避免跨时区重复计算。",
		"那旧文件里的空日期怎么处理？",
		"遇到缺失值时保留空字段，避免生成错误的日期。可以在 export.go 里单独检查。",
		"给我一个能直接复用的 Go 函数，导出结果要带时区。",
		"可以用标准库处理，空时间会保留为空字符串。\n\n```go\nfunc formatTime(t time.Time) string {\n    if t.IsZero() {\n        return \"\"\n    }\n    return t.UTC().Format(time.RFC3339Nano)\n}\n```",
		"需要兼容只写到秒的旧记录吗？",
		"需要。解析时可以同时接受带小数秒和不带小数秒的时间。",
		"如果时区也丢了呢？",
		"将原始值保留下来，标明缺少时区，等确认来源后再做转换。",
		"我们还要处理跨年吗？",
		"只要按完整时间排序，跨年的先后顺序也能保留。",
	}

	messages = append(messages, "同一秒内有多条记录怎么办？", "保留可以取到的最高精度，再用原始消息序号稳定排序。", "导出文件能跨设备复现这个顺序吗？", "可以，把原始序号一并写入导出文件，读取时沿用同样的排序条件。", "测试放在哪里？", "在 `export.go` 对应的测试文件里，补上这三组样本。\n\n- **跨时区** · 转回 UTC 后保持同一时刻\n- **缺失时间** · 写出空字段\n- **重复时间** · 按原始序号排序")
	write(filepath.Join(codex, "sessions"), "alpha", "studio", now, messages...)
	write(filepath.Join(codex, "archived_sessions"), "alpha", "archive", now.Add(-48*time.Hour), "整理旧版导出脚本", "旧脚本已经停用，归档文件可按创建日期筛选。")

	return roots
}

// Exercise discovery and review against generated clients.
// Local preview mode always starts without any grants.
func seedMemoryPreview(root string, svc *app.Service) {
	ctx := context.Background()
	s, err := svc.Shared(filepath.Join(root, "workspace", "alpha"))
	check(err)
	// Use standard locations so the preview also tests first launch without setup.
	// Give each fixture a stable recency order, even on coarse file systems.
	now := time.Now().Truncate(time.Second)
	updated := now.Add(-time.Minute)
	for i, sample := range []struct{ path, body string }{
		{"isolated-hooks/.codex/memories/MEMORY.md", "导出字段保留原始时间，避免跨时区排序出错。"},
		{"isolated-hooks/.hermes/memories/MEMORY.md", "导出完成后，先核对记录总数，再抽查正文。"},
		{"isolated-hooks/.openclaw/workspace/MEMORY.md", "导出后核对文件名与时区。"},
		{"workspace/alpha/.claude/agent-memory/reviewer/MEMORY.md", "新旧两个版本的导出文件都要保留空日期。"},
		{"workspace/alpha/CLAUDE.md", "修改导出格式后执行回归测试。"},
		{"workspace/alpha/.cursor/rules/export.mdc", "日期列统一使用 UTC，保留空值。"},
		{"workspace/beta/CLAUDE.md", "另一个项目的导出记录按日期分组。"},
	} {
		path := filepath.Join(root, filepath.FromSlash(sample.path))
		check(os.MkdirAll(filepath.Dir(path), 0700))
		check(os.WriteFile(path, []byte(sample.body), 0600))
		stamp := updated.Add(-time.Duration(i) * time.Minute)
		check(os.Chtimes(path, stamp, stamp))
	}
	seedNativeThreads(filepath.Join(root, "isolated-hooks", ".codex"), now)
	matches, err := s.Find(ctx, app.SharedFindInput{Source: "history", Agent: "codex", Query: "导出结果要带时区", PromptsOnly: true, Exact: true})
	check(err)
	if len(matches.Items) == 1 {
		hit := matches.Items[0]
		check(s.Enable(ctx, true))
		receipt, err := s.Suggest(ctx, app.SharedSuggestInput{Content: "导出结果要带时区。", Session: hit.Session, MessageID: hit.MessageID})
		check(err)
		_, err = s.Decide(ctx, receipt.ID, true)
		check(err)
		check(s.Enable(ctx, false))
	}
	_, err = svc.SaveNotes(app.GlobalKey, "# 全局档案\n- 做导出任务时，先说文件位置和记录条数。\n", "", true)
	check(err)
}
