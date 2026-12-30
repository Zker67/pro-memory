# gui/views — 页面与弹窗

`memories`、`tidy`、`projects`、`history` 是四个页面，导出 `View(m *model.Model)`，由 `shell/` 懒挂载；切走的页面只隐藏不销毁，草稿和滚动位置都保留，页面快捷键只在本页显示时生效。记忆页用 `kit.Workbench` 排成「范围 / 列表 / 详情」三栏，整理页和项目页是「列表 / 详情」两栏，并响应 `model.Navigate` 发来的跳转（视图、项目、条目、筛选词）。`settings`、`help` 是从每页左下角打开的弹窗，导出 `Dialog(m)`（内容是 `View(m)`）。

| 子包 | 文件 | 作用 |
| --- | --- | --- |
| `memories/` | `view.go` | 组装三栏、跳转与页面快捷键（`J/K/E/Delete/Esc`） |
| | `page.go` | 页面状态：视图、项目、筛选、排序、分页加载、计数、选中与跳转 |
| | `nav.go` | 范围栏：全部记忆、全局、各项目（有场域时按场域分组，没有记忆的折叠）、右键菜单、开场预算与待处理 |
| | `list.go` | 列表：筛选条、分类与回收站标签、筛选弹层（状态、场域）与条件标签、排序、批量条、固定的开场笔记行与事实行 |
| | `detail_fact.go` | 事实详情与就地编辑、版本历史、相关记忆、全屏 |
| | `tool_links.go`、`shared_navigation.go` | 跨页入口、项目范围、工作台返回和原会话回跳 |
| | `shared.go`、`shared_profile.go`、`shared_facts.go`、`shared_review.go` | 共享记忆工作台、档案、事实和建议审核 |
| | `shared_discovery.go`、`shared_grants.go`、`shared_native.go`、`shared_native_reader.go` | 自动发现、手动确认归属、按客户端和来源分段浏览 |
| | `shared_native_actions.go`、`shared_native_editor.go` | 采纳、提交建议和独立写回授权，原件修改预览、确认与备份恢复 |
| | `shared_scope.go`、`shared_find.go`、`shared_trace.go` | 统一范围选择、检索与证据追溯 |
| | `detail_doc.go` | 笔记阅读（小节目录）与编辑（编辑 / 分栏 / 预览）、笔记下方折叠的开场索引 |
| | `actions.go` | 复核、遗忘（确认、可撤销）、恢复、改分类、移动、批量、右键菜单 |
| | `notes.go` | 笔记草稿按作用域暂存、`Ctrl+S`、后台改动时在 Diff 里解决冲突 |
| | `snapshots.go` | 快照列表与对比，还原前二次确认（还原本身也会先留快照） |
| | `recall.go` | 召回预演弹窗（导出 `RecallDialog`，从搜索打开）与召回解释 |
| | `add.go` | 新建记忆弹窗（列表「新建」、搜索里的「新建记忆」） |
| | `common.go` | 分类名（导出 `CategoryNames` / `CategoryName`）、视图常量、条目类型与格式化 |
| `tidy/` | `view.go` | 整理页两栏：列表页签（待处理 / 后台整理 / 瘦身提案）、各页签的头部（类型标签、队列数字）、列表与底栏进度、页面快捷键（`J/K/A/E/D/Esc`） |
| | `findings.go` | 审校台：近似重复合并、超长条目拆分、过期续期、低采纳遗忘、失效项目清理、忽略与撤销、批量 |
| | `proposal.go` | 瘦身提案：按范围请整理模型出提案（可取消），合并 / 退役列表与可编辑的笔记 Diff，审阅后应用 |
| | `sync.go` | 待整理捕获、整理批次（脱敏首条预览与游标）、`sync.log` 条目的详情，立即整理 / 恢复挂起 / 丢弃挂起批次（确认后执行） |
| | `prune.go` | 导出 `PruneDialog`，项目页复用 |
| `projects/` | `view.go` | 项目页两栏：筛选条、角色与状态标签、场域与排序菜单、项目列表（右键菜单）、底栏统计、详情外框 |
| | `detail.go` | 查看项目记忆、编辑角色、场域、状态、别名、简介；Hub 改场域先确认级联数量；跨机随行与生成画像 |
| | `scan.go` | 扫描目录：系统选目录窗口、先预览再登记 |
| `settings/` | `view.go` | 设置弹窗（`Ctrl+,`），五个标签，分别为模型与召回、服务与宿主、对话来源、预算与策略和健康诊断；密钥只显示来源 |
| | `form.go` | 配置表单：按 `pro-memory config set` 的键逐项保存，校验与 CLI 一致；设置项说明在名称的悬停提示里 |
| | `hooks.go` | 6 个宿主的状态，安装 / 卸载前展示配置文件 Diff；诊断结果与复制 |
| | `sources.go` | 管理目录授权、状态和单来源补扫 |
| `history/` | `page.go`、`list.go`、`detail.go`、`relations.go`、`tools.go`、`resume.go`、`evidence.go` | 原话定位、关联记忆、会话搜索、筛选、阅读位置、关系导航、工具摘要和续聊确认 |
| `help/` | `help.go` | 使用说明弹窗（`F1`）：开始使用、记忆、整理、项目、会话、设置、快捷键七个标签 |

每个子包都有 `*_test.go`，用 `uitest` 夹具在临时目录里跑真实引擎。
