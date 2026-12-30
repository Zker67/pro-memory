---
name: pro-memory
description: 🧠 跨 Agent 长期记忆 / 看开场全局档案 / 查看各客户端原生记忆 / 记住这个 / 忘掉这条记忆 / 查一下之前怎么定的 / 按需检索历史会话 / 统一检索与来源追溯 / 提交记忆建议 / 导入旧 .ai_memory / pro-memory 状态与整理。可用本地 CLI 或已接入的 MCP 查证，用 CLI 显式新增、纠错删除、同步整理长期记忆，或迁移旧项目的 `.ai_memory/`。自动注入由宿主 Hook 承担。
---

# Pro Memory

本 Skill 是独立开源工具 `pro-memory`（`CLI + 极薄 Hook + Skill`）的交互层入口。

- **自动注入由 Hook 完成**：会话启动注入静态头（`global/profile.md` + 当前项目 `notes.md`），发消息前由本地 Hook 按需召回最相关 2～3 条记忆；本 Skill 不负责自动注入。
- **防重复读取规则（关键）**：若当前会话上下文中已出现 `<pro-memory-context>`，说明 `pro-memory` 已完成同步与自动注入——**除非用户明确要求查看或手动编辑原文件，否则不要再手动读取项目里的 `.pro-memory/` 或遗留 `.ai_memory/` 文件**。
- **长期记忆读写走 `pro-memory` CLI**：不直接手改 SQLite，也不新建废弃的 `.ai_memory/` 文件夹。

## 触发场景

- 用户明确要求：“记住这个偏好/决定/踩坑”“这条记忆错了，忘掉/更新它”。
- 用户明确要求检索过往项目决策或个人习惯：“查一下我之前怎么配的 / 记忆里有没有记录”。
- 用户或 Agent 需要核实原话、分支或工具执行情况时，按需[查跨客户端历史会话](references/history.md)（CLI 或 MCP）。
- 跨项目查找、追溯依据或处理客户端记忆时，按需看[统一检索、全局档案、原生来源、采纳、写回与建议审核](references/shared-memory.md)。支持的原生来源自动可读，CLI 或 MCP 先查片段，写回另需授权。
- 用户要求触发后台整理、查看记忆状态、切换整理模型，或自检 Hook 配置。
- 用户要求将旧项目的 `.ai_memory/` 文件夹提炼迁移到 `pro-memory`。

## 职责边界

- **`pro-memory`（本机自动热记忆）**：存个人通用习惯与本机项目经验，按项目目录隔离、带行数硬上限、不污染项目 Git 仓库。
- **项目正式资产仍归各自体系**：团队共享规范写 `AGENTS.md` / `.agents/rules/`（`pro-rule`），通用方案沉淀写 `.exp/`（`pro-exp`），一次性交接写 `handoff/`（`pro-handoff`），计划写 `plans/`（`pro-plans`）。
- **严禁记录敏感信息**：不保存 API Key、token、密码、私钥或未脱敏凭据。

## 标准 CLI 命令

1. **自检与查看当前记忆**
   ```bash
   pro-memory doctor
   pro-memory status
   pro-memory show
   ```
2. **显式记住（区分全局习惯 vs 当前项目）**
   ```bash
   # 当前项目决策/踩坑/暂未开工计划
   pro-memory add "<简洁结论>" --category decision --tags "arch,api"
   pro-memory add "<已定待开工方向>" --category planned --tags "roadmap"
   # 跨项目个人习惯
   pro-memory add "<个人习惯>" --global --category preference
   ```
3. **搜索、纠错删除与核实**
   ```bash
   pro-memory search "<关键词>" --limit 5
   # 精确查 IP / 端口 / 配置键 / 报错码（字面子串，不分词）
   pro-memory search --exact "<字面值>"
   pro-memory list --status active
   # 删除后 180 天内后台整理不会再写回
   pro-memory forget <fact-id-prefix>
   # 确认某条仍然有效；planned 类顺延到期时间（默认 7 天）
   pro-memory verify <fact-id-prefix>
   ```
