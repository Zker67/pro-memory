package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/theme"
	"github.com/Zker67/pro-memory/pkg/app"
)

// kind is how a config key is edited.
type kind int

const (
	kText kind = iota
	kNum
	kBool
	kChoice
)

// spec is one config key (its dotted name, as `pro-memory config set` takes it) and its control.
type spec struct {
	Key, Label, Hint string
	Kind             kind
	Min, Max, Step   float64
	Choices          []string
	Names            map[string]string
	Placeholder      string
}

// form edits a group of config keys and saves the ones changed through app.Service.SetConfig, which
// validates them as the CLI does.
type form struct {
	m *model.Model
	// title names the card the form sits in; it prefixes the controls' labels so they stay unique.
	title string
	specs []spec
	texts map[string]*ui.Signal[string]
	nums  map[string]*ui.Signal[float64]
	bools map[string]*ui.Signal[bool]
	// base is the config the fields were last loaded from; edits are what differs from it.
	base *ui.Signal[map[string]string]
}

// configValues flattens the config to dotted keys, as the JSON of config.json names them.
func configValues(cfg app.Config) map[string]string {
	raw, _ := json.Marshal(cfg)
	var root map[string]any
	_ = json.Unmarshal(raw, &root)
	out := map[string]string{}
	for _, d := range app.Sources() {
		out["collector.extract."+d.ID] = strconv.FormatBool(cfg.Collector.ExtractEnabled(d.ID))
	}
	for host, root := range cfg.Collector.Roots {
		out["collector.root."+host] = root
	}
	for host, dirs := range cfg.Collector.ExtraRoots {
		out["collector.extra_roots."+host] = app.ExtraRootsValue(dirs)
	}
	for section, v := range root {
		obj, ok := v.(map[string]any)
		if !ok {
			continue
		}
		for k, val := range obj {
			switch x := val.(type) {
			case string:
				out[section+"."+k] = x
			case bool:
				out[section+"."+k] = strconv.FormatBool(x)
			case float64:
				out[section+"."+k] = strconv.FormatFloat(x, 'f', -1, 64)
			}
		}
	}
	return out
}

func newForm(m *model.Model, title string, specs []spec) *form {
	vals := configValues(m.Config.Peek())
	f := &form{m: m, title: title, specs: specs, texts: map[string]*ui.Signal[string]{}, nums: map[string]*ui.Signal[float64]{}, bools: map[string]*ui.Signal[bool]{},
		base: ui.NewSignalFunc(vals, nil)}
	for _, sp := range specs {
		v := vals[sp.Key]
		switch sp.Kind {
		case kNum:
			n, _ := strconv.ParseFloat(v, 64)
			f.nums[sp.Key] = ui.NewSignal(n)
		case kBool:
			f.bools[sp.Key] = ui.NewSignal(v == "true")
		default:
			f.texts[sp.Key] = ui.NewSignal(v)
		}
	}
	// Follow changes made elsewhere (the CLI) while nothing is being edited here.
	ui.Watch(m.Revision.Get, func(_, _ int) {
		if len(f.changesFrom(f.base.Peek())) == 0 {
			f.reset(m.Config.Peek())
		}
	})
	return f
}

func (f *form) value(sp spec) string {
	switch sp.Kind {
	case kNum:
		return strconv.FormatFloat(f.nums[sp.Key].Peek(), 'f', -1, 64)
	case kBool:
		return strconv.FormatBool(f.bools[sp.Key].Peek())
	}
	return strings.TrimSpace(f.texts[sp.Key].Peek())
}

func (f *form) changesFrom(vals map[string]string) [][2]string {
	var out [][2]string
	for _, sp := range f.specs {
		v := f.value(sp)
		cur := vals[sp.Key]
		if sp.Kind == kNum {
			a, _ := strconv.ParseFloat(v, 64)
			b, _ := strconv.ParseFloat(cur, 64)
			if a == b {
				continue
			}
		} else if v == cur {
			continue
		}
		out = append(out, [2]string{sp.Key, v})
	}
	return out
}

