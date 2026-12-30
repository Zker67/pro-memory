// Package settings is the settings dialog: the consolidation and recall models (keys are only ever
// written to the 0600 credentials.json and never shown), the agent hosts' hooks (every change
// previewed as a diff of the real config file before it is written), budgets and policies, and the
// secret-safe health diagnostics.
package settings

import (
	"context"
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

var tabNames = []string{"模型与召回", "服务与宿主", "对话来源", "排除目录", "预算与策略", "健康诊断"}
var tabIcons = []string{"Bot", "Power", "History", "FolderTree", "Hourglass", "Activity"}

// Tab indices exposed for direct navigation into a specific settings tab.
const (
	TabModels       = model.SettingsModels
	TabServiceHooks = model.SettingsServiceHooks
	TabSources      = model.SettingsSources
	TabFolders      = model.SettingsFolders
	TabPolicy       = model.SettingsPolicy
	TabDoctor       = model.SettingsDoctor
)

var (
	tabItem = s.Of(kit.Line, s.Justify(s.Start), s.Gap(10), s.Height(34), s.Padding(0, 10), s.Radius(theme.RadiusMD), s.TextColor(theme.InkSoft),
		s.Cursor(s.CursorPointer), s.Hover(s.Background(theme.Hover), s.TextColor(theme.Ink)))
	tabOn = s.Of(s.Background(theme.Selected), s.TextColor(theme.OnSelected), s.FontWeight(s.Semibold), s.Hover(s.Background(theme.Selected), s.TextColor(theme.OnSelected)))
	pane  = s.Of(kit.Fill, s.Padding(8, 28, 28, 28), s.Gap(18))
	inner = s.Of(s.Width(s.Fill), s.MaxWidth(820), s.Gap(18))
)

// Dialog is the settings dialog, opened from the foot of the rail (Ctrl+,).
func Dialog(m *model.Model) {
	ui.Watch(m.SettingsOpen.Get, func(open, _ bool) {
		if !open {
			m.SourceSettings.Set(nil)
		}
	})
	kit.Sheet(m.SettingsOpen, "设置", 1000, 720, func() { View(m) })
}

// View is the content of the settings dialog: its tabs and their panels.
func View(m *model.Model) {
	tab := m.SettingsTab
	sourceDraft := sourceForm(m)
	folderDraft := newFolderDraft(m)
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Width(190), s.NoShrink(true), s.Gap(2), s.Padding(16, 10), s.Background(theme.Muted), s.BorderWidth(0, 1, 0, 0), s.BorderColor(theme.Line)).Children(func() {
			ui.Text("设置").Style(kit.PageHead, s.Padding(0, 10, 10, 10))
			for i, name := range tabNames {
				ui.ButtonBase().Label(name).FocusRing(false).Style(tabItem, s.When(func() bool { return tab.Get() == i }, tabOn)).
					OnClick(func() { tab.Set(i) }).Children(func() {
					kit.Icon(tabIcons[i], 16)
					ui.Text(name).Style(kit.NoWrap)
				})
			}
		})
		ui.Column().Style(kit.Fill).Children(func() {
			kit.SheetHead(func() string { return tabNames[tab.Get()] }, m.SettingsOpen)
			ui.TabPanels(tab,
				func() { models(m) },
				func() { hooks(m) },
				func() { scroll(func() { sources(sourceDraft) }) },
				func() { scroll(folderDraft.view) },
				func() { policy(m) },
				func() { doctor(m) },
			)
		})
	})
}

func scroll(fn func()) {
	ui.ScrollView().Style(pane).Children(func() {
		ui.Column().Style(inner).Children(fn)
	})
}

func card(title string, fn func()) {
	ui.Column().Style(kit.Card, s.Padding(18, 20), s.Gap(4)).Children(func() {
		ui.Text(title).Style(kit.Title, s.Padding(0, 0, 6, 0))
		fn()
	})
}

var providers = []string{"openai", "anthropic", "gemini", "ollama", "none"}

