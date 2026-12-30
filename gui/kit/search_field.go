package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SearchField keeps the native clear button, focus, IME and selection.
// In compact rows the default vertical padding leaves less than a full
// CJK line. Center the line in the full field with a half-DIP optical lift.
func SearchField(query *ui.Signal[string]) *ui.TextInputElement {
	field := ui.SearchField(query)
	field.Style(s.Height(32), s.Padding(0, 26, 1, 28))
	return field
}
