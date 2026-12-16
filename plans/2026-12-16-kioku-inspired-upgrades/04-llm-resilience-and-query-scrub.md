# Phase 4：LLM 响应 `<think>` 剥离/括号配平 JSON 解析、参数兼容降级与出站查询密钥剥离

- **状态**：`[done]`（2026-12-16 实施完成，偏差见 [00-overview.md](./00-overview.md) §8）
- **所属总览**：[00-overview.md](./00-overview.md)

## 1. 目标

1. 移植 Kioku 的**确定性 `<think>` 块剥离 + 字符串状态机括号配平 JSON 提取**，彻底消除思考模型（DeepSeek / Qwen / Claude thinking 等）或第三方中转返回前置说明、`{{template}}` 示例导致 `ParseError` 的脆性问题。
2. 为 OpenAI-compatible 整理客户端增加**参数不兼容（HTTP 400）自动单次降级与 `finish_reason=length` 显式识别**，提升各类自建/第三方兼容网关的开箱可用率。
3. 移植 Kioku 的**出站查询无占位符密钥剥离（`redact.StripSecretsForQuery`）**：在 `recall.mode=decision` 把 `user_prompt` 发往外部 Jev 决策模型前，将高置信密钥直接剥离为空格而非替换 `[REDACTED]`，既防止凭据外泄，又不让占位词污染语义决策判断。

## 2. 上游源码参考与原文摘录

### 2.1 `<think>` 剥离与字符串状态机括号配平 JSON 提取（可直接移植 Go）
- **上游精确路径**：
  - `apps/server/src/models/compatibilityCache.ts`（`L42`, `L205-L209`，`LEADING_THINK_BLOCK_RE` / `stripThinkTags`）
  - `apps/server/src/extraction/llmJson.ts`（`L6-L85`，`scanFirstJsonObject`、`extractLlmJsonObject`）
- **核心原文摘录**：
  ```ts
  const LEADING_THINK_BLOCK_RE = /^\s*(?:<think\b[^>]*>[\s\S]*?<\/think>\s*)+/i

  // 字符串状态机括号配平提取首个完整合法 JSON 对象，跳过字符串内部花括号
  export function scanFirstJsonObject(text: string): Record<string, unknown> | null {
    let pos = 0
    let attempts = 0
    while (pos < text.length && attempts < 64) {
      const start = text.indexOf('{', pos)
      if (start === -1) return null
      attempts++
      // 跳过 JSON 字符串字面量与转义符 \" / \\，精确配平花括号深度，忽略前置说明中的 {{template}}
      ...
    }
  }
  ```

### 2.2 OpenAI-compatible 参数兼容识别正则（可直接移植 Go）
- **上游精确路径**：`apps/server/src/models/compatibilityCache.ts`（`L11-L35`, `L44-L67`）
- **核心原文摘录**：
  ```ts
  export const TEMPERATURE_UNSUPPORTED_RE = /\btemperature\b/i
  export const REASONING_EXPLICIT_RE =
    /reasoning[_ -]?effort|\bthinking\b|does not support .*reasoning/i
  export const GENERIC_PARAM_UNSUPPORTED_RE =
    /unknown (?:field|parameter)|unrecognized request argument|unsupported (?:parameter|value|field)|extra inputs are not permitted/i
  export const QUOTA_ERROR_RE =
    /insufficient_quota|exceeded your current quota|quota exceeded|billing|credit balance|余额不足|额度(?:不足|已用尽|耗尽)/i
  export const CONTEXT_LENGTH_RE =
    /context_length_exceeded|maximum context length|too many tokens|prompt is too long|input.*too long|上下文.*超/i
  ```
- **对 `pro-memory` 的适配**：`pro-memory` 是短命 CLI/后台单次批处理进程，不需要复杂的全局 TTL 内存缓存；仅需在 `Client` 实例内维护简单的降级标志（本轮生效）并在首次撞到 HTTP 400 参数不支持时剥离对应字段（`thinking` / `temperature` / `response_format`）重试 1 次即可，简单零状态泄漏。

