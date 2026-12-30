package app

import (
	"context"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/shared"
	"github.com/Zker67/pro-memory/internal/store"
)

type (
	SharedFindInput  = shared.FindInput
	SharedFindPage   = shared.FindPage
	SharedFindHit    = shared.FindHit
	SharedTraceInput = shared.TraceInput
	SharedTracePage  = shared.TracePage
	SharedTraceHit   = shared.TraceHit
)

type MemoryClient struct {
	Agent, Label, Hint string
}

// Every registered client can use an explicit, read-only Markdown location.
// Session roots are never used as default memory paths.
func ListMemoryClients() []MemoryClient {
	out := make([]MemoryClient, 0, len(config.SourceIDs()))
	for _, spec := range config.Sources() {
		hint := "选择记忆 Markdown 文件或专用目录"
		switch spec.ID {
		case "codex":
			hint = "自动识别当前记忆、补充笔记、摘要和线程库。规则与 AGENTS.md 单独列出"
		case "claude", "zcode":
			hint = "自动记忆请先选择项目，再核对 memory 目录"
		case "gemini":
			hint = "可选个人或项目 GEMINI.md。私有记忆请选择 .gemini/tmp 下对应项目的 memory 目录"
		case "hermes":
			hint = "可选 memories 目录、MEMORY.md 或 USER.md"
		case "openclaw":
			hint = "可选工作区 MEMORY.md 或每日记忆目录"
		case "grok":
			hint = "可选当前个人记忆或具体项目的 MEMORY.md"
		case "grok_bot", "doubao":
			hint = "尚未确认本地记忆格式，可手动添加只读文档"
		case "cursor", "cursor_ide":
			hint = "项目规则可选 .cursor/rules 目录或 .cursorrules"
		case "kiro":
			hint = "项目指导可选 .kiro/steering 目录"
		case "copilot":
			hint = "项目指令可选 .github/copilot-instructions.md"
		}
		out = append(out, MemoryClient{Agent: spec.ID, Label: spec.Name, Hint: hint})
	}
	return out
}

func HistoryReference(t HistoryThread) string { return t.HistoryReference() }

func (s *Service) HistoryByRef(ctx context.Context, ref string) (HistoryThread, error) {
	if len(ref) != 35 || !strings.HasPrefix(ref, "h1_") {
		return HistoryThread{}, ErrHistoryUnavailable
	}
	return readHistory(ctx, s, func(st *store.Store, roots map[string]string) (HistoryThread, error) {
		q := store.HistoryRequest{
			Session: ref, Limit: 2, MetadataOnly: true,
			Accept: func(host, id, dir string) bool { return ref == store.HistoryRef(host, roots[host], id, dir) },
		}
		rows, total, err := st.AgentHistory(ctx, roots, q)
		// A direct reference may originate from an expanded search. Resolve
		// the original host, root and directory, without widening any grant.
		if err == nil && total == 0 {
			q.IncludeMirrors = true
			rows, total, err = st.AgentHistory(ctx, roots, q)
		}
		if err != nil {
			return HistoryThread{}, err
		}
		if total != 1 || len(rows) != 1 || rows[0].HistoryThread.HistoryReference() != ref {
			return HistoryThread{}, ErrHistoryUnavailable
		}
		return rows[0].HistoryThread, nil
	})
}
