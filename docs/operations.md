# Operations

## 构建与测试

```bash
go vet ./...
go test -v -timeout 60s ./...
go build -trimpath -ldflags "-s -w" -o ./bin/pro-memory ./cmd/pro-memory
```

## 本机安装

- Windows PowerShell: `.\install\install.ps1`
- macOS / Linux: `bash install/install.sh`

## 运行态数据位置

- 默认数据目录：`~/.pro-memory/`（可通过环境变量 `PRO_MEMORY_HOME` 覆盖，测试与隔离环境推荐设置此变量）。
- 跨机随行项目目录：`<project-root>/.pro-memory/`（仅含 `notes.md` 与 `facts.jsonl`，通过 `pro-memory repo enable` 按需启用）。

## 故障排查

1. 运行 `pro-memory doctor` 检查配置、SQLite FTS5、Wake 可读性、LLM 凭据环境变量与四宿主 Hook 状态。
2. 如需排查 Hook 输出，可将样例 JSON 管道喂给 `pro-memory hook --host claude --event session-start` 观察 stdout 与耗时。
3. 所有宿主 Hook 安装都会在同目录生成 `*.pro-memory-<timestamp>.bak` 备份文件，随时可回滚或运行 `pro-memory hooks uninstall --host all`。
