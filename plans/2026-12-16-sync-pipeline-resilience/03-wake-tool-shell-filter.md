# 阶段 03：Wake 采集器工具调用壳清洗补全 `[done]`

## 目标

修补 `internal/collector/filter.go` 中两处经真实 `sync_jobs` 样本证实的漏滤：
1. 无前导空格的命令行工具调用整条消息（如 `Bash ego-browser nodejs <<'EOF'...`）；
2. assistant 回复中跟在自然语言结论后面的尾部工具调用块（如 `exec // @exec: ...`、`Bash sed -n 1,60p ...`、`wait {"cell_id":...}`）。

消除大段 shell/JS 工具代码进入整理 prompt，降低 LLM 整理耗时、超时率与内容审核误杀风险。

## 不变量

- 严禁误杀以英文动词或工具词开头的正常自然语言（例如 `"Bash script failed because..."`、`"Read the docs carefully"`、`"Agent should check..."`）。
- 保留前置自然语言结论：当 assistant 回复为「自然语言段落 + 换行 + 工具调用块」时，仅剥离工具调用部分，完整保留前面的自然语言内容。
- 保留 `send_message_to_user_async` 及 3 字中文实质短句纠偏规则不变。

## 涉及文件或模块

- `internal/collector/filter.go`（增强 `isWakePureToolCall` 与新增 `stripEmbeddedWakeToolCalls`，在 `PrepareForConsolidation` 中对 `role == "assistant"` 调用）
- `internal/collector/filter_test.go`、`internal/collector/wake_test.go`（用真实脱敏样本补齐正反测试用例）

## 具体步骤

1. **增强无前导空格的纯工具调用识别（`isWakePureToolCall`）**
   - 保持现有规则（前导空格 + 已知工具名、`{` JSON 参数、`exec // @exec:`、`mcp__`、`default_api:`）。
   - 对无前导空格的 `Bash` / `shell` / `shell_command` / `exec_command`：当参数具备明确命令行特征时判定为工具调用壳——例如包含 heredoc（`<<'EOF'` / `<<EOF`）、管道/重定向（`| grep` / `2>&1`）、典型 CLI 命令前缀（`sed `、`rg `、`git `、`go `、`npm `、`python `、`node `、`powershell`、`ego-browser`、`curl `、`ls `、`cat `）或 `-flags` 模式，同时避开正常英文主谓句（如 `Bash is not installed`、`Bash script handles...`）。
   - 对无前导空格的 `Read` / `Edit` / `Write` / `Grep` / `Glob`：当紧跟路径（`C:\...`、`/path/...`、`./...`、含扩展名文件）或 JSON 参数 `{` 时判定为工具调用壳，自然语言句子保留。
2. **新增 assistant 尾部内嵌工具调用块剥离（`stripEmbeddedWakeToolCalls`）**
   - 调研 Wake 拼接格式：当一轮 assistant 既输出了自然语言又调用了工具时，Wake 会将工具调用拼在自然语言之后的独立行（例如：
     - `先查到一个明确差别……\nexec // @exec: {"yield_time_ms": 15000...`
     - `Build and vet pass...\nBash sed -n 1,60p uitest/*.go | grep -n ...`
     - `...\nwait {"cell_id":"g3:1335","yield_time_ms":1000}`）。
   - 在 `PrepareForConsolidation` 中（位于 `fencedBlockRe` 折叠之前，避免工具调用内部的代码块干扰），对 `role == "assistant"` 按行扫描：
     - 忽略位于围栏代码块（`` ``` ``）内部的示例文本；
     - 一旦遇到某行匹配明确的工具调用起手式（满足 `isWakePureToolCall` 的行，含 `exec // @exec:`、`wait {`、`Bash <cli-cmd>`、`mcp__*`、`default_api:*`、`run_command {` 等），将该工具调用块（含紧随其后的 heredoc/JSON 续行）剥离；
     - 若剥离后剩余自然语言为空，则直接返回 `("", false)`（使后续 `FinalizeMessages` 能把跨工具调用的相邻用户输入正确合并）；若仍有自然语言，则返回保留后的自然语言正文。
3. **补全真实样本正反回归测试**
   - 正例（必须被丢弃或剥离）：
     - `Bash ego-browser nodejs <<'EOF'\nconst task = ...\nEOF` → 整条丢弃；
     - `wait {"cell_id":"g3:1335","yield_time_ms":1000}` → 整条丢弃；
     - `先查到一个明确差别……\nexec // @exec: {"yield_time_ms": 15000} ...` → 保留 `先查到一个明确差别……`，剥离 `exec` 行；
     - `Build and vet pass. Next I'll add tests.\nBash sed -n 1,60p uitest/*.go | grep -n "Beta"` → 保留第一句，剥离 `Bash` 行。
   - 反例（必须完整保留，不得误杀）：
     - `Bash 脚本在 Windows PowerShell 5.1 下须用 Git Bash 调用。`
     - `Read the AGENTS.md before editing files.`
     - assistant 回复里用 `` ```bash `` 代码块展示给用户看的命令示例（仍按现有 `fencedBlockRe` 规则处理）。

## 验收标准

- `go test -v -timeout 60s ./internal/collector/...` 全绿，新增正反样本用例全部通过。
- 用近期真实 `wake.db` 消息做一次 `pro-memory sync --dry-run`，确认不再出现工具调用壳混入整理消息，同时前置自然语言结论无丢失。

## 失败分支与回滚点

- 若某类自然语言被误判为工具调用行，收窄无前导空格命令特征正则（宁漏勿错，确保真实架构决策和排查结论绝不被截断）。
- 回滚仅需还原 `internal/collector/filter.go` 与对应测试文件。
