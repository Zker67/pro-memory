# Operations

## 构建与测试

```bash
go vet ./...
go test -v -timeout 60s ./...
go build -trimpath -ldflags "-s -w" -o ./bin/pro-memory ./cmd/pro-memory
```

### 桌面工作台（`gui/` 子模块）

```bash
cd gui
gofmt -l .
go vet ./...
go tool mygo vet ./...          # 额外检查原生 UI 的常见错误
CGO_ENABLED=0 go test ./...     # 页面测试在内存里点击输入，数据写临时目录
cd ..
go -C gui tool mygo dev         # 开发运行（热重载）
go -C gui tool mygo build       # 打包：gui/build/windows-amd64/Pro Memory.exe 与 pro-memory-setup-<version>-amd64.exe
```

根模块 `go.mod` 不依赖 MyGo；`go list -deps ./cmd/pro-memory` 中不应出现 `egoist/mygo`。

## 本机安装

- Windows PowerShell: `.\install\install.ps1`
- macOS / Linux: `bash install/install.sh`

## 运行态数据位置

- 默认数据目录：`~/.pro-memory/`（可通过环境变量 `PRO_MEMORY_HOME` 覆盖，测试与隔离环境推荐设置此变量），包含 `config.json`、`credentials.json`、`state.db`、`activity.ts`、`memory/` 与 `snapshots/`。
- 跨机随行项目目录：`<project-root>/.pro-memory/`（仅含 `notes.md` 与 `facts.jsonl`，通过 `pro-memory repo enable` 按需启用）。

- 桌面工作台的界面偏好（主题、上次打开的页面与作用域）：`%AppData%\Pro Memory\gui.json`；窗口位置由 MyGo 按 `StateKey` 保存。

## 故障排查

1. 运行 `pro-memory doctor` 与 `pro-memory config list` 检查配置（`sync.*`、`collector.*`）、SQLite FTS5、Wake 可读性、LLM 凭据状态与四宿主 Hook 状态。
2. 如需排查 Hook 输出，可将样例 JSON 管道喂给 `pro-memory hook --host claude --event session-start` 观察 stdout 与耗时。
3. 若后台整理模型误改 `profile.md` 或 `notes.md`，可从 `~/.pro-memory/snapshots/` 找到覆写前自动保留的最近 5 份滚动快照手工恢复。
4. 所有宿主 Hook 安装都会在同目录生成 `*.pro-memory-<timestamp>.bak` 备份文件，随时可回滚或运行 `pro-memory hooks uninstall --host all`。
5. 桌面工作台里「立即整理」和宿主 Hook 提示找不到 CLI 时：把 `pro-memory.exe` 放到 `Pro Memory.exe` 同目录，或确认它在 `PATH` 上。
