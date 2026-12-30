package history

import (
	"time"

	"github.com/Zker67/pro-memory/pkg/app"
)

func (p *page) clearSession() {
	p.prompts.Set(false)
	p.stopFlash()
	p.flash.Set(0)
	p.actionTask.stop()
	p.copyTask.stop()
	p.actions.Set(app.HistoryActions{})
}

func (p *page) stopFlash() {
	if p.clearFlash != nil {
		p.clearFlash()
		p.clearFlash = nil
	}
}

func (p *page) highlight(id int64) {
	p.stopFlash()
	p.flash.Set(id)
	p.clearFlash = p.c.After(1600*time.Millisecond, func() {
		p.clearFlash = nil
		p.flash.Set(0)
	})
}

// A search target may belong to an assistant, branch or child task. Never
// pass that ID into the filtered view. Let the query locate its first hit.
func (p *page) promptAnchor(t app.HistoryThread) int64 {
	text := p.text.Peek()
	msgs := text.Messages
	if key := p.location(t); key != p.displayed {
		return 0
	} else if key.query != "" {
		for _, m := range msgs {
			if m.ID == p.focusID && m.IsOwnQuestion(t.Session) {
				return m.ID
			}
		}
		return 0
	}
	first := 0
	if p.visibleRows != nil {
		first, _ = p.visibleRows()
	}
	// Prefer the question that introduced the currently visible answer.
	first = min(first, len(msgs)-1)
	for i := first; i >= 0; i-- {
		if msgs[i].IsOwnQuestion(t.Session) {
			return msgs[i].ID
		}
	}
	// No previous prompt means the reader is still before the first question.
	return text.PreviousPrompt
}

// The prompt list and transcript have different offsets and row heights.
// Their scroll controllers and saved positions must never be interchanged.
func (p *page) togglePrompts(contextID int64) {
	t := p.selected.Peek()
	if t.Session == "" {
		return
	}
	p.remember()
	entering := !p.prompts.Peek()
	if entering {
		contextID = p.promptAnchor(t)
	}
	p.prompts.Set(entering)
	p.text.Set(app.Transcript{})
	p.displayed = location{}
	p.focusID = 0
	p.branchReturn.Set(position{offset: -1})
	if entering || contextID > 0 {
		p.read(contextID, position{}, 0, contextID == 0)
	} else {
		p.resume(t)
	}
}