func models(m *model.Model) {
	c := ui.Current()
	llm := newForm(m, "整理模型", []spec{
		{Key: "llm.provider", Label: "服务商", Kind: kChoice, Choices: providers, Names: map[string]string{"openai": "OpenAI 兼容", "anthropic": "Anthropic", "gemini": "Gemini", "ollama": "Ollama（本地）", "none": "关闭"}},
		{Key: "llm.base_url", Label: "接口地址", Placeholder: "https://api.openai.com/v1"},
		{Key: "llm.model", Label: "模型", Placeholder: "例如 deepseek-chat"},
		{Key: "llm.thinking", Label: "思考模式", Kind: kChoice, Choices: []string{"default", "enabled", "disabled"}, Names: map[string]string{"default": "跟随模型默认", "enabled": "开启", "disabled": "关闭"}},
		{Key: "llm.json_mode", Label: "强制 JSON 输出", Hint: "接口支持 response_format 时开启，可减少解析失败", Kind: kBool},
		{Key: "llm.timeout_s", Label: "超时（秒）", Kind: kNum, Min: 5, Max: 600, Step: 5},
		{Key: "llm.api_key_env", Label: "密钥环境变量", Hint: "优先读取这个环境变量，其次才用本机凭据文件", Placeholder: "OPENAI_API_KEY"},
	})
	recall := newForm(m, "召回", []spec{
		{Key: "recall.mode", Label: "召回方式", Kind: kChoice, Choices: []string{"local", "decision"}, Names: map[string]string{"local": "本地词法召回", "decision": "Jev 决策模型"}},
		{Key: "recall.base_url", Label: "决策模型地址", Placeholder: "https://api.typesafe.ai"},
		{Key: "recall.model", Label: "决策模型", Placeholder: "jev-latest"},
		{Key: "recall.min_noul", Label: "需要记忆的门槛", Hint: "决策模型判断「需要记忆」的概率低于它时不注入", Kind: kNum, Min: 0.05, Max: 0.95, Step: 0.05},
		{Key: "recall.max_candidates", Label: "候选数量上限", Kind: kNum, Min: 2, Max: 255, Step: 1},
		{Key: "recall.timeout_ms", Label: "超时（毫秒）", Kind: kNum, Min: 50, Max: 10000, Step: 50},
		{Key: "recall.fallback_local", Label: "失败时回退本地召回", Kind: kBool},
		{Key: "recall.cross_project", Label: "跨项目路由", Hint: "对话提到其他项目时，从同一场域的那个项目里召回", Kind: kBool},
		{Key: "recall.api_key_env", Label: "密钥环境变量", Placeholder: "TYPESAFE_API_KEY"},
	})
	scroll(func() {
		card("整理模型", func() {
			for _, k := range []string{"llm.provider", "llm.base_url", "llm.model", "llm.thinking", "llm.json_mode", "llm.timeout_s", "llm.api_key_env"} {
				llm.field(k)
			}
			keyRow(c, m, m.Svc.LLMKeyStatus, m.Svc.SetLLMKey)
			llm.footer(c)
			testRow(c, "测试连通", "会发送一次极短的请求，可能产生少量费用。", m.Svc.TestLLM)
		})
		card("召回", func() {
			for _, k := range []string{"recall.mode", "recall.base_url", "recall.model", "recall.min_noul", "recall.max_candidates", "recall.timeout_ms", "recall.fallback_local", "recall.cross_project", "recall.api_key_env"} {
				recall.field(k)
			}
			keyRow(c, m, m.Svc.RecallKeyStatus, m.Svc.SetRecallKey)
			recall.footer(c)
			testRow(c, "测试决策模型", "用一条探测查询调用一次决策模型。", m.Svc.TestRecall)
		})
	})
}

// keyRow shows where a key comes from (never the key) and writes or clears the local one.
func keyRow(c *ui.Context, m *model.Model, status func() app.KeyStatus, set func(string) error) {
	draft := ui.NewSignal("")
	ks := ui.NewMemoFunc(func() app.KeyStatus { m.Revision.Get(); return status() }, nil)
	ui.Row().Style(rowStyle, s.Align(s.Start)).Children(func() {
		ui.Column().Style(labelCol).Children(func() {
			ui.Text("API 密钥").Style(s.FontSize(14), s.FontWeight(s.Medium))
			ui.Row().Style(kit.Line, s.Gap(6)).Children(func() {
				ui.Dynamic(func() {
					k := ks.Get()
					switch {
					case k.Source == "env":
						kit.Chip("来自环境变量 "+k.EnvName, theme.Success)
					case k.Source == "credentials":
						kit.Chip("已保存在本机凭据文件", theme.Success)
					case !k.Required:
						kit.Chip("不需要密钥", theme.InkSoft)
					default:
						kit.Chip("未配置", theme.Warning)
					}
				})
			})
		})
		ui.Column().Style(s.Gap(8), controlW).Children(func() {
			ui.TextInput(draft).Password(true).Placeholder("粘贴新密钥").Label("新密钥").Style(s.Width(s.Fill))
			ui.Row().Style(kit.Line, s.Justify(s.End)).Children(func() {
				kit.Button("清除本机密钥", func() {
					if err := set(""); err != nil {
						kit.Fail(c, "清除失败", err)
						return
					}
					m.Reload()
					kit.Done(c, "已清除本机密钥")
				}, kit.ButtonOptions{Small: true, Variant: kit.Ghost}).Disabled(func() bool { return ks.Get().Source != "credentials" })
				kit.Button("保存密钥", func() {
					if err := set(draft.Peek()); err != nil {
						kit.Fail(c, "保存失败", err)
						return
					}
					draft.Set("")
					m.Reload()
					kit.Done(c, "密钥已保存到本机凭据文件")
				}, kit.ButtonOptions{Small: true}).Disabled(func() bool { return len(draft.Get()) < 8 })
			})
		})
	})
}

