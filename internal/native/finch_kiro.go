package native

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Snapshot readers can revisit the same file, but never follow event-supplied
// paths or read past the size observed by the scanner.
func openTranscriptSnapshot(root, path string) (*os.File, int64, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) || !realPath(path) {
		return nil, 0, errGrant
	}
	before, err := os.Lstat(path)
	if err != nil {
		return nil, 0, err
	}
	if !before.Mode().IsRegular() {
		return nil, 0, errExtraFormat
	}
	f, err := os.OpenInRoot(root, rel)
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) {
		f.Close()
		if err == nil {
			err = errChanged
		}
		return nil, 0, err
	}
	return f, info.Size(), nil
}

func walkSnapshotLines(ctx context.Context, f *os.File, size int64, visit func(int64, []byte) error) error {
	if size <= 0 {
		return io.ErrUnexpectedEOF
	}
	reader := bufio.NewReaderSize(io.NewSectionReader(f, 0, size), 64<<10)
	nonempty := false
	for pos := int64(0); pos < size; {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := transcriptLine(reader)
		if err != nil && (err != io.EOF || pos+int64(len(line)) != size) {
			return err
		}
		if raw := bytes.TrimSpace(line); len(raw) != 0 {
			nonempty = true
			if err := visit(pos, raw); err != nil {
				return err
			}
		}
		pos += int64(len(line))
	}
	if !nonempty {
		return io.ErrUnexpectedEOF
	}
	return ctx.Err()
}

// Finch and Kiro use both text/data and type/kind spellings. Only descend
// through public content containers, never a tool, thinking or image block.
func snapshotVisibleText(content any) string {
	var parts []string
	var collect func(any, int)
	collect = func(raw any, depth int) {
		if depth > 4 {
			return
		}
		switch v := raw.(type) {
		case string:
			if text := transcriptText(v); text != "" {
				parts = append(parts, text)
			}
		case []any:
			for _, item := range v {
				collect(item, depth+1)
			}
		case map[string]any:
			if exportHidden(v) {
				return
			}
			kind := transcriptString(v, "type")
			if kind == "" {
				kind = transcriptString(v, "kind")
			}
			switch kind {
			case "text", "input_text", "output_text":
				text, ok := v["text"].(string)
				if !ok {
					text = transcriptString(v, "data")
				}
				collect(text, depth+1)
			case "", "content", "part":
				if text, ok := v["text"].(string); ok {
					collect(text, depth+1)
				} else if inner, ok := v["content"]; ok {
					collect(inner, depth+1)
				} else if kind != "" {
					collect(v["data"], depth+1)
				}
			}
		}
	}
	collect(content, 0)
	return strings.Join(parts, "\n")
}