### 2.3 出站查询无占位符密钥剥离（可直接移植 Go）
- **上游精确路径**：`apps/server/src/credential/secretScrubber.ts`（`L331-L371`, `L388-L412`，`mergeRedactSpans`、`applyRedactSpans`、`prepareEmbeddingQuery`）
- **核心原文摘录**：
  ```ts
  // 查询嵌入出站前清洗：在有界扫描窗口内先剥离托管凭据与高置信密钥再截断，未命中时原样截断不改普通查询
  export function prepareEmbeddingQuery(
    rawQuery: string,
    maxChars: number,
    nowMs: number = Date.now(),
  ): { query: string; redacted: boolean } {
    const trimmed = rawQuery.trim()
    if (!trimmed) return { query: '', redacted: false }
    const scanWindow = trimmed.slice(0, QUERY_SCRUB_SCAN_MAX_CHARS)
    const merged = mergeRedactSpans(...)
    if (!merged.length) {
      return { query: trimmed.slice(0, maxChars), redacted: false }
    }
    const cleaned = applyRedactSpans(scanWindow, merged, () => ' ')
      .replace(/[ \t]{2,}/g, ' ')
      ...
    return { query: cleaned, redacted: true }
  }
  ```

## 3. 涉及文件与模块

- `internal/llm/json_extract.go`（新建，顶部注明移植自 `lonelyman0108/kioku` `apps/server/src/extraction/llmJson.ts` 与 `models/compatibilityCache.ts` @ `4634f1a`，`Apache-2.0`）：
  - `StripThinkTags(raw string) string`（剥离前置及内联 `<think>...</think>` 块，同时处理未闭合 `<think>` 尾截断保护）
  - `ScanFirstJSONObject(text string) ([]byte, bool)`（UTF-8 字符串状态机括号配平，最多 64 次尝试，校验 `json.Valid` 且首字符为 `{`）
  - `ExtractLLMJSONObject(raw string) ([]byte, bool)`（先 `StripThinkTags`，依次尝试直接对象 → ```` ```json ```` / ```` ``` ```` 围栏块 → 全文扫描）
- `internal/llm/consolidator.go`：将现有 `parseConsolidationOutput` 底层切到 `ExtractLLMJSONObject`，保留原有结构校验与二次修正提示重试逻辑。
- `internal/llm/client.go`：
  - OpenAI 响应解析同时读取 `choices[0].finish_reason`：若 `finish_reason == "length"` 且内容无法解析为完整 JSON，返回明确错误类型（如 `TruncatedError`）以便 `sync_batch.go` / 日志清晰区分“输出截断”与“格式错误”；
  - `Client` 结构体新增进程内轻降级标志（`dropThinking`、`dropTemperature`、`dropJSONMode`）；`completeOpenAI` 收到 HTTP 400 且错误体匹配对应不支持模式（且对应字段本次确实发送）时，置位标志并最多重试 1 次（同时兼容 Anthropic `thinking` 400 降级）。
  - 同步优化错误分类（区分 `QUOTA_ERROR_RE` 配额不足与 `CONTEXT_LENGTH_RE` 上下文超长），与现有 `sync_batch.go` 退避/中止策略精确对接。
- `internal/redact/redact.go`（补充，注明思路借鉴 `lonelyman0108/kioku` `apps/server/src/credential/secretScrubber.ts` @ `4634f1a`，`Apache-2.0`）：
  - 新增 `StripSecretsForQuery(text string, maxRunes int) (cleaned string, redacted bool)`：
    - 先 `StripInjected`，限定在 32KB 扫描窗口内；
    - 收集 `secretPatterns` 命中区间（合并重叠区间，对 `key=value` 模式仅剥离 value 区间或整段敏感值），用单个空格替换后折叠连续空白，再按 `maxRunes` 截断；
    - 顺手补齐未闭合 `-----BEGIN ... PRIVATE KEY-----` 截断块（无 `-----END` 尾标时向后延展清理至块末/空白行）与常见 `xox[baprs]-` Slack / `sk-ant-` Anthropic 前缀。