4. **手动采集与增量整理**

   首次全新设置默认启用发现的标准来源并只提炼新消息。旧配置保留原选择。用户要求补齐本机来源时可用 `setup --enable-local-sources`，指定目录用 `collector.root.<host>` 和绝对路径。用 `config set collector.extract.<host> false` 关闭该客户端提炼，仍保留会话采集与搜索。设为 `true` 恢复。若用户明确要求首次整理近期历史，先设置 `collector.history true` 再授权目录。Hook 只负责注入与召回。自动采集需要桌面工作台驻留。

   ```bash
   pro-memory sync --scan-only  # 只采集到本地，不调用模型
   pro-memory sync --dry-run    # 仅预览待处理任务，不补扫，可能调用模型
   pro-memory sync
   # doctor 报挂起批次时：先看，再重试或按 ID 丢弃
   pro-memory sync --list-paused
   pro-memory sync --retry-failed
   pro-memory sync --drop-paused <job-id>
   ```
5. **配置后台整理模型与翻卡片模式（`local` 程序化 / `decision` 决策模型 Jev）**
   ```bash
   pro-memory config list
   pro-memory config set llm.provider openai
   pro-memory config set llm.base_url "https://api.deepseek.com/v1"
   pro-memory config set llm.model "deepseek-v4.1-flash"
   pro-memory config set llm.thinking disabled
   pro-memory config set llm.json_mode true
   # 可选：开启 Jev 决策模型翻卡片（超时自动降级回 local）
   pro-memory config set recall.mode decision
   pro-memory config set recall.api_key "<typesafe-api-key>"
   # 随时一键开关发消息翻卡片（不影响开场静态笔记）
   pro-memory config set injection.prompt_recall false
   ```
6. **开启跨机随行模式（将项目记忆纳入 Git `.pro-memory/`）**
   ```bash
   pro-memory repo status
   pro-memory repo enable
   pro-memory repo sync
   ```
7. **提炼迁移旧项目的 `.ai_memory/`（只读，按 SHA-256 自动去重，不删原目录）**
   ```bash
   pro-memory import-legacy . --dry-run
   pro-memory import-legacy .
   # 批量扫描父目录（如多个旧项目）
   pro-memory import-legacy "<workspace-root>" --recursive --dry-run
   ```
8. **管理项目注册表与跨项目路由（`project` / `hub` / `reference`）**
   ```bash
   pro-memory projects list
   pro-memory projects scan "<workspace-root>" --mark-hub --dry-run
   pro-memory projects scan "<reference-dir>" --role reference --depth 2 --dry-run
   pro-memory projects set "<project-path>" --add-alias "业务别名" --summary "一句话定位"
   # 个人与公司仓库隔离：hub 的 realm 会下沉到子项目，跨 realm 不互相召回或写入
   pro-memory projects set "<hub-path>" --realm personal
   pro-memory projects bootstrap "<project-path>" --dry-run
   ```
9. **记忆体检与瘦身（先看再改）**
   ```bash
   pro-memory tidy --hygiene            # 零模型：近重复 / 过期计划 / 只注入不采纳 / 超长条目
   pro-memory tidy                      # 预览模型给出的合并与退役提案，不写入
   pro-memory tidy --apply              # 用户确认后再写入，旧条目标为 superseded
   ```
10. **管理多宿主自动注入 Hook**
   新装默认都关闭。根据用户要求，对已安装的 Hook 用 `pro-memory hooks enable --host codex` 或 `disable` 逐个切换注入和召回。升级保留原配置。
   ```bash
   pro-memory hooks status
   pro-memory hooks install --host all --dry-run
   ```

## 执行与回复要求

- 写入、删除、配置变更或安装 Hook 前，如涉及修改用户本机宿主配置文件，先用 `--dry-run` 预览或明确告知目标路径。
- 回复中只汇报实际执行过的命令与脱敏后的结果（如新增/删除的 fact ID、更新的 Markdown 路径、导入的旧项目清单）。
