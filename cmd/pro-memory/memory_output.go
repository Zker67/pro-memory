package main

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/Zker67/pro-memory/internal/shared"
)

// Client-provided titles, documents and external suggestions are data.
// Keep their lines indented and remove terminal control sequences.
func memoryText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, redact.Sanitize(s))
}

func memoryBody(out io.Writer, s string) {
	for _, line := range strings.Split(redact.Sanitize(s), "\n") {
		fmt.Fprintln(out, "    "+memoryText(line))
	}
}

func sourceProject(s shared.Source) string {
	if s.ProjectKey != "" {
		return "项目 " + memoryText(s.ProjectKey)
	}
	return "全局"
}

func printMemorySource(out io.Writer, s shared.Source) {
	origin := "手动添加"
	if s.Automatic {
		origin = "自动发现"
	}
	access := "只读"
	if s.Writable {
		access = "已开启写权限"
	}
	fmt.Fprintf(out, "[%s] %s · %s · %s · grant=%s\n", memoryText(s.Agent), sourceProject(s), origin, access, memoryText(s.ID))
}

func printMemoryProposal(out io.Writer, p shared.Proposal, detail bool) {
	fmt.Fprintf(out, "[%s] %s · %s/%s · %s\n", memoryText(p.Status), memoryText(p.ID), memoryText(p.Scope), memoryText(p.Category), memoryText(p.Agent))
	if detail && p.TargetID != "" {
		fmt.Fprintf(out, "  更正 %s · version=%s\n", memoryText(p.TargetID), memoryText(p.TargetVersion))
		memoryBody(out, p.OldContent)
	}
	if detail {
		fmt.Fprintln(out, "  建议内容")
	}
	memoryBody(out, p.Content)
	if !detail {
		return
	}
	switch {
	case p.Evidence == "":
		// Approval and rejection receipts intentionally omit the evidence.
	case p.Session != "":
		fmt.Fprintf(out, "  历史原话 session=%s · message_id=%d\n", memoryText(p.Session), p.MessageID)
	case p.NativeRef != "":
		fmt.Fprintf(out, "  原生记忆 grant=%s · ref=%s\n", memoryText(p.NativeGrant), memoryText(p.NativeRef))
	case p.EvidenceHash != "":
		fmt.Fprintln(out, "  外部自述，未经核实")
	}
	if p.Evidence != "" {
		memoryBody(out, p.Evidence)
	}
	if p.FactID != "" {
		fmt.Fprintln(out, "  关联事实 "+memoryText(p.FactID))
	}
}

