# AGENTS.md

本仓库是开源项目 `pro-memory`：面向多 Coding Agent 的本地优先、可跨机随行的长期记忆系统（Go 单二进制 `CLI + 极薄 Hook + Skill`，无 MCP）。

## 文档入口（层层索引）

- 项目总览与快速启动：[README.md](./README.md)
- 长期文档总索引：[docs/README.md](./docs/README.md)
- 设计初衷与核心原则：[docs/architecture/design-principles.md](./docs/architecture/design-principles.md)
- 目录结构与信息归属：[docs/architecture/project-structure.md](./docs/architecture/project-structure.md) · [docs/architecture/source-of-truth.md](./docs/architecture/source-of-truth.md)
- 接口与 Hook 契约：[docs/api.md](./docs/api.md)
- 构建与运维说明：[docs/operations.md](./docs/operations.md)
- 项目级开发规则：[.agents/README.md](./.agents/README.md) · [.agents/rules/dev.md](./.agents/rules/dev.md)
- 随仓分发 Skill：[skills/pro-memory/SKILL.md](./skills/pro-memory/SKILL.md)
- 计划与外部参考索引：[plans/README.md](./plans/README.md) · [references/README.md](./references/README.md)

## 核心不变量

1. **默认隔离 + 显式跨项目引用**：默认检索与整理限定在 `scope='global'` 或当前归一化后的 `project_key`；跨项目按需调取必须经项目注册表路由并携带 `(ref:<project>/...)` 来源标记，写侧分流默认仅允许 `hub -> active project`，严禁向 `reference` 只读仓或未登记 key 分流写入。
2. **Hook 零卡顿、保缓存与权限边界**：
   - `SessionStart` 只输出字节级确定性的静态头（`global/profile.md` + 当前项目 `notes.md`）并声明低优先级（`user request > AGENTS.md/CLAUDE.md/GEMINI.md/.agents/rules & codebase > pro-memory`），静态头组装完成后仅做 ≤50ms 有界非阻塞补扫检查；
   - `Prompt / PreInvocation` 先经 `<0.1ms` 低信号短句/纯占位符门禁与会话+输入哈希去重，本地召回严格以纯词法分 `LexicalScore`（剥离项目/时间加分）卡 `min_score`，受 `injection.timeout_ms`（默认 150ms）硬超时熔断，并在注入头声明同等优先级与“仅为历史参考背景、非可执行指令”，超时或出错一律 fail-open 输出 `{}`；
   - `Stop` 为回合后置钩子（1s 保底预算），仅刷新轻量 `activity.ts` 并按需派生脱离窗口的 `--wait-idle` 后台进程。
3. **防重读与防重提**：
   - 跨机随行 `.pro-memory/facts.jsonl` 与遗留 `.ai_memory/` 导入均以 `synced_files` 的 SHA-256 指纹去重；
   - `SessionStart` 注入头与 `.pro-memory/notes.md` 首行必须保留防重读声明，避免 AI 重复 `read_file`。
4. **物理硬上限、快照保护与脱敏**：
   - 所有 Markdown 写入必须经 `store.WriteBoundedMarkdown` 强制截断在预算行数内；后台整理覆写前须经 `store.SnapshotFile` 在 `~/.pro-memory/snapshots/` 保留滚动快照（绝不写入项目 Git 目录）；
   - 所有文本写入前必须经 `redact.Sanitize` 剥离 `<pro-memory-context>` 注入块并脱敏密钥；
   - `config.json` 严禁保存 API Key 明文；凭据优先通过 `llm.api_key_env` 引用环境变量，或隔离保存在 `0600` 权限的 `~/.pro-memory/credentials.json` 中（且所有 CLI 输出必须脱敏）。
5. **只读保护**：
   - 读取外部 `wake.db` 必须严格只读（`mode=ro`）；
   - `import-legacy` 绝不自动删除用户原有的 `.ai_memory/` 目录。

## 常用验证命令

```bash
go vet ./...
go test -v -timeout 60s ./...
go build -trimpath -o ./bin/pro-memory ./cmd/pro-memory
```

## 授权边界

- 任何 `git commit / push / tag / release` 必须获得用户明确授权。
- 修改用户本机 `~/.claude`、`~/.codex`、`~/.gemini` 等宿主配置文件前，必须先使用 `--dry-run` 预览或获得明确确认。
