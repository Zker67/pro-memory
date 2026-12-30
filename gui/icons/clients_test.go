package icons_test

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/icons"
	"github.com/Zker67/pro-memory/pkg/app"
)

func TestClientMarks(t *testing.T) {
	shared := map[string]string{"cursor_ide": "cursor", "qwen_legacy": "qwen_work", "kilocode": "kilo"}
	themed := []string{"cursor", "copilot", "qoder", "opencode", "pi", "grok", "kimi", "hermes", "devin", "kilo", "mimo"}
	seen := map[ui.ImageSource]string{}
	for _, spec := range app.Sources() {
		brand := spec.ID
		if primary := shared[brand]; primary != "" {
			brand = primary
		}
		light, dark := icons.Client(spec.ID, false), icons.Client(spec.ID, true)
		if light == nil || dark == nil {
			t.Errorf("missing logo for %s", spec.ID)
			continue
		}
		if (light != dark) != slices.Contains(themed, brand) {
			t.Errorf("incorrect theme variants for %s", spec.ID)
		}
		for dim, logo := range map[bool]ui.ImageSource{false: light, true: dark} {
			if icons.Client(brand, dim) != logo {
				t.Errorf("expected cached %s mark for %s", brand, spec.ID)
			}
			if other := seen[logo]; other != "" && other != brand {
				t.Errorf("%s and %s have the same client mark", other, brand)
			}
			seen[logo] = brand
		}
	}
	if icons.Client("unknown", false) != nil {
		t.Fatal("unknown sources must use the fallback")
	}
}
