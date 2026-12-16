package model

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/projicon"
	"github.com/Zker67/pro-memory/pkg/app"
)

// iconAt is where a project's icon was looked for: a project moved or turned into a hub is looked at again.
type iconAt struct {
	root string
	hub  bool
}

// WatchIcons finds, off the main thread, the own icon of each registered project whose folder exists, as
// Vibe Atlas does, and keeps them in Icons by project key. Each project is looked at once per window,
// and again when its folder or role changes.
func (m *Model) WatchIcons(c *ui.Context) {
	looked := map[string]iconAt{}
	// The registry reloads often; only the folders and roles matter here.
	places := func() string {
		var b strings.Builder
		for _, p := range m.Projects.Get() {
			fmt.Fprintf(&b, "%s\x00%s\x00%s\x00%t\n", p.Key, p.Root, p.Role, p.Missing)
		}
		return b.String()
	}
	ui.Watch(places, func(_, _ string) {
		var todo []app.ProjectInfo
		for _, p := range m.Projects.Peek() {
			at := iconAt{p.Root, p.Role == app.RoleHub}
			if p.Root == "" || p.Missing || looked[p.Key] == at {
				continue
			}
			looked[p.Key] = at
			todo = append(todo, p)
		}
		if len(todo) == 0 {
			return
		}
		go func() {
			found := map[string]ui.ImageSource{}
			gone := map[string]bool{}
			for _, p := range todo {
				data, _ := projicon.Find(p.Root, p.Role == app.RoleHub)
				if data == nil {
					gone[p.Key] = true
					continue
				}
				if src, err := projicon.Source(data); err == nil {
					found[p.Key] = src
				} else {
					gone[p.Key] = true
				}
			}
			c.Post(func() {
				icons := make(map[string]ui.ImageSource, len(m.Icons.Peek())+len(found))
				for k, v := range m.Icons.Peek() {
					if !gone[k] {
						icons[k] = v
					}
				}
				for k, v := range found {
					icons[k] = v
				}
				m.Icons.Set(icons)
			})
		}()
	})
}

// Icon returns the project's own icon, nil when it has none (or it was not found yet).
func (m *Model) Icon(key string) ui.ImageSource {
	return m.Icons.Get()[key]
}
