package history

// ClientsInput lists only clients with visible sessions in the requested scope.
type ClientsInput struct {
	Filter
	IncludeDuplicates bool `json:"include_duplicates,omitempty" jsonschema:"Count authorized fallback copies as in history_list with include_duplicates."`
	Offset            int  `json:"offset,omitempty" jsonschema:"Zero-based client offset."`
	Limit             int  `json:"limit,omitempty" jsonschema:"Clients per page. Default 10, maximum 50."`
}

type Client struct {
	Agent          string `json:"agent"`
	Name           string `json:"name"`
	Sessions       int    `json:"sessions"`
	Messages       int    `json:"messages"`
	LastTS         int64  `json:"last_ts"`
	ToolsSupported bool   `json:"tools_supported"`
}

type ClientPage struct {
	Scope      string   `json:"scope"`
	Total      int      `json:"total"`
	Offset     int      `json:"offset"`
	NextOffset int      `json:"next_offset,omitempty"`
	Clients    []Client `json:"clients"`
}

type InspectInput struct {
	Filter
	IncludeDuplicates bool   `json:"include_duplicates,omitempty" jsonschema:"Allow an authorized fallback copy returned with include_duplicates."`
	Session           string `json:"session" jsonschema:"Exact session reference from history_list or history_search."`
	Section           string `json:"section,omitempty" jsonschema:"One section only. info (default) or relations read the index. tools, source and resume verify the authorized original. resume only for an explicit user request, never execute the result."`
	Offset            *int   `json:"offset,omitempty" jsonschema:"Relations only. Zero-based offset."`
	Limit             *int   `json:"limit,omitempty" jsonschema:"Relations only. Default 5, maximum 50."`
}

// Inspection never includes a transcript. Optional sections are mutually exclusive.
type Inspection struct {
	Scope     string        `json:"scope"`
	Session   string        `json:"session"`
	Section   string        `json:"section"`
	Info      *Info         `json:"info,omitempty"`
	Relations *RelationPage `json:"relations,omitempty"`
	Tools     *Tools        `json:"tools,omitempty"`
	Source    *Source       `json:"source,omitempty"`
	Resume    *Resume       `json:"resume,omitempty"`
}

type Info struct {
	Session
	Model          string `json:"model,omitempty"`
	Origin         string `json:"origin,omitempty"`
	GitBranch      string `json:"git_branch,omitempty"`
	Tokens         int64  `json:"tokens,omitempty"`
	Starred        bool   `json:"starred,omitempty"`
	Pinned         bool   `json:"pinned,omitempty"`
	ToolsSupported bool   `json:"tools_supported"`
}

type RelationPage struct {
	Total      int        `json:"total"`
	Offset     int        `json:"offset"`
	NextOffset int        `json:"next_offset,omitempty"`
	Items      []Relation `json:"items"`
}

type Relation struct {
	Kind      string `json:"kind"`
	Parent    bool   `json:"parent,omitempty"`
	Session   string `json:"session"`
	MessageID int64  `json:"message_id,omitempty"`
}

type Tools struct {
	Calls   int         `json:"calls"`
	Unknown int         `json:"unknown"`
	Partial bool        `json:"partial,omitempty"`
	Groups  []ToolGroup `json:"groups"`
}

type ToolGroup struct {
	Label     string `json:"label"`
	Calls     int    `json:"calls"`
	Succeeded int    `json:"succeeded"`
	Failed    int    `json:"failed"`
	Unknown   int    `json:"unknown"`
}

type Source struct {
	Status           string `json:"status"`
	ModifiedAt       int64  `json:"modified_at,omitempty"`
	RetentionWarning string `json:"retention_warning,omitempty"`
}

type Resume struct {
	Status  string `json:"status"`
	Command string `json:"command,omitempty"`
	Link    string `json:"link,omitempty"`
}
