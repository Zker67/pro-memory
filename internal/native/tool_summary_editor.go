package native

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/Zker67/pro-memory/internal/store"
)

func CursorToolProject(reader *store.Store, root, rel, project, stamp string) bool {
	projects, err := cursorRegisteredProjects(reader)
	if err != nil || project == "" {
		return false
	}
	registered := cursorProjectFor(projects, filepath.Join(root, rel))
	return strings.HasSuffix(stamp, "|cursor-turn-v1:"+key(registered))
}

func (t *toolTally) editorTools(ctx context.Context, host, session, project string, in ToolInput) error {
	if !filepath.IsLocal(in.RelativePath) || strings.Contains("/"+strings.ToLower(filepath.ToSlash(in.RelativePath)), "/subagents/") {
		return errGrant
	}
	switch host {
	case "cursor", "cursor_ide":
		if in.Database != nil {
			return t.cursorIDE(ctx, session, project, in)
		}
		if host == "cursor" {
			return t.cursorLog(ctx, session, project, in)
		}
	case "antigravity":
		return t.antigravityTools(ctx, session, project, in)
	}
	return errGrant
}