func printMemory(w io.Writer, result any) error {
	out := bufio.NewWriter(w)
	next := 0
	switch v := result.(type) {
	case shared.FindPage:
		printNativeStatus(out, v.CodexStatus, v.GrokStatus, v.DiscoveryIncomplete)
		fmt.Fprintf(out, "本页 %d 条匹配 · 历史与原生读取范围 %s\n", len(v.Items), memoryText(v.Scope))
		for _, hit := range v.Items {
			printFindHit(out, hit, v.Scope)
		}
		for _, reason := range v.Unavailable {
			fmt.Fprintln(out, "  部分来源未能检索 · "+memoryText(reason))
			if reason == "native" {
				printNativeRetry(out, v.NativeGaps)
			}
		}
		next = v.NextOffset
	case shared.TracePage:
		fmt.Fprintf(out, "本页 %d 条关联 · 批次关联仅供核对，不能视为逐字依据\n", len(v.Items))
		for _, hit := range v.Items {
			fmt.Fprintf(out, "[%s] id=%s", memoryText(hit.Kind), memoryText(hit.ID))
			if hit.Agent != "" {
				fmt.Fprint(out, " · "+memoryText(hit.Agent))
			}
			fmt.Fprintln(out)
			if hit.Snippet != "" {
				memoryBody(out, hit.Snippet)
			}
			if hit.Session != "" {
				printHistoryLink(out, hit.Session, hit.MessageID, hit.CharOffset, "project")
			}
			if hit.Ref != "" {
				printNativeLink(out, hit.Ref, hit.Grant, 0, "project")
			}
		}
		if v.Unavailable > 0 {
			fmt.Fprintf(out, "另有 %d 条依据暂不可核实\n", v.Unavailable)
		}
		next = v.NextOffset
	case shared.ProfilePage:
		if !v.InjectionEnabled {
			fmt.Fprintln(out, "开场注入已关闭")
		}
		if !v.Available {
			fmt.Fprintln(out, "暂无全局记忆档案")
			break
		}
		fmt.Fprintf(out, "全局记忆档案 · 共 %d 字\n", v.TotalChars)
		memoryBody(out, v.Body)
		if v.NextChar > 0 {
			fmt.Fprintf(out, "继续读取加 --char-offset %d\n", v.NextChar)
		}
	case shared.FactPage:
		fmt.Fprintf(out, "共 %d 条生效事实\n", v.Total)
		for _, entry := range v.Items {
			fmt.Fprintf(out, "[%s/%s] %s · %s · version=%s\n", memoryText(entry.Scope), memoryText(entry.Category), memoryText(entry.Origin), memoryText(entry.ID), memoryText(entry.Version))
			memoryBody(out, entry.Content)
		}
		next = v.NextOffset
	case shared.Entry:
		fmt.Fprintf(out, "已采纳到 %s · id=%s · version=%s\n", memoryText(v.Scope), memoryText(v.ID), memoryText(v.Version))
		memoryBody(out, v.Content)
	case shared.DiscoveryPage:
		printNativeStatus(out, v.CodexStatus, v.GrokStatus, false)
		fmt.Fprintf(out, "共 %d 个候选位置，可读来源见 memory sources\n", v.Total)
		for _, item := range v.Items {
			printCandidate(out, item)
		}
		if v.Skipped > 0 {
			fmt.Fprintf(out, "已跳过 %d 项，结果可能不完整\n", v.Skipped)
		}
		next = v.NextOffset
	case shared.EditResult:
		printNativeEdit(out, v)
	case shared.BackupPage:
		fmt.Fprintf(out, "共 %d 个备份\n", len(v.Items))
		for _, item := range v.Items {
			fmt.Fprintf(out, "  backup=%s · %s\n", memoryText(item.ID), history.LocalTime(item.CreatedAt).Format("2006-01-02 15:04:05"))
		}
	case shared.SourcePage:
		printNativeStatus(out, v.CodexStatus, v.GrokStatus, v.DiscoveryIncomplete)
		fmt.Fprintf(out, "共 %d 个原生记忆来源\n", len(v.Items))
		for _, source := range v.Items {
			printMemorySource(out, source)
		}
	case shared.Source:
		fmt.Fprint(out, "当前来源 ")
		printMemorySource(out, v)
	case shared.NativePage:
		printNativeStatus(out, v.CodexStatus, v.GrokStatus, v.DiscoveryIncomplete)
		fmt.Fprintf(out, "本批 %d 条原生来源条目\n", v.Total)
		if c := v.Counts; c != nil {
			fmt.Fprintf(out, "  本批全部类型合计 %d 项 · 记忆 %d · 摘要 %d · 指令 %d · 文档 %d（混合项合计一次）\n", c["all"], c["memory"], c["summary"], c["instruction"], c["document"])
		}
		for _, item := range v.Items {
			printMemoryItem(out, item)
		}
		if v.Unavailable > 0 || v.Skipped > 0 {
			fmt.Fprintf(out, "不可用来源 %d 个 · 已跳过 %d 项，结果可能不完整\n", v.Unavailable, v.Skipped)
			if v.NextScanOffset == 0 {
				printNativeRetry(out, v.NativeGaps)
			}
		}
		if v.NextOffset == 0 && v.NextScanOffset > 0 {
			fmt.Fprintf(out, "如需下一批，请保留 --grant 和原查询条件，去掉 --offset，使用 --scan-offset %d\n", v.NextScanOffset)
		}
		if v.NextOffset > 0 && v.Revision != "" {
			fmt.Fprintln(out, "核对本批顺序可加 --revision "+memoryText(v.Revision))
		}
		next = v.NextOffset
	case shared.NativeDetail:
		printMemoryItem(out, v.Item)
		memoryBody(out, v.Body)
		if v.NextChar > 0 {
			fmt.Fprintf(out, "继续读取加 --char-offset %d\n", v.NextChar)
		}
	case shared.Receipt:
		fmt.Fprintf(out, "建议 %s · 状态 %s\n", memoryText(v.ID), memoryText(v.Status))
	case shared.ProposalPage:
		fmt.Fprintf(out, "共 %d 条建议\n", v.Total)
		for _, p := range v.Items {
			printMemoryProposal(out, p, false)
		}
		next = v.NextOffset
	case shared.Proposal:
		printMemoryProposal(out, v, true)
	case memorySettings:
		printMemorySwitch(out, v.Enabled)
		fmt.Fprintf(out, "可读来源 %d 个\n", len(v.Grants))
		for _, source := range v.Grants {
			printMemorySource(out, source)
		}
		if len(v.Hidden) > 0 {
			fmt.Fprintf(out, "已隐藏来源 %d 个，可用 memory unhide <来源ID> 恢复\n", len(v.Hidden))
			for _, source := range v.Hidden {
				fmt.Fprintf(out, "[%s] %s · id=%s\n", memoryText(source.Agent), sourceProject(source), memoryText(source.ID))
			}
		}
		if len(v.Disconnected) > 0 {
			fmt.Fprintf(out, "仍开启写权限的失联来源 %d 个，可用 memory native-access --grant <来源ID> --read-only 关闭写权限\n", len(v.Disconnected))
			for _, source := range v.Disconnected {
				fmt.Fprintf(out, "[%s] %s · id=%s\n", memoryText(source.Agent), sourceProject(source), memoryText(source.ID))
			}
		}
	case memorySwitch:
		printMemorySwitch(out, v.Enabled)
	case memoryRevocation:
		fmt.Fprintln(out, "已停用该来源，客户端文件保持原样。用 memory status 查看已隐藏来源。")
	case memoryRestoration:
		fmt.Fprintln(out, "已取消隐藏，请用 memory sources 重新核对来源。旧引用和写权限不会恢复。")
	default:
		return errMemoryArgs
	}
	if next > 0 {
		fmt.Fprintf(out, "下一页加 --offset %d\n", next)
	}
	return out.Flush()
}

