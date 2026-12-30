// Package shared provides project-bound access to effective facts, explicitly
// granted native memory, and the local review workflow. It does not run a model.
package shared

import (
	"github.com/Zker67/pro-memory/internal/nativememory"
	"github.com/Zker67/pro-memory/internal/store"
)

type SearchInput struct {
	Scope  string `json:"scope,omitempty" jsonschema:"global or project. Omit to search both."`
	Query  string `json:"query,omitempty" jsonschema:"Literal text to find in active facts."`
	ID     string `json:"id,omitempty" jsonschema:"Exact fact ID, optionally restricted by scope."`
	Limit  int    `json:"limit,omitempty" jsonschema:"1 to 50, default 10."`
	Offset int    `json:"offset,omitempty"`
}
type Entry struct {
	ID         string `json:"id"`
	Version    string `json:"version"`
	Scope      string `json:"scope"`
	ProjectKey string `json:"project_key,omitempty"`
	Category   string `json:"category"`
	Content    string `json:"content"`
	Origin     string `json:"origin"`
	UpdatedAt  int64  `json:"updated_at"`
}
type FactPage struct {
	Items      []Entry `json:"items"`
	Total      int     `json:"total"`
	NextOffset int     `json:"next_offset,omitempty"`
}
type Grant = nativememory.Grant
type NativeItem = nativememory.Item
type NativeGap = nativememory.Gap
type NativePage = nativememory.Page
type NativeDetail = nativememory.Detail
type Settings struct {
	DiscoveryIncomplete bool    `json:"discovery_incomplete,omitempty"`
	CodexStatus         string  `json:"codex_status,omitempty"`
	GrokStatus          string  `json:"grok_status,omitempty"`
	Enabled             bool    `json:"enabled"`
	Grants              []Grant `json:"grants"`
	Disconnected        []Grant `json:"disconnected,omitempty"`
	Hidden              []Grant `json:"hidden,omitempty"`
}
type SourceInput struct {
	Agent string `json:"agent,omitempty" jsonschema:"Client ID. Specify it to include shared instructions under that client's source ID."`
	Scope string `json:"scope,omitempty" jsonschema:"Narrow the native library to project, realm or all within the launch scope."`
}
type Source struct {
	Automatic  bool   `json:"automatic,omitempty"`
	Writable   bool   `json:"writable,omitempty"`
	ID         string `json:"id"`
	Agent      string `json:"agent"`
	ProjectKey string `json:"project_key,omitempty"`
}
type SourcePage struct {
	DiscoveryIncomplete bool     `json:"discovery_incomplete,omitempty"`
	CodexStatus         string   `json:"codex_status,omitempty"`
	GrokStatus          string   `json:"grok_status,omitempty"`
	Items               []Source `json:"items"`
}
type NativeInput struct {
	AnchorRef  string `json:"-"` // Desktop jump into the filtered, visible result set.
	Revision   string `json:"revision,omitempty" jsonschema:"Optional result revision from the same native list and scan batch. Omit on a fresh query or next scan batch."`
	Kind       string `json:"kind,omitempty" jsonschema:"Filter memory, summary, instruction or document. Mixed threads appear in both applicable categories."`
	Sort       string `json:"sort,omitempty" jsonschema:"updated (newest first), oldest or title."`
	Days       int    `json:"days,omitempty" jsonschema:"Only records updated in the past N days. Omit for all dates."`
	Scope      string `json:"scope,omitempty" jsonschema:"May narrow the launch scope to project, realm or all."`
	ScanOffset int    `json:"scan_offset,omitempty" jsonschema:"Only for one grant. After paging the current scan window, resume at next_scan_offset and reset offset."`
	Agent      string `json:"agent,omitempty" jsonschema:"Restrict to one client ID."`
	Grant      string `json:"grant,omitempty" jsonschema:"One source ID from memory_sources. Omit to search automatically recognized and custom sources."`
	Query      string `json:"query,omitempty"`
	Limit      int    `json:"limit,omitempty" jsonschema:"1 to 50, default 10."`
	Offset     int    `json:"offset,omitempty"`
}
type ReadInput struct {
	Scope      string `json:"scope,omitempty" jsonschema:"May narrow the launch scope to project, realm or all."`
	Grant      string `json:"grant"`
	Ref        string `json:"ref"`
	CharOffset int    `json:"char_offset,omitempty"`
	Chars      int    `json:"chars,omitempty" jsonschema:"1 to 4096, default 1000."`
}

type SuggestInput struct {
	Scope         string `json:"scope,omitempty" jsonschema:"project by default. Global preferences require a verified user prompt."`
	Category      string `json:"category,omitempty"`
	Content       string `json:"content"`
	TargetID      string `json:"target_id,omitempty" jsonschema:"Exact same-scope fact ID to correct. Omit for a new entry or project exception."`
	TargetVersion string `json:"target_version,omitempty" jsonschema:"The version from memory_search, required for a correction."`
	Agent         string `json:"agent,omitempty" jsonschema:"Client label for self-reported project evidence."`
	Evidence      string `json:"evidence,omitempty" jsonschema:"Unverified project evidence only, up to 1000 characters. Omit when citing history or native memory."`
	NativeGrant   string `json:"native_grant,omitempty"`
	NativeRef     string `json:"native_ref,omitempty"`
	Session       string `json:"session,omitempty" jsonschema:"Use the precise h1_ reference together with message_id."`
	MessageID     int64  `json:"message_id,omitempty"`
}
type Receipt struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}
type Proposal = store.SharedProposal
type ProposalPage struct {
	Items      []Proposal `json:"items"`
	Total      int        `json:"total"`
	NextOffset int        `json:"next_offset,omitempty"`
}
