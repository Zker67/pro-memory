# 阶段 02：`doctor` 宿主真实覆盖率审计 `[done]`

## 目标

为 `pro-memory doctor` 增加 `host_coverage` 运行态检查：把 `hooks.installed` 的静态检查升级为“静态配置 + 近期实际触发”双校验，第一时间暴露已安装 Hook 但长期 0 触发的宿主。

## 不变量

- `pro-memory doctor` 必须保持纯只读、无密钥泄露、总耗时可控（新增查询 ≤ 200ms）。
- `wake.db` 不可用或被锁时优雅降级（输出 `ok` 或清晰说明已跳过 Wake 覆盖率比对，不阻断其他检查）。
- 不改变 `doctor` 现有检查项的名称与 JSON 顶层结构（仅向 `checks` 数组追加 `host_coverage` 项）。

## 涉及文件或模块

- `internal/collector/wake.go`（新增只读方法 `ActiveHostSessionIDs(sinceDays int) (map[string][]string, error)`，按 `agent_id` 返回近 N 天非子代理主会话的 `native_id` 列表，过滤 `spawned = 1` 与临时路径）
- `internal/store/`（新增只读查询：查询 `inject_state` 中已出现过的 `session_id` 集合，以及 `capture_queue` 近 N 天各 `host` 的触发计数）
- `internal/doctor/doctor.go`（新增 `buildHostCoverageCheck` 并接入 `Run`）
- `internal/doctor/doctor_test.go`（或新建测试文件，构造内存/临时 `wake.db` + `state.db` 覆盖各种场景）
- `docs/operations.md`（补充 `host_coverage` 检查项说明）

## 具体步骤

1. **建立宿主名称映射表（Wake `agent_id` ↔ pro-memory `host`）**
   - 明确映射：`claude-code` → `claude`、`codex` → `codex`、`antigravity` → `antigravity`、`cursor` → `cursor`、`factory` / `factory-droid` → `factory`、`gemini` → `gemini`。
   - 忽略未接入 `pro-memory` Hook 的外部会话源（如 `grok-bot`），避免误报。
2. **实现只读统计查询**
   - 在 `WakeAdapter` 新增只读查询：扫描 `sessions` 表（`updated_at >= cutoff` 且 `spawned = 0`，兼容秒/毫秒时间戳，表很小仅数千行，耗时 < 20ms），按规范化 `host` 统计近 7 天主会话数与 `native_id` 集合。
   - 在 `store.Store` 读取 `inject_state` 全部 `session_id`（及最近 `capture_queue` 按 `host` 的触发数），计算每个已安装 Hook 宿主的命中率 `matched / total`。
3. **接入 `doctor.go` 判定逻辑**
   - 仅对 `hooks` 中 `Installed == true` 且近 7 天在 Wake 中有活跃主会话（例如 `total >= 3`，避免刚装或偶发 1 次空会话误报）的宿主做判定：
     - 若某宿主 `matched == 0` 且 `capture_queue` 近 7 天也为 0：将 `host_coverage` 标记为 `warn`，在 `detail` 中精确列出宿主名与数字（例如 `codex=0/110 (installed but 0 triggers in 7d); claude=93/93; antigravity=23/24`）及排查提示（开启 `hook-trace` / 检查宿主配置）。
     - 若所有活跃已装宿主均有触发：标记为 `ok`，简明列出各活跃宿主覆盖率（例如 `claude=93/93, codex=12/12, antigravity=23/24 (last 7d)`）。
     - 若 `wake.db` 不存在或近 7 天无活跃会话：返回 `ok` 并注明跳过原因。
4. **单元测试与实机验证**
   - 编写单元测试覆盖：① 全部活跃宿主正常覆盖（`ok`）；② 某已装宿主 0/10 触发（`warn`）；③ 未安装 Hook 的宿主或 `grok-bot` 不触发误报；④ `wake.db` 缺失时安全降级；⑤ `spawned=1` 子代理会话不计入分母。
   - 实机运行 `pro-memory doctor`，确认输出直观且耗时无明显增加。

## 验收标准

- `go vet ./...` 与 `go test -v -timeout 60s ./internal/doctor/... ./internal/collector/... ./internal/store/...` 全绿。
- 实机 `pro-memory doctor` 正确展示 `host_coverage` 项及各活跃宿主 7 日覆盖率。

## 失败分支与回滚点

- 若某宿主（如未来新版本 Codex）在 `wake.db` 中的 `native_id` 与 Hook 收到的 `session_id` 格式不同导致匹配率为 0，先用 `capture_queue` 按 `host` 的近 7 天计数或 `hook-trace` 做兜底校验，避免把“ID 格式不同”误报为“0 触发”。
- 回滚仅需撤销 `doctor.go`、`wake.go`、`store` 的只读查询新增代码，不涉及任何 DB schema 变更。

## 实施结果与验证依据

- **代码落地**：新增 [coverage.go](../../internal/doctor/coverage.go) / [coverage_test.go](../../internal/doctor/coverage_test.go)、[store/coverage.go](../../internal/store/coverage.go) / [coverage_test.go](../../internal/store/coverage_test.go)、`WakeAdapter.ActiveHostSessionIDs` 与 [wake_coverage_test.go](../../internal/collector/wake_coverage_test.go)；将 `doctor` 改为只读打开 `state.db`（不建库、不迁移），并对重复项目目录缓存临时路径判定。
- **实测与性能**：30 次实测 `host_coverage` 中位耗时约 13ms（最慢 15ms）；覆盖 `0/10` 告警、样本 `<3`、已有捕获记录、Wake 缺失/锁竞争降级等全部场景；实机 `doctor` 输出 `last 7d: claude=94/94, codex=1/100, antigravity=23/24`。
- **测试结果**：`go vet ./...` 与 `go test -timeout 60s ./internal/doctor/... ./internal/collector/... ./internal/store/...` 全绿。