func printNativeRetry(out io.Writer, gaps []shared.NativeGap) {
	for _, gap := range gaps {
		fmt.Fprintf(out, "  %s · --grant %s", memoryText(gap.Agent), memoryText(gap.Grant))
		switch {
		case gap.Unavailable:
			fmt.Fprintln(out, " · 来源不可用")
		case gap.NextScanOffset > 0:
			fmt.Fprintf(out, " · 保留关键词，下一批使用 --scan-offset %d\n", gap.NextScanOffset)
		default:
			fmt.Fprintf(out, " · 有 %d 条无法读取\n", gap.Skipped)
		}
	}
	fmt.Fprintln(out, "  可用 memory sources 核对来源，再用 memory native-list --grant <来源ID> 单独查询。")
}

func printNativeStatus(out io.Writer, codex, grok string, incomplete bool) {
	if incomplete {
		fmt.Fprintln(out, "部分原生来源未能确认，请核实后刷新")
	}
	for _, source := range []struct{ name, status string }{{"Codex", codex}, {"Grok", grok}} {
		switch source.status {
		case "uncertain":
			fmt.Fprintf(out, "%s 当前记忆来源待核实\n", source.name)
		case "unavailable":
			fmt.Fprintf(out, "%s 当前记忆来源暂不可用\n", source.name)
		}
	}
}

func printFindHit(out io.Writer, hit shared.FindHit, scope string) {
	fmt.Fprintf(out, "[%s] %s", memoryText(hit.Source), memoryText(hit.Title))
	for _, label := range []string{hit.Agent, hit.ProjectKey, hit.Kind} {
		if label != "" {
			fmt.Fprint(out, " · "+memoryText(label))
		}
	}
	if hit.Kind == "summary" && hit.HasMemory {
		fmt.Fprint(out, " · 含原生记忆")
	}
	if hit.Relaxed {
		fmt.Fprint(out, " · 宽松匹配，请核对原话")
	}
	if hit.Reference != "" {
		fmt.Fprint(out, " · "+memoryText(hit.Reference))
	}
	fmt.Fprintln(out)
	if hit.Snippet != "" {
		memoryBody(out, hit.Snippet)
	}
	switch hit.Source {
	case "profile":
		fmt.Fprintf(out, "  memory profile --char-offset %d\n", hit.CharOffset)
	case "fact":
		fmt.Fprintln(out, "  memory search --id "+memoryText(hit.ID))
	case "native":
		printNativeLink(out, hit.Ref, hit.Grant, hit.CharOffset, scope)
	case "history":
		printHistoryLink(out, hit.Session, hit.MessageID, hit.CharOffset, scope)
	}
}

func printHistoryLink(out io.Writer, session string, messageID int64, offset int, scope string) {
	if messageID <= 0 {
		fmt.Fprintf(out, "  history show %s --scope %s\n", memoryText(session), memoryText(scope))
		return
	}
	fmt.Fprintf(out, "  history context %d --session %s --scope %s", messageID, memoryText(session), memoryText(scope))
	printLinkOffset(out, offset)
}

