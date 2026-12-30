package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/history"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/syncer"
)

// This command intentionally lives outside the read-only history dispatcher,
// its batch protocol, and MCP.
func cmdHistoryClear(home string, args []string) error {
	fs := flag.NewFlagSet("history-clear", flag.ContinueOnError)
	agent := fs.String("agent", "", "指定一个已授权来源 ID，包含该客户端已授权账号的所有项目")
	all := fs.Bool("all", false, "全部已授权来源、账号和项目")
	preview := fs.Bool("preview", false, "预览可清理的会话数、消息数、保护数量和本次确认码")
	confirm := fs.String("confirm", "", "传入相同范围的预览确认码，永久清理仅供浏览的本地历史")
	machine := fs.Bool("json", false, "输出 JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 || (*agent == "") != *all || (*agent != "" && !slices.Contains(config.SourceIDs(), *agent)) || *preview == (*confirm != "") {
		return errors.New("请明确选择 --agent <来源ID> 或 --all；先用 --preview 核对，再用 --confirm <确认码> 执行")
	}
	ctx := context.Background()
	roots, err := history.Roots(home)
	if err != nil || len(roots) == 0 {
		return errors.New("没有可清理的已授权来源")
	}
	path := config.StateDBPath(home)
	reader, err := store.OpenHistoryReader(home, path)
	if err != nil {
		return errors.New("无法只读打开本地历史库")
	}
	plan, err := reader.PreviewHistoryClear(ctx, roots, *agent)
	reader.Close()
	if err != nil {
		return errors.New("无法预览，请核对来源授权和本地历史库版本")
	}
	if !*preview {
		if plan.Token != *confirm {
			return store.ErrHistoryClearChanged
		}
		lock, err := syncer.AcquireLock(home)
		if err != nil {
			return errors.New("无法取得整理锁，请稍后重试")
		}
		defer lock.Release()
		roots, err = history.Roots(home)
		if err != nil || len(roots) == 0 {
			return store.ErrHistoryClearChanged
		}
		writer, err := store.Open(home, path)
		if err != nil {
			return errors.New("无法打开本地历史库")
		}
		defer writer.Close()
		plan, err = writer.ClearHistory(ctx, roots, *agent, *confirm)
		if err != nil {
			if errors.Is(err, store.ErrHistoryClearIndex) || errors.Is(err, store.ErrHistoryClearChanged) {
				return err
			}
			return errors.New("未能提交清理，请重新预览本地历史")
		}
	}
	scope := "全部已授权来源"
	if *agent != "" {
		scope = *agent
	}
	if *machine {
		return json.NewEncoder(os.Stdout).Encode(struct {
			Preview bool   `json:"preview"`
			Agent   string `json:"agent,omitempty"`
			All     bool   `json:"all"`
			store.HistoryClearPlan
		}{*preview, *agent, *all, plan})
	}
	verb := "已清理"
	if *preview {
		verb = "预计清理"
	}
	fmt.Printf("%s（所有已授权账号与项目）：%s %d 段会话、%d 条消息，保护 %d 段会话。\n", scope, verb, plan.Sessions, plan.Messages, plan.Protected)
	if *preview && plan.Token != "" {
		fmt.Printf("仅移除本地浏览副本和索引，保留防重标记。原件和长期记忆不变，同一消息再次扫描不会恢复。此操作不可撤销。\n核对后保留原范围，将 --preview 换成 --confirm %s\n", plan.Token)
	}
	return nil
}
