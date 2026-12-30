// Package history provides the same bounded, read-only conversation access
// to the CLI and local MCP clients. It never scans a client or invokes a model.
package history

// Filter can narrow a server's configured scope, never broaden it.
type Filter struct {
	Scope   string `json:"scope,omitempty" jsonschema:"Optional narrower scope: project, realm, or all. Defaults to server scope."`
	Agent   string `json:"agent,omitempty" jsonschema:"Optional client ID such as codex or claude. Omit for all authorized clients."`
	Project string `json:"project,omitempty" jsonschema:"Optional exact project key from an earlier result. Only narrows scope."`
}

type ListInput struct {
	Filter
	IncludeDuplicates bool   `json:"include_duplicates,omitempty" jsonschema:"Include authorized fallback copies and, on search, inherited hits. Repeat this option when reading a copy."`
	MetadataOnly      bool   `json:"metadata_only,omitempty" jsonschema:"Suppress fallback titles derived from message bodies and all search excerpts. Keep native titles and result references."`
	Since             string `json:"since,omitempty" jsonschema:"Only sessions active since 30m, 24h, 7d, 2w, a local date (YYYY-MM-DD) or RFC3339 timestamp."`
	Starred           bool   `json:"starred,omitempty" jsonschema:"Only sessions starred in the workbench."`
	Archive           string `json:"archive,omitempty" jsonschema:"active or archived. Omit for both."`
	Offset            int    `json:"offset,omitempty" jsonschema:"Zero-based page offset."`
	Limit             int    `json:"limit,omitempty" jsonschema:"Items per page. Default 5, maximum 50."`
}

type SearchInput struct {
	ListInput
	Session     string    `json:"session,omitempty" jsonschema:"Pass one exact search result reference to page only the matching turns in that conversation. Limit and offset then count matches."`
	Query       string    `json:"query" jsonschema:"Words or literal phrase to find in session titles and messages."`
	Exact       bool      `json:"exact,omitempty" jsonschema:"Require one continuous literal substring."`
	On          LocalDate `json:"on,omitempty" jsonschema:"Match only messages on one local calendar date (YYYY-MM-DD). Excludes title-only hits. Cannot combine with since."`
	Role        string    `json:"role,omitempty" jsonschema:"Search only user or assistant messages. Omit to search both roles and titles."`
	PromptsOnly bool      `json:"prompts_only,omitempty" jsonschema:"Search only your own prompts. Excludes titles, assistant replies, delegated tasks and inherited or forwarded messages. Role must be omitted or user."`
}

// ReadBudget limits transcript bodies, independently of pagination.
type ReadBudget struct {
	MaxChars     int `json:"max_chars,omitempty" jsonschema:"Total message body characters on this page. Default 2000, range 200 to 8192."`
	MessageChars int `json:"message_chars,omitempty" jsonschema:"Characters per message. Default 1000, range 100 to 4096."`
}

type ShowInput struct {
	Filter
	ReadBudget
	IncludeDuplicates bool   `json:"include_duplicates,omitempty" jsonschema:"Allow an authorized fallback copy returned with include_duplicates. Use its exact session reference."`
	Session           string `json:"session" jsonschema:"Session reference from search or list, or an unambiguous native session ID."`
	Offset            int    `json:"offset,omitempty" jsonschema:"Zero-based message offset in chronological order."`
	Limit             int    `json:"limit,omitempty" jsonschema:"Messages per page. Default 4, maximum 50."`
	PromptsOnly       bool   `json:"prompts_only,omitempty" jsonschema:"Page only your own prompts. Offset and limit count direct user messages, excluding delegated tasks and inherited or forwarded messages."`
}

type ContextInput struct {
	Filter
	ReadBudget
	IncludeDuplicates bool   `json:"include_duplicates,omitempty" jsonschema:"Allow a message in an authorized fallback copy returned with include_duplicates."`
	MessageID         int64  `json:"message_id" jsonschema:"Local message ID from a hit or transcript."`
	Session           string `json:"session,omitempty" jsonschema:"Session reference to verify, preferably supplied with the message ID."`
	Before            *int   `json:"before,omitempty" jsonschema:"Messages before the hit (0 to 12, default 0)."`
	After             *int   `json:"after,omitempty" jsonschema:"Messages after the hit (0 to 12, default 0)."`
	CharOffset        int    `json:"char_offset,omitempty" jsonschema:"Use char_offset from search or next_char to resume a long message."`
}

type Session struct {
	Ref        string `json:"session"`
	Agent      string `json:"agent"`
	Project    string `json:"project"`
	Reference  string `json:"reference"`
	Title      string `json:"title"`
	Count      int    `json:"message_count"`
	FirstTS    int64  `json:"first_ts"`
	LastTS     int64  `json:"last_ts"`
	Archived   bool   `json:"archived,omitempty"`
	Incomplete bool   `json:"incomplete,omitempty"`
}

type Hit struct {
	Session
	Snippet      string `json:"snippet,omitempty"`
	MessageID    int64  `json:"message_id,omitempty"`
	CharOffset   int    `json:"char_offset,omitempty"`
	MessageCount int    `json:"matching_messages,omitempty"`
	TitleMatch   bool   `json:"title_match,omitempty"`
	MatchRole    string `json:"match_role,omitempty"`
	Collapsed    int    `json:"collapsed,omitempty"`
	RelatedID    int64  `json:"related_message_id,omitempty"`
	Relaxed      bool   `json:"relaxed,omitempty"`
}

type Excerpt struct {
	MessageID  int64  `json:"message_id"`
	CharOffset int    `json:"char_offset,omitempty"`
	Snippet    string `json:"snippet"`
	MatchRole  string `json:"match_role,omitempty"`
	RelatedID  int64  `json:"related_message_id,omitempty"`
	Relaxed    bool   `json:"relaxed,omitempty"`
}

type Results struct {
	Conversation *Session  `json:"conversation,omitempty"`
	Matches      []Excerpt `json:"matches,omitempty"`
	Scope        string    `json:"scope"`
	Total        int       `json:"total"`
	Offset       int       `json:"offset"`
	NextOffset   int       `json:"next_offset,omitempty"`
	Hint         string    `json:"hint,omitempty"`
	Sessions     []Hit     `json:"sessions"`
}

type Message struct {
	MessageID  int64  `json:"message_id"`
	Role       string `json:"role"`
	TS         int64  `json:"ts"`
	Body       string `json:"body"`
	Target     bool   `json:"target,omitempty"`
	CharOffset int    `json:"char_offset,omitempty"`
	NextChar   int    `json:"next_char,omitempty"`
}

type Page struct {
	Session
	Scope       string    `json:"scope"`
	Offset      int       `json:"offset"`
	NextOffset  int       `json:"next_offset,omitempty"`
	PromptsOnly bool      `json:"prompts_only,omitempty"`
	Messages    []Message `json:"messages"`
}
