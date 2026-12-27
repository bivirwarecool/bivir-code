// Package llm contains bivir code's provider-agnostic chat types and the
// streaming clients for each supported API dialect.
package llm

import "context"

// ToolCall is a normalized tool invocation requested by the model.
type ToolCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Args string `json:"args"` // raw JSON object
}

// Attachment is a file or image attached by the user to a message. Text files
// keep their extracted text inline; images carry the raw base64 bytes only on
// the request copy that is sent to a provider (Data is empty in storage).
type Attachment struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	MIME string `json:"mime"`
	Size int64  `json:"size"`
	Kind string `json:"kind"`            // image | text
	Text string `json:"text,omitempty"`  // extracted text for text-like files (bounded)
	Data string `json:"data,omitempty"`  // base64 image bytes, request-time only
}

// Msg is one entry of the normalized conversation transcript.
type Msg struct {
	ID          string         `json:"id,omitempty"`
	Role        string         `json:"role"` // user | assistant | tool
	Content     string         `json:"content"`
	Reasoning   string         `json:"reasoning,omitempty"`
	ToolCalls   []ToolCall     `json:"tool_calls,omitempty"`
	ToolCallID  string         `json:"tool_call_id,omitempty"`
	ToolName    string         `json:"tool_name,omitempty"`
	Attachments []Attachment   `json:"attachments,omitempty"`
	Meta        map[string]any `json:"meta,omitempty"`
	Error       string         `json:"error,omitempty"`
	CreatedAt   int64          `json:"created_at,omitempty"`
	DurationMs  int64          `json:"duration_ms,omitempty"`
	Usage       *Usage         `json:"usage,omitempty"`
}

// Images returns the image attachments that carry base64 payload data.
func (m Msg) Images() []Attachment {
	var out []Attachment
	for _, a := range m.Attachments {
		if a.Kind == "image" && a.Data != "" {
			out = append(out, a)
		}
	}
	return out
}

// ImageDataURL returns the attachment as a data: URL usable by OpenAI-style
// image_url content parts.
func (a Attachment) ImageDataURL() string {
	mime := a.MIME
	if mime == "" {
		mime = "image/png"
	}
	return "data:" + mime + ";base64," + a.Data
}

// ToolDef describes a tool the model may call.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// Usage counts tokens for one request.
type Usage struct {
	Input  int `json:"input"`
	Output int `json:"output"`
	Cached int `json:"cached,omitempty"` // prompt tokens served from provider cache (subset of Input)
}

// Request is a single streaming completion request.
type Request struct {
	Model       string
	System      string
	Messages    []Msg
	Tools       []ToolDef
	Temperature *float64
	MaxTokens   int
}

// Event is an incremental stream update.
type Event struct {
	Type string // text | reasoning | tool_hint
	Text string
	Name string
}

// Turn is the fully assembled assistant reply.
type Turn struct {
	Text      string
	Reasoning string
	ToolCalls []ToolCall
	Usage     Usage
	Stop      string
}

// Provider is implemented by every API dialect.
type Provider interface {
	Stream(ctx context.Context, req Request, emit func(Event)) (Turn, error)
	Models(ctx context.Context) ([]string, error)
}

// Options configures a provider instance.
type Options struct {
	BaseURL string
	APIKey  string
	Name    string
}

// IsReadOnlyTool reports whether a tool never modifies the workspace.
func IsReadOnlyTool(name string) bool {
	switch name {
	case "read_file", "list_dir", "glob", "grep", "web_fetch", "skill":
		return true
	}
	return false
}

// KnownToolNames lists every tool bivir implements.
func KnownToolNames() []string {
	return []string{"read_file", "write_file", "edit_file", "list_dir", "glob", "grep", "bash", "web_fetch", "skill"}
}
