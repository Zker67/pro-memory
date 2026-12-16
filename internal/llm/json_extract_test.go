package llm

import (
	"encoding/json"
	"testing"
)

func TestExtractLLMJSONObjectEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string // expected value of key "k", "" means extraction must fail
	}{
		{"direct", `{"k":"v"}`, "v"},
		{"leading think with braces", "<think>maybe {draft} {{x}}</think>\n{\"k\":\"v\"}", "v"},
		{"multiple think blocks", "<think>a</think><THINK type=\"r\">b {c}</THINK> {\"k\":\"v\"}", "v"},
		{"prose preamble with template braces", "Here is {{placeholder}} and {foo}: {\"k\":\"v\"}", "v"},
		{"string contains braces and escaped quotes", `prefix {"k":"a } \" { b"} tail`, `a } " { b`},
		{"json fence", "Sure:\n```json\n{\"k\":\"v\"}\n```\nDone", "v"},
		{"bare fence after a bad block", "```\n{bad}\n```\n```json\n{\"k\":\"v\"}\n```", "v"},
		{"truncated object", `{"k":"v","more":`, ""},
		{"unclosed think means no answer", "<think>still reasoning {\"k\":\"v\"}", ""},
		{"no json", "我无法提取任何记忆", ""},
		{"array is not an object", `["k","v"]`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obj, ok := ExtractLLMJSONObject(tc.raw)
			if tc.want == "" {
				if ok {
					t.Fatalf("expected no object, got %s", obj)
				}
				return
			}
			if !ok {
				t.Fatalf("expected an object from %q", tc.raw)
			}
			var m map[string]any
			if err := json.Unmarshal(obj, &m); err != nil || m["k"] != tc.want {
				t.Fatalf("unexpected object %s (err=%v)", obj, err)
			}
		})
	}
}

func TestParseConsolidationJSONToleratesReasoningPrefix(t *testing.T) {
	out, err := parseConsolidationJSON("<think>先想想 {draft}</think>\n```json\n{\"add_facts\":[{\"scope\":\"project\",\"content\":\"x\"}],\"used_fact_ids\":[\"mem_a\"]}\n```")
	if err != nil || len(out.AddFacts) != 1 || len(out.UsedFactIDs) != 1 {
		t.Fatalf("unexpected parse result %+v err=%v", out, err)
	}
}
