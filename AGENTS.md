# AGENTS.md

本仓库是开源项目 `pro-memory`：面向多 Coding Agent 的本地优先、可跨机随行的长期记忆系统（Go 单二进制 `CLI + 极薄 Hook + Skill`，无 MCP）。

## 核心不变量

1. **项目严格隔离**：所有检索与整理必须限定在 `scope='global'` 或当前归一化后的 `project_key`，严禁跨项目串台。
2. **Hook 零卡顿、保缓存**：
   - `SessionStart` 只输出静态头（`global/profile.md` + 当前项目 `notes.md`）；
   - `Prompt / PreInvocation` 必须按会话与输入哈希去重，并受 `injection.timeout_ms`（默认 150ms）硬超时熔断，超时或出错一律 fail-open 输出 `{}`。
3. **防重读与防重提**：
   - 跨机随行 `.pro-memory/facts.jsonl` 与遗留 `.ai_memory/` 导入均以 `synced_files` 的 SHA-256 指纹去重；
   - `SessionStart` 注入头与 `.pro-memory/notes.md` 首行必须保留防重读声明，避免 AI 重复 `read_file`。
4. **物理硬上限与脱敏**：
   - 所有 Markdown 写入必须经 `store.WriteBoundedMarkdown` 强制截断在预算行数内；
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
