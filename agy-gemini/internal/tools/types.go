package tools

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// ToolSpec describes a single client-side tool declaration.
type ToolSpec struct {
	Group       string         `json:"group,omitempty"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	ReadOnly    bool           `json:"readOnly,omitempty"`
	Destructive bool           `json:"destructive,omitempty"`
	Gate        string         `json:"gate,omitempty"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
}

// ImageBlob represents an inline image or multimodal binary blob returned by a tool.
type ImageBlob struct {
	MimeType string `json:"mime_type"`
	Data     []byte `json:"data"`
	Name     string `json:"name,omitempty"`
}

// ToolResult is the normalized output returned by any ToolHandler.
type ToolResult struct {
	Output  map[string]any `json:"output,omitempty"`
	Images  []ImageBlob    `json:"images,omitempty"`
	Error   string         `json:"error,omitempty"`
	IsError bool           `json:"is_error,omitempty"`
}

// OKResult constructs a successful ToolResult.
func OKResult(output map[string]any, images ...ImageBlob) ToolResult {
	if output == nil {
		output = map[string]any{}
	}
	return ToolResult{
		Output: output,
		Images: images,
	}
}

// ErrorResult constructs a failed ToolResult.
func ErrorResult(msg string) ToolResult {
	return ToolResult{
		Error:   msg,
		IsError: true,
	}
}

// ErrorfResult constructs a formatted failed ToolResult.
func ErrorfResult(format string, args ...any) ToolResult {
	return ErrorResult(fmt.Sprintf(format, args...))
}

// ApprovalRequest describes an interactive user approval request before executing a gated action.
type ApprovalRequest struct {
	ToolName string         `json:"tool_name"`
	Kind     string         `json:"kind,omitempty"`
	Intent   string         `json:"intent,omitempty"`
	Summary  string         `json:"summary,omitempty"`
	Details  map[string]any `json:"details,omitempty"`
}

// ApprovalFunc prompts the host/user for approval. Returning (true, nil) grants approval.
type ApprovalFunc func(ctx context.Context, req ApprovalRequest) (bool, error)

// ExecContext carries per-call execution state shared across all tool packages.
type ExecContext struct {
	ConversationID string
	AgentHome      string
	WorkspaceDir   string
	Folders        *ConnectedFolderStore
	Approve        ApprovalFunc
	TokenProvider  func(ctx context.Context) (string, error)
}

// ToolHandler executes a single tool call.
type ToolHandler func(ctx context.Context, ectx *ExecContext, args map[string]any) ToolResult

// ArgString extracts a string argument with an optional default.
func ArgString(args map[string]any, key, def string) string {
	if args == nil {
		return def
	}
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch s := v.(type) {
	case string:
		return s
	default:
		return fmt.Sprint(s)
	}
}

// ArgBool extracts a boolean argument with an optional default.
func ArgBool(args map[string]any, key string, def bool) bool {
	if args == nil {
		return def
	}
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch b := v.(type) {
	case bool:
		return b
	case string:
		parsed, err := strconv.ParseBool(strings.TrimSpace(b))
		if err == nil {
			return parsed
		}
	}
	return def
}

// ArgInt extracts an integer argument with an optional default.
func ArgInt(args map[string]any, key string, def int) int {
	if args == nil {
		return def
	}
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case int32:
		return int(n)
	case float64:
		return int(n)
	case float32:
		return int(n)
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return parsed
		}
	}
	return def
}

// ArgFloat extracts a float64 argument with an optional default.
func ArgFloat(args map[string]any, key string, def float64) float64 {
	if args == nil {
		return def
	}
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case string:
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
			return parsed
		}
	}
	return def
}

// ArgStringSlice extracts a []string argument.
func ArgStringSlice(args map[string]any, key string) ([]string, bool) {
	if args == nil {
		return nil, false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return nil, false
	}
	switch s := v.(type) {
	case []string:
		cp := make([]string, len(s))
		copy(cp, s)
		return cp, true
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if item == nil {
				continue
			}
			out = append(out, fmt.Sprint(item))
		}
		return out, true
	default:
		return nil, false
	}
}
