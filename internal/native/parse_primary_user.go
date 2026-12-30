package native

import (
	"encoding/xml"
	"path"
	"strings"

	"github.com/Zker67/pro-memory/internal/hostprompt"
)

// Return the original sanitized text for legacy message identity, and the
// human words for display and extraction. Keep block boundaries until after
// filtering: a single injected block must not swallow an adjacent request.
func (s *transcriptState) primaryContent(v any, role string, codex bool) (string, string) {
	if role != "user" {
		text := transcriptContent(v)
		if codex && s.AppTurn {
			return text, ""
		}
		return text, text
	}
	var generated bool
	words := func(text string) string {
		visible := s.primaryWords(text)
		if codex && hostprompt.AppGenerated(visible) {
			generated = true
			return ""
		}
		return visible
	}
	var original, human string
	if raw, ok := v.(string); ok {
		original = transcriptText(raw)
		human = words(original)
	} else {
		blocks := transcriptBlocks(v, transcriptText)
		original = strings.Join(blocks, "\n")
		visible := blocks[:0]
		for _, block := range blocks {
			if text := words(block); text != "" {
				visible = append(visible, text)
			}
		}
		human = strings.Join(visible, "\n")
	}
	// A prediction and its response may span two incremental reads. Context
	// blocks alone do not start a new turn. Preserve any adjacent human input.
	if codex && (generated || human != "") {
		s.AppTurn = generated && human == ""
	}
	return original, human
}

// A pasted Alma prompt in an ordinary Codex conversation is not evidence
// of a mirror. Require the ACP driver in the first rollout header as well
// as a recognized context block, never an arbitrary mention of the ID.
func (s *transcriptState) primaryWords(text string) string {
	if s.CodexACP == nil || !*s.CodexACP {
		return primaryUserBlock(text)
	}
	system := strings.HasPrefix(text, "System: You are running inside Alma")
	if !system && !strings.HasPrefix(text, "[Context: ") {
		return primaryUserBlock(text)
	}
	id, tail := codexAlmaThread(text)
	if id == "" {
		if system {
			return ""
		}
		return primaryUserBlock(text)
	}
	if !s.Subagent && s.ParentSession == "" {
		s.AlmaThread = id
	}
	return primaryUserBlock(tail)
}

func codexAlmaThread(text string) (string, string) {
	const marker = "Your current thread ID is: "
	head, tail, closed := strings.Cut(text, "]")
	if !closed && strings.HasPrefix(text, "[Context: ") {
		return "", ""
	}
	i := strings.LastIndex(head, marker)
	if i < 0 {
		return "", ""
	}
	rest := head[i+len(marker):]
	n := 0
	for n < len(rest) {
		c := rest[n]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			break
		}
		n++
	}
	suffix := strings.TrimPrefix(rest[n:], ".")
	if n == 0 || n > 256 || (suffix != "" && !strings.ContainsRune(" \r\n\t", rune(suffix[0]))) {
		return "", ""
	}
	// Older event_msg records may flatten the context, send time and
	// question into one string. Do not drop the human request after it.
	tail = strings.TrimSpace(tail)
	if strings.HasPrefix(tail, "[Message sent-at: ") {
		_, tail, _ = strings.Cut(tail, "]")
	}
	return strings.Clone(rest[:n]), strings.TrimSpace(tail)
}

func skipImageMarkers(text string) string {
	for strings.HasPrefix(text, "[image]") {
		text = strings.TrimSpace(text[len("[image]"):])
	}
	return text
}

