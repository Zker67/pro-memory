package shared

// FindInput can only narrow the scopes chosen by the trusted launcher.
// Native grants, active facts and the opening profile keep their own policies.
type FindInput struct {
	Kind              string `json:"kind,omitempty" jsonschema:"With source=native only. Match the selected native category."`
	Sort              string `json:"sort,omitempty" jsonschema:"With source=native only. updated (default), oldest or title."`
	Days              int    `json:"days,omitempty" jsonschema:"With source=native only. Updated within the past N days."`
	IncludeDuplicates bool   `json:"include_duplicates,omitempty" jsonschema:"Also show inherited or mirrored history copies from enabled sources. Keep this setting for history_context and history_show."`
	Query             string `json:"query" jsonschema:"Words to find. Native documents and active memory use literal matching."`
	Agent             string `json:"agent,omitempty" jsonschema:"Filter history and native sources by client ID. Omits the unlabelled profile and facts."`
	Source            string `json:"source,omitempty" jsonschema:"memory (profile and fact), profile, fact, native or history. Omit for a balanced page."`
	Scope             string `json:"scope,omitempty" jsonschema:"Narrow history and native search to project, realm or all within launch permissions. Facts remain project and global."`
	Limit             int    `json:"limit,omitempty" jsonschema:"Default 8, maximum 20."`
	Offset            int    `json:"offset,omitempty"`
	PromptsOnly       bool   `json:"prompts_only,omitempty" jsonschema:"Only direct user prompts in history."`
	Exact             bool   `json:"exact,omitempty" jsonschema:"Require literal text in history too."`
}

type FindPage struct {
	DiscoveryIncomplete bool        `json:"discovery_incomplete,omitempty"`
	CodexStatus         string      `json:"codex_status,omitempty"`
	GrokStatus          string      `json:"grok_status,omitempty"`
	NativeGaps          []NativeGap `json:"native_gaps,omitempty"`
	Items               []FindHit   `json:"items"`
	NextOffset          int         `json:"next_offset,omitempty"`
	Unavailable         []string    `json:"unavailable,omitempty"`
	Scope               string      `json:"scope"`
}

// A hit is a short navigable excerpt, not an authority to access the source.
type FindHit struct {
	HasMemory    bool   `json:"has_memory,omitempty"`
	MemoryOffset int    `json:"memory_offset,omitempty"`
	Reference    string `json:"reference,omitempty"`
	Source       string `json:"source"`
	Title        string `json:"title"`
	Snippet      string `json:"snippet,omitempty"`
	Agent        string `json:"agent,omitempty"`
	ProjectKey   string `json:"project_key,omitempty"`
	Kind         string `json:"kind,omitempty"`
	ID           string `json:"id,omitempty"`
	Version      string `json:"version,omitempty"`
	Grant        string `json:"grant,omitempty"`
	Ref          string `json:"ref,omitempty"`
	Session      string `json:"session,omitempty"`
	MessageID    int64  `json:"message_id,omitempty"`
	UpdatedAt    int64  `json:"updated_at,omitempty"`
	CharOffset   int    `json:"char_offset,omitempty"`
	Relaxed      bool   `json:"relaxed,omitempty"`
}

type TraceInput struct {
	ID        string `json:"id,omitempty" jsonschema:"An active fact ID. Omit when looking up facts from a session."`
	Session   string `json:"session,omitempty" jsonschema:"An exact h1_ history reference in the current project. Mutually exclusive with id."`
	MessageID int64  `json:"message_id,omitempty" jsonschema:"Optionally restrict session lookup to this message."`
	Limit     int    `json:"limit,omitempty" jsonschema:"Default 5, maximum 20."`
	Offset    int    `json:"offset,omitempty"`
}
type TracePage struct {
	Items       []TraceHit `json:"items"`
	NextOffset  int        `json:"next_offset,omitempty"`
	Unavailable int        `json:"unavailable,omitempty"`
}
type TraceHit struct {
	CharOffset int    `json:"char_offset,omitempty"`
	Version    string `json:"version,omitempty"`
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Agent      string `json:"agent"`
	Session    string `json:"session,omitempty"`
	MessageID  int64  `json:"message_id,omitempty"`
	Grant      string `json:"grant,omitempty"`
	Ref        string `json:"ref,omitempty"`
	Snippet    string `json:"snippet,omitempty"`
}