- `internal/recall/jev.go` & `internal/recall/router.go`：
  - 所有发往 Jev（`RouteProjects`、`Recall`、`ConfirmWriteTargetsWithJev`）的 `user_prompt` 出站前统一调用 `redact.StripSecretsForQuery(query, maxQueryRunes)`；
  - 若 `redacted == true` 且剥离后 `cleaned` 变空或退化为低信号短句，静默跳过 Jev 网络请求直接回退本地或返回空，不发无意义外网请求。
- `NOTICE`：合并列入本阶段引用的上游路径与 `Apache-2.0` 归属声明。

## 4. 具体实施步骤

1. **实现 `internal/llm/json_extract.go` 并替换解析入口**：
   - 移植 `StripThinkTags`、`ScanFirstJSONObject`、`ExtractLLMJSONObject`；
   - 补充边界测试：含 `<think>` 思考过程、含前缀说明且说明里出现 `{foo}` 或 `{{placeholder}}`、JSON 字符串值里包含转义 `\"` 和 `{}`、Markdown 多代码块、截断不完整 JSON。
2. **增强 `internal/llm/client.go` 网关兼容性与 `finish_reason` 诊断**：
   - 解析 `finish_reason`，处理 `length` 截断识别；
   - 实现 HTTP 400 参数不兼容单次自动剥离重试（`thinking` / `temperature` / `response_format`），使用 `httptest.NewServer` 构造桩网关验证降级路径与不误降级（普通业务 400 或 `content_policy_violation` 绝不触发参数降级，保留现有内容审核二分拆分逻辑！）。
3. **实现 `redact.StripSecretsForQuery` 并接入 Jev 出站链路**：
   - 保持 `redact.Sanitize` 既有行为 100% 不变（落盘记忆仍显示 `[REDACTED]`，便于人类阅读知道曾脱敏过）；
   - 新增 `StripSecretsForQuery` 专用于发往外部召回/路由模型的查询文本（命中密钥剥离为空格，未命中原样零改动返回）；
   - 在 `internal/recall/jev.go` 与 `internal/recall/router.go` 构造 `state` 前调用，并验证不会把明文密钥或 `[REDACTED]` 占位符发给 Jev。

## 5. 成功标准

- 单元测试覆盖：
  - `json_extract_test.go` 全覆盖 `<think>`、嵌套花括号字符串、伪对象前缀、围栏块与非法 JSON；
  - `client_test.go` 覆盖 400 `thinking` / `temperature` / `response_format` 不支持单次自动降级成功，且确认 `content_policy_violation` 仍原样透传给现有二分拆分逻辑；
  - `redact_test.go` 覆盖 `StripSecretsForQuery` 各种密钥格式（含未闭合 PEM 私钥块）、重叠区间合并、普通文本零改动、纯密钥查询剥离后返回空字符串；
  - `jev_test.go` 断言出站 HTTP 请求体中不含明文密钥、不含 `[REDACTED]`，且纯密钥提示词直接短路不发外部请求。
- `go vet ./...`、`go test -v -timeout 60s ./...` 全绿。

## 6. 失败分支与回滚点

- `StripThinkTags` 与 `ScanFirstJSONObject` 为纯函数增强，完全向后兼容原有合法 JSON 响应；若发生任何解析异常仍走既有 `ParseError` 隔离与重试队列。
- `StripSecretsForQuery` 未命中任何高置信密钥模式时直接按原样返回，对普通中文/英文技术查询 0 副作用。

## 7. 待确认问题

- 无阻断项；本阶段与 Phase 1/2/3 无强依赖，可独立优先实施以立即提升当前推理模型与 Jev 出站安全性。
