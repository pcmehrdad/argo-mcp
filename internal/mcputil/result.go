package mcputil

import (
	"fmt"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/pcmehrdad/argo-mcp/internal/audit"
	"github.com/pcmehrdad/argo-mcp/internal/jsonx"
)

func TextOK(tool string, args any, payload any) *mcp.CallToolResult {
	audit.Write(audit.Event{At: time.Now().UTC().Format(time.RFC3339Nano), Tool: tool, OK: true, Args: args})
	return mcp.NewToolResultText(jsonx.MustPretty(payload))
}

func TextErr(tool string, args any, err error) *mcp.CallToolResult {
	msg := "error"
	if err != nil {
		msg = err.Error()
	}
	audit.Write(audit.Event{At: time.Now().UTC().Format(time.RFC3339Nano), Tool: tool, OK: false, Args: args, Error: msg})
	return mcp.NewToolResultError(msg)
}

func ArgString(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	default:
		return ""
	}
}

func ArgBool(args map[string]any, key string, def bool) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	b, ok := v.(bool)
	if !ok {
		return def
	}
	return b
}

func ArgInt(args map[string]any, key string, def int) int {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	default:
		return def
	}
}

func ArgMap(args map[string]any, key string) map[string]any {
	v, ok := args[key]
	if !ok || v == nil {
		return nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	return m
}

func ArgStringSlice(args map[string]any, key string) []string {
	v, ok := args[key]
	if !ok || v == nil {
		return nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// ArgAnySlice returns a JSON array argument as []any (bound as SQL/driver parameters).
func ArgAnySlice(args map[string]any, key string) ([]any, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return nil, nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("argument %q must be an array", key)
	}
	return arr, nil
}