// testRow runs a connectivity probe off the main thread and shows the outcome.
func testRow(c *ui.Context, label, hint string, probe func(context.Context) (time.Duration, error)) {
	busy := ui.NewSignal(false)
	result := ui.NewSignal("")
	ok := ui.NewSignal(false)
	ui.Row().Style(kit.Line, s.Padding(10, 0, 0, 0)).Children(func() {
		kit.Button(func() string {
			if busy.Get() {
				return "正在测试…"
			}
			return label
		}, func() {
			busy.Set(true)
			result.Set("")
			kit.Async(c, func() (time.Duration, error) { return probe(context.Background()) }, func(d time.Duration, err error) {
				busy.Set(false)
				ok.Set(err == nil)
				if err != nil {
					result.Set(model.HumanError(err))
					return
				}
				result.Set(fmt.Sprintf("连通正常 · %d ms", d.Milliseconds()))
			})
		}, kit.ButtonOptions{Small: true, Icon: "Activity"}).Disabled(busy).Tooltip(hint)
		ui.Show(func() bool { return result.Get() != "" }, func() {
			ui.Text(result).Style(kit.Small, kit.Fill, s.MaxLines(3), s.TextColor(func() s.Color {
				if ok.Get() {
					return theme.Success
				}
				return theme.Danger
			}))
		})
	})
}

func policy(m *model.Model) {
	c := ui.Current()
	budget := newForm(m, "开场预算", []spec{
		{Key: "limits.global_profile_max_lines", Label: "全局档案行数上限", Kind: kNum, Min: 5, Max: 200, Step: 1},
		{Key: "limits.global_profile_max_bytes", Label: "全局档案字节上限", Kind: kNum, Min: 512, Max: 16384, Step: 128},
		{Key: "limits.project_notes_max_lines", Label: "项目笔记行数上限", Kind: kNum, Min: 5, Max: 300, Step: 1},
		{Key: "limits.project_notes_max_bytes", Label: "项目笔记字节上限", Kind: kNum, Min: 512, Max: 32768, Step: 128},
		{Key: "limits.project_index_max_lines", Label: "开场索引槽行数", Hint: "填 0 关闭", Kind: kNum, Min: 0, Max: 20, Step: 1},
		{Key: "injection.recall_limit", Label: "每次提问最多注入", Kind: kNum, Min: 0, Max: 10, Step: 1},
	})
	rules := newForm(m, "注入与隔离", []spec{
		{Key: "injection.enabled", Label: "自动注入记忆", Kind: kBool},
		{Key: "injection.prompt_recall", Label: "提问时召回", Hint: "关闭后只在会话开场注入笔记", Kind: kBool},
		{Key: "injection.hub_light_header", Label: "工作区根目录按需带入子项目", Hint: "开场只放全局档案，提到具体子项目时再带上它的笔记", Kind: kBool},
		{Key: "recall.enforce_realm", Label: "场域隔离", Hint: "不同场域的项目之间互不召回、互不写入", Kind: kBool},
		{Key: "sync.planned_ttl_days", Label: "计划有效期（天）", Hint: "填 0 不过期", Kind: kNum, Min: 0, Max: 3650, Step: 1},
		{Key: "sync.tombstone_days", Label: "防复活墓碑（天）", Hint: "遗忘的记忆在这段时间内不会被整理写回", Kind: kNum, Min: 0, Max: 3650, Step: 1},
	})
	pipeline := newForm(m, "后台整理", []spec{
		{Key: "sync.auto_trigger", Label: "对话结束后自动整理", Kind: kBool},
		{Key: "sync.idle_grace_seconds", Label: "空闲等待（秒）", Hint: "对话安静这么久才开始整理", Kind: kNum, Min: 0, Max: 3600, Step: 10},
		{Key: "sync.max_wait_seconds", Label: "最长等待（秒）", Kind: kNum, Min: 10, Max: 7200, Step: 10},
		{Key: "sync.cooldown_seconds", Label: "两次整理的间隔（秒）", Kind: kNum, Min: 0, Max: 86400, Step: 30},
		{Key: "collector.skip_subagents", Label: "跳过子 Agent 对话", Kind: kBool},
		{Key: "collector.final_assistant_only", Label: "只取每轮最后的回复", Kind: kBool},
		{Key: "collector.codeg_db_path", Label: "Codeg 数据库路径", Hint: "用于过滤定时任务的提示词，须为绝对路径", Placeholder: "可选"},
	})
	scroll(func() {
		card("开场预算", func() {
			for _, sp := range budget.specs {
				budget.field(sp.Key)
			}
			budget.footer(c)
		})
		card("注入与隔离", func() {
			for _, sp := range rules.specs {
				rules.field(sp.Key)
			}
			rules.footer(c)
		})
		card("后台整理", func() {
			for _, sp := range pipeline.specs {
				pipeline.field(sp.Key)
			}
			pipeline.footer(c)
		})
	})
}
