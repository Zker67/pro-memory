package memories

import (
	s "github.com/egoist/mygo/style"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
)

// NativeTab opens the client library without changing the selected memory scope.
func NativeTab(m *model.Model, dense s.Attr) {
	active := func() bool { return m.Page.Get() == model.PageMemories && m.MemoryView.Get() == "native" }
	kit.TitleTab("原生记忆", "BookOpen", "", dense, active, func() { m.Navigate(model.Target{Page: model.PageMemories, View: "native"}) }, nil)
}
