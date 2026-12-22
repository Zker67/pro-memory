# 2026-12-22 全局服务启停、开机自启与按宿主禁用开关

## 目标

1. **按宿主独立停用（含 Claude）**：保留宿主 Hook 配置与信任状态的前提下，在 `config.json` 中支持按宿主停用（`hosts.disabled`），让被停用宿主在 Hook 注入/采集/触发、Wake 采集与 `doctor` 覆盖率统计全链路彻底关闭，随时可一键恢复。
2. **记忆服务总开关与进程管理**：在 `config.json` 中新增 `service.enabled`（默认 `true`，兼容旧配置），支持查看服务运行状态与后台整理进程（`sync.lock`）、启动与关闭服务；关闭服务时阻断所有 Hook 与后台整理，并温和让锁/安全终止正在运行的 `pro-memory sync --background` 进程。
3. **桌面图形界面集成**：
   - 接入 MyGo 系统托盘与关闭窗口驻留托盘；
   - 接入跨平台开机自启（`mygo.App.SetOpenAtLogin` / `WasOpenedAtLogin`，开机自启时静默驻留托盘）；
   - 在顶栏状态弹层、托盘右键菜单与设置「服务与宿主」页提供服务状态展示、一键启停、开机自启开关，以及 6 个宿主的逐个启用/停用开关。

## 不变量

- 旧版 `config.json` 不含 `service` / `hosts` 字段时，加载后默认 `service.enabled = true`、`hosts.disabled = []`，不破坏现有用户行为。
- Hook 被全局关闭或按宿主停用时，必须在读取数据库前 fail-open 返回合法空响应（Cursor `beforeSubmitPrompt` 返回 `{"continue":true}`，其余返回 `{}`）。
- `doctor` 检查项名称集合保持不变；被用户显式停用的宿主不在 `host_coverage` 中产生假警告。
- 终止后台进程必须通过 `sync.lock` 校验 PID 且优先使用 `RequestPreempt` 礼貌让锁，必要时仅终止确认为 `pro-memory` 的进程，绝不误杀无关进程。
- GUI 单元测试通过可替换回调隔离系统级登录项 API，不污染真实注册表与用户 `~/.pro-memory/`。

## 实现清单

| 模块 | 改动 |
| --- | --- |
| `internal/config` | 新增 `ServiceConfig`、`HostsConfig`，支持 `service.enabled`、`hosts.disabled`、`IsHostDisabled`、`SetHostDisabled` 与脱敏展示 |
| `internal/hook` | `Execute` 入口短路 `!cfg.Service.Enabled || cfg.IsHostDisabled(host)`；`HostStatus` 新增 `Disabled` 字段 |
| `internal/collector` | `WakeAdapter` 支持 `DisabledHosts`，在 `FetchSinceWithGrace` 中跳过停用宿主的消息并推进游标 |
| `internal/syncer` | 新增 `StopBackground(homeDir, grace)`，先 `RequestPreempt` 让锁，超时再验证镜像名后安全结束进程 |
| `internal/doctor` | `host_coverage` 排除已停用宿主，避免误报警告 |
| `cmd/pro-memory` | 新增 `service status\|start\|stop`、`hooks disable\|enable`；`sync --background` 检查 `service.enabled` 并将 `DisabledHosts` 传入 `WakeAdapter` |
| `pkg/app` | 新增 `ServiceStatus`、`SetServiceEnabled`、`SetHostDisabled`，`HookStatus` 附带 `Disabled` |
| `gui` | 接入托盘与开机自启；`model` 同步 `ServiceStatus` 与 `OpenAtLogin`；顶栏弹层与设置「服务与宿主」页新增服务启停、开机自启与逐宿主开关 |

## 验收标准

1. `go vet ./...`、`go test -timeout 60s ./...` 全部通过（含配置兼容、Hook 停用短路、Wake 宿主过滤、后台停止、doctor 排除已停用宿主测试）。
2. `gui` 下 `gofmt`、`go vet ./...`、`go tool mygo vet ./...`、`CGO_ENABLED=0 go test ./...` 全部通过（含服务启停、开机自启开关、按宿主开关 UI 测试）。
3. 运行 `install/install.ps1` 完成 CLI 与桌面端安装，并在本机启用 `claude` 停用（`pro-memory hooks disable --host claude`），验证 `pro-memory hooks status`、`pro-memory service status` 与模拟 Claude Hook 返回 `{}`。

## 回滚说明

- 随时可通过 `pro-memory hooks enable --host claude` / `pro-memory service start` 恢复配置；代码改动可通过 Git 回退提交恢复。