func primaryUserBlock(text string) string {
	for text != "" {
		probe := skipImageMarkers(text)
		switch {
		case strings.HasPrefix(probe, "# Files pasted by the user"),
			strings.HasPrefix(probe, "# Files mentioned by the user"),
			strings.HasPrefix(probe, "# Context from my IDE setup:"),
			strings.HasPrefix(probe, "## Referenced ChatGPT conversation"):
			// Desktop uses the short heading for pasted files and
			// references. Match a complete heading at a line boundary,
			// not a phrase inside the referenced conversation.
			for line := range strings.Lines(probe) {
				header := strings.TrimSpace(line)
				for _, marker := range []string{"## My request:", "# My request:", "## My request for Codex:", "# My request for Codex:"} {
					if strings.HasPrefix(header, marker) {
						return strings.TrimSpace(probe[strings.Index(line, marker)+len(marker):])
					}
				}
				probe = probe[len(line):]
			}
			return ""
		case strings.HasPrefix(probe, "IMPORTANT: Do NOT read"),
			strings.HasPrefix(probe, "Caveat: The messages below"),
			strings.HasPrefix(probe, "The following is the Codex agent history"),
			strings.HasPrefix(probe, "[Request interrupted by user"):
			return ""
		}
		if !strings.HasPrefix(probe, "<") {
			if strings.Contains(probe, "SKILL.md") && strings.Contains(probe, "\n---") {
				portable := strings.ReplaceAll(probe, `\`, "/")
				if strings.Contains(portable, "/.codex/plugins/") || strings.Contains(portable, "/plugins/cache/") {
					return ""
				}
			}
			break
		}
		head, rest, ok := strings.Cut(probe[1:], ">")
		if !ok {
			break
		}
		tag, _, _ := strings.Cut(head, " ")
		switch tag {
		case "skill":
			if !strings.HasPrefix(strings.TrimLeft(rest, "\r\n"), "<name>") {
				return text
			}
		case "relay":
			if !strings.HasPrefix(head, `relay from="`) {
				return text
			}
		case "bash-stdout", "bash-stderr", "recommended_plugins", "workspace", "context", "session_context",
			"environment_context", "permissions", "user_instructions", "user_action", "task-notification", "turn_aborted":
		default:
			if !strings.HasPrefix(tag, "system-") && !strings.HasPrefix(tag, "local-command-") {
				return text
			}
		}
		_, tail, closed := strings.Cut(rest, "</"+tag+">")
		if !closed && tag == "relay" {
			return text
		}
		text = strings.TrimSpace(tail)
	}
	return text
}

func claudeHuman(row map[string]any) bool {
	origin, _ := row["origin"].(map[string]any)
	for _, value := range []any{row["turnOrigin"], origin["kind"]} {
		if kind, ok := value.(string); ok && kind != "human" {
			return false
		}
	}
	return true
}

type projectMessage struct {
	Trigger     string `xml:"trigger,attr"`
	From        string `xml:"from,attr"`
	Text        string `xml:",chardata"`
	Attachments []struct {
		Kind string `xml:"kind,attr"`
		Name string `xml:"name,attr"`
	} `xml:"attachment"`
}

func claudeProjectContent(v any) string {
	// Decode the original envelope before sanitizing. A redaction ending
	// at whitespace can otherwise consume the XML end tags after a token.
	clean := func(raw string) string { return primaryUserBlock(strings.TrimSpace(raw)) }
	var blocks []string
	if raw, ok := v.(string); ok {
		blocks = []string{clean(raw)}
	} else {
		blocks = transcriptBlocks(v, clean)
	}
	var words []string
	for len(blocks) > 0 {
		// A separate ordinary text block may precede a project event. Join
		// only upload prefixes and the blocks of the envelope itself.
		i := 0
		for i+1 < len(blocks) && claudeProjectBody(blocks[i]) == "" {
			i++
		}
		if strings.HasPrefix(claudeProjectBody(blocks[i]), `<wake reason="`) {
			for i+1 < len(blocks) && !strings.Contains(blocks[i], "</wake>") {
				i++
			}
		}
		raw := strings.Join(blocks[:i+1], "\n")
		blocks = blocks[i+1:]
		for raw != "" {
			said, tail := claudeProjectWords(raw)
			if said != "" {
				words = append(words, said)
			}
			raw = clean(tail)
		}
	}
	return transcriptText(strings.Join(words, "\n\n"))
}

func claudeProjectBody(text string) string {
	body := skipImageMarkers(text)
	for strings.HasPrefix(body, `@"`) {
		_, rest, ok := strings.Cut(body[2:], `"`)
		if !ok {
			return text
		}
		body = skipImageMarkers(strings.TrimSpace(rest))
	}
	return body
}

// Claude project relays wrap the actual trigger alongside machine events
// and prior messages. Only a complete envelope is interpreted. Incomplete
// tags can also be examples pasted by a user.
func claudeProjectWords(text string) (string, string) {
	body := claudeProjectBody(text)
	if !strings.HasPrefix(body, `<wake reason="`) {
		return text, ""
	}
	head, tail, ok := strings.Cut(body, "</wake>")
	if !ok {
		return text, ""
	}
	var envelope struct {
		XMLName  xml.Name         `xml:"wake"`
		Messages []projectMessage `xml:"project>message"`
		Direct   []projectMessage `xml:"message"`
	}
	if xml.Unmarshal([]byte(head+"</wake>"), &envelope) != nil {
		return text, ""
	}
	var words []string
	for _, msg := range append(envelope.Messages, envelope.Direct...) {
		if msg.Trigger != "true" || msg.From != "human" {
			continue
		}
		var parts []string
		if said := primaryUserBlock(strings.TrimSpace(msg.Text)); said != "" {
			parts = append(parts, said)
		}
		for _, a := range msg.Attachments {
			if a.Kind == "image" {
				parts = append(parts, "[image]")
			} else {
				name := path.Base(strings.ReplaceAll(a.Name, `\`, "/"))
				if name == "." || name == "/" || name == ".." || strings.ContainsAny(name, "\r\n") {
					name = "attachment"
				}
				parts = append(parts, "[file: "+name+"]")
			}
		}
		if len(parts) > 0 {
			words = append(words, strings.Join(parts, "\n"))
		}
	}
	return strings.Join(words, "\n\n"), tail
}
