package native

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

func traeHeading(line string) (role, text string) {
	line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
	title, body, inline := strings.Cut(strings.Replace(line, "：", ":", 1), ":")
	switch strings.ToLower(strings.Trim(strings.TrimSpace(title), "*[] ")) {
	case "user", "you", "human", "我", "用户", "提问":
		role = "user"
	case "assistant", "trae", "trae cn", "trae ai", "builder", "solo", "ai", "助手", "智能助手", "回答":
		role = "assistant"
	default:
		return "", ""
	}
	if inline {
		if strings.HasPrefix(title, "**") && !strings.HasSuffix(title, "**") {
			body = strings.TrimPrefix(body, "**")
		}
		text = strings.TrimSpace(body)
	}
	return role, text
}

// Only named speakers become chat turns. Preserve embedded examples verbatim
// and ignore headings before the first speaker. Markdown exports have no
// reliable project or event time, so they stay in local history.
func traeMarkdown(ctx context.Context, data []byte, emit func(Record) error) error {
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return errExportFormat
	}
	src := strings.TrimSpace(strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n"))
	session := "md:" + key(src)
	var role, fence string
	var body strings.Builder
	seq := 0
	flush := func() error {
		text := transcriptText(body.String())
		body.Reset()
		if role == "" || text == "" {
			return nil
		}
		seq++
		return emit(Record{ID: fmt.Sprint(seq), Session: session, Role: role, Text: text})
	}
	for line := range strings.SplitSeq(src, "\n") {
		if err := ctx.Err(); err != nil {
			return err
		}
		marker := strings.TrimSpace(line)
		switch {
		case fence != "":
			if strings.HasPrefix(marker, fence) && strings.Trim(marker, fence[:1]) == "" {
				fence = ""
			}
		case strings.HasPrefix(marker, "~~~") || strings.HasPrefix(marker, "\x60\x60\x60"):
			fence = marker[:len(marker)-len(strings.TrimLeft(marker, marker[:1]))]
		default:
			if next, initial := traeHeading(line); next != "" {
				if err := flush(); err != nil {
					return err
				}
				role, line = next, initial
			}
		}
		if role != "" {
			body.WriteString(line)
			body.WriteByte('\n')
		}
	}
	if err := flush(); err != nil {
		return err
	}
	if seq == 0 {
		return errExportFormat
	}
	return nil
}