func printNativeLink(out io.Writer, ref, grant string, offset int, scope string) {
	fmt.Fprintf(out, "  memory native-read %s --grant %s", memoryText(ref), memoryText(grant))
	if scope == "realm" || scope == "all" {
		fmt.Fprint(out, " --scope "+scope)
	}
	printLinkOffset(out, offset)
}

func printLinkOffset(out io.Writer, offset int) {
	if offset > 0 {
		fmt.Fprintf(out, " --char-offset %d", offset)
	}
	fmt.Fprintln(out)
}

func printMemoryItem(out io.Writer, item shared.NativeItem) {
	fmt.Fprintf(out, "[%s/%s] %s", memoryText(item.Agent), memoryText(item.Kind), memoryText(item.Title))
	if item.Kind == "summary" && item.HasMemory {
		fmt.Fprint(out, " · 含原生记忆")
		if item.MemoryOffset > 0 {
			fmt.Fprintf(out, "（记忆段 --char-offset %d）", item.MemoryOffset)
		}
	}
	if item.ProjectKey != "" {
		fmt.Fprint(out, " · 项目 "+memoryText(item.ProjectKey))
	} else {
		fmt.Fprint(out, " · 全局")
	}
	if item.Reference != "" {
		fmt.Fprint(out, " · "+memoryText(item.Reference))
	}
	if item.UpdatedAt > 0 {
		fmt.Fprint(out, " · "+history.LocalTime(item.UpdatedAt).Format("2006-01-02 15:04"))
	}
	fmt.Fprint(out, "\n  ref="+memoryText(item.Ref))
	if item.Grant != "" {
		fmt.Fprint(out, " · grant="+memoryText(item.Grant))
	}
	if item.Version != "" {
		fmt.Fprint(out, " · version="+memoryText(item.Version))
	}
	if item.Editable {
		fmt.Fprint(out, " · 可编辑")
	} else if item.CanEdit {
		fmt.Fprint(out, " · 格式支持写回，当前只读")
	}
	if item.CharOffset > 0 {
		fmt.Fprintf(out, " · --char-offset %d", item.CharOffset)
	}
	fmt.Fprintln(out)
	if item.Snippet != "" {
		memoryBody(out, item.Snippet)
	}
}

func printMemorySwitch(out io.Writer, enabled bool) {
	if enabled {
		fmt.Fprintln(out, "已启用记忆建议，审核通过后生效")
	} else {
		fmt.Fprintln(out, "已停止接收记忆建议")
	}
}

func printCandidate(out io.Writer, c shared.Candidate) {
	fmt.Fprintf(out, "[%s/%s] %s · %d 项", memoryText(c.Agent), memoryText(c.Kind), memoryText(c.Label), c.Count)
	if c.ProjectOnly {
		fmt.Fprint(out, " · 仅项目")
	} else if c.GlobalOnly {
		fmt.Fprint(out, " · 仅全局")
	}
	switch {
	case c.Hidden:
		fmt.Fprint(out, " · 已隐藏")
	case c.Grant != "":
		fmt.Fprint(out, " · 可读")
	case c.ManualOnly:
		fmt.Fprint(out, " · 需手动核对")
	}
	fmt.Fprintln(out, "\n  "+memoryText(c.Path))
	fmt.Fprint(out, "  candidate="+memoryText(c.ID))
	if c.Grant != "" {
		fmt.Fprint(out, " · grant="+memoryText(c.Grant))
	}
	fmt.Fprintln(out)
}

func printNativeEdit(out io.Writer, edit shared.EditResult) {
	if edit.Applied {
		fmt.Fprintf(out, "已写入原生来源 · version=%s · backup=%s\n", memoryText(edit.Version), memoryText(edit.Backup))
		return
	}
	fmt.Fprintf(out, "预览 %s，尚未写入 · version=%s\n", memoryText(edit.Action), memoryText(edit.Version))
	fmt.Fprintf(out, "全文 %d 字 → %d 字\n", edit.BeforeChars, edit.AfterChars)
	if edit.Action == "restore" {
		fmt.Fprintln(out, "恢复将用备份替换当前整份文件。")
	}
	if edit.PreviewPartial {
		fmt.Fprintln(out, "仅展示部分内容，请核对完整影响后再确认。")
	}
	fmt.Fprintln(out, "  变更前")
	memoryBody(out, edit.Before)
	fmt.Fprintln(out, "  变更后")
	memoryBody(out, edit.After)
	fmt.Fprintf(out, "仅在确认本次变更后，原命令加 --confirm %s\n", memoryText(edit.Confirm))
}
