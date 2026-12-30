// Package historysource inspects one authorized, indexed session on demand.
// Its results describe the source and contain no operations to launch a client.
package historysource

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/store"
)

// HistoryActions contains display and clipboard values only. Never send
// them to a shell. Empty values mean that action cannot be established.
type HistoryActions struct {
	SourceStatus, SourcePath  string
	ResumeCommand, ResumeLink string
	RetentionWarning          string
	ModifiedAt                int64
	// Kept private so callers cannot redirect a launch by editing a display row.
	root, project, stamp string
	backupLink           string
	alternateProfile     bool
}

// CheckedOrigin exposes the verified directories to the local workbench.
// They remain private on the display value and never enter its JSON.
func CheckedOrigin(a HistoryActions) (root, project string) {
	return a.root, a.project
}

// Actions rechecks session visibility and the source generation before
// describing available commands. The caller supplies its active grants.
func Actions(ctx context.Context, reader *store.Store, roots map[string]string, t store.HistoryThread) (HistoryActions, error) {
	sources, err := reader.HistorySources(ctx, roots, t)
	if err != nil {
		return HistoryActions{}, err
	}
	if len(sources) == 0 {
		return HistoryActions{}, store.ErrHistoryUnavailable
	}
	if sources[0].Restricted {
		return HistoryActions{SourceStatus: "会话跨项目，仅展示当前项目的记录"}, nil
	}
	root := roots[t.Host]
	dir, err := openHistoryRoot(root)
	if err != nil {
		return HistoryActions{SourceStatus: "来源目录不可用，已收录记录仍可查看"}, nil
	}
	defer dir.Close()
	missing := false
	for _, src := range sources {
		if err := ctx.Err(); err != nil {
			return HistoryActions{}, err
		}
		rel := src.RelativePath
		info, err := sourceStat(dir, rel)
		if err != nil {
			missing = missing || errors.Is(err, os.ErrNotExist)
			continue
		}
		action := HistoryActions{SourcePath: filepath.Join(root, rel), ModifiedAt: info.ModTime().Unix(), SourceStatus: "原始文件可用"}
		name := strings.ToLower(filepath.Base(rel))
		if strings.HasSuffix(name, ".db") || strings.HasSuffix(name, ".sqlite") || strings.HasSuffix(name, ".vscdb") {
			action.SourceStatus = "原始数据库可用"
		}
		host := config.SourceBase(t.Host)
		stamp, _, _ := strings.Cut(src.Stamp, "|")
		baseStamp := liveHistoryStamp(dir, rel, info)
		switch {
		case src.Incomplete:
			action.SourceStatus = "来源读取不完整，暂不可续聊"
		case baseStamp == "" || stamp != baseStamp || !native.SourceMetadataCurrent(host, root, rel, src.Stamp, info):
			action.SourceStatus = "原始文件有变化，等待重新核对"
		case src.ChildOnly:
			action.SourceStatus = "子代理记录，需从父会话续聊"
		case host == "codex" && (strings.EqualFold(filepath.Base(root), "archived_sessions") || strings.HasPrefix(strings.ToLower(filepath.ToSlash(rel)), "archived_sessions/")):
			action.SourceStatus = "原始会话已归档"
		default:
			action.root, action.project, action.stamp = root, src.Project, src.Stamp
			action.describeResume(dir, rel, info, t.Host, host, t.Session)
			if host == "claude" {
				action.RetentionWarning = claudeRetention(dir, rel, info, time.Now())
			}
		}
		return action, nil
	}
	if missing {
		return HistoryActions{SourceStatus: "原始文件已不在原位置，已收录记录仍可查看"}, nil
	}
	return HistoryActions{SourceStatus: "无法确认原始文件，已收录记录仍可查看"}, nil
}
