package history

import (
	"bytes"
	"encoding/json"
	"strings"
)

// RequestIntegerBounds describes explicit JSON arguments in both transports.
// A zero maximum means only a lower bound is specified. Omitted budgets use
// the reader defaults, which cannot be requested by sending an explicit zero.
func RequestIntegerBounds(name string) (min, max int64, ok bool) {
	switch name {
	case "limit":
		return 1, maxPageItems, true
	case "max_chars":
		return 200, 8192, true
	case "message_chars":
		return 100, 4096, true
	case "before", "after":
		return 0, 12, true
	case "offset", "char_offset":
		return 0, 0, true
	case "message_id":
		return 1, 0, true
	}
	return 0, 0, false
}

// ValidRequestObject checks one raw JSON object before decoding can discard
// repeated keys or treat null as a missing filter and widen a request. The
// transport's typed decoder still checks the fields allowed for each tool.
func ValidRequestObject(data []byte) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		k, err := d.Token()
		name, ok := k.(string)
		if err != nil || !ok || strings.ToLower(name) != name || seen[name] {
			return false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil || bytes.Equal(value, []byte("null")) || bytes.Equal(value, []byte(`""`)) {
			return false
		}
		if low, high, bounded := RequestIntegerBounds(name); bounded {
			var n int64
			if json.Unmarshal(value, &n) != nil || n < low || high != 0 && n > high {
				return false
			}
		}
		seen[name] = true
	}
	end, err := d.Token()
	return err == nil && end == json.Delim('}') && d.InputOffset() == int64(len(data))
}