func (f *form) reset(cfg app.Config) {
	vals := configValues(cfg)
	f.base.Set(vals)
	for _, sp := range f.specs {
		v := vals[sp.Key]
		switch sp.Kind {
		case kNum:
			n, _ := strconv.ParseFloat(v, 64)
			f.nums[sp.Key].Set(n)
		case kBool:
			f.bools[sp.Key].Set(v == "true")
		default:
			f.texts[sp.Key].Set(v)
		}
	}
}

// dirty is a binding of whether any field was edited since it was loaded.
func (f *form) dirty() bool {
	vals := f.base.Get()
	for _, sp := range f.specs {
		switch sp.Kind {
		case kNum:
			f.nums[sp.Key].Get()
		case kBool:
			f.bools[sp.Key].Get()
		default:
			f.texts[sp.Key].Get()
		}
	}
	return len(f.changesFrom(vals)) > 0
}

// save applies the changed keys in order, stopping at the first the engine refuses.
func (f *form) save(c *ui.Context) bool {
	changes := f.changesFrom(f.base.Peek())
	// All or none: a rejected value leaves config.json as it was and the form as the user left it.
	if _, err := f.m.Svc.SetConfigsFrom(changes, f.base.Peek()); err != nil {
		if errors.Is(err, app.ErrGrantDraftChanged) {
			f.m.Reload()
		}
		title := "保存失败"
		var ke *app.ConfigKeyError
		if errors.As(err, &ke) {
			title += "：" + f.label(ke.Key)
			err = ke.Err
		}
		kit.Fail(c, title, err)
		return false
	}
	f.m.Reload()
	f.reset(f.m.Config.Peek())
	if len(changes) > 0 {
		kit.Done(c, "设置已保存", fmt.Sprintf("更新了 %d 项", len(changes)))
	}
	return true
}

func (f *form) label(key string) string {
	for _, sp := range f.specs {
		if sp.Key == key {
			return sp.Label
		}
	}
	return key
}

var (
	rowStyle = s.Of(kit.Line, s.Align(s.Center), s.Gap(16), s.Padding(10, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Line))
	labelCol = s.Of(s.Gap(2), kit.Fill)
	controlW = s.Width(260)
	numberW  = s.Width(140)
)

// field draws the control of key.
func (f *form) field(key string) {
	var sp spec
	for _, x := range f.specs {
		if x.Key == key {
			sp = x
		}
	}
	if sp.Key == "" {
		return
	}
	label := f.title + "：" + sp.Label
	ui.Row().Style(rowStyle).Children(func() {
		ui.Column().Style(labelCol).Children(func() {
			caption := ui.Text(sp.Label).Style(s.FontSize(14), s.FontWeight(s.Medium))
			if sp.Hint != "" {
				caption.Tooltip(sp.Hint)
			}
		})
		switch sp.Kind {
		case kNum:
			ui.NumberInput(f.nums[key], sp.Min, sp.Max, sp.Step).Label(label).Style(numberW)
		case kBool:
			ui.Switch(f.bools[key], "").Label(label)
		case kChoice:
			ui.SelectNamed(f.texts[key], sp.Choices, func(v string) string {
				if n, ok := sp.Names[v]; ok {
					return n
				}
				return v
			}).Label(label).Style(controlW)
		default:
			ui.TextInput(f.texts[key]).Placeholder(sp.Placeholder).Label(label).Style(controlW)
		}
	})
}

// footer is a form's save button.
func (f *form) footer(c *ui.Context) {
	ui.Row().Style(kit.Line, s.Justify(s.End), s.Padding(12, 0, 0, 0)).Children(func() {
		kit.Button("还原", func() { f.reset(f.m.Config.Peek()) }, kit.ButtonOptions{Variant: kit.Ghost}).Disabled(func() bool { return !f.dirty() })
		kit.Button("保存设置", func() { f.save(c) }, kit.ButtonOptions{Variant: kit.Primary}).Disabled(func() bool { return !f.dirty() })
	})
}
