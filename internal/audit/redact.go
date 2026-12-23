package audit

import (
	"regexp"
	"strings"
)

var (
	sensitiveKey = regexp.MustCompile(`(?i)(password|passwd|secret|token|api[_-]?key|authorization|private[_-]?key|credential)`)
	// RouterOS / query-style: password=foo, =secret=bar, token: xxx
	sensitiveAssign = regexp.MustCompile(`(?i)((?:^|[=\s,;])(?:password|passwd|secret|token|api[_-]?key|authorization|private[_-]?key)\s*[=:])\s*\S+`)
)

const redacted = "[REDACTED]"

// RedactArgs returns a deep-ish copy of args safe for audit persistence.
// Map keys matching password|secret|token|key… are scrubbed; string values
// (e.g. MikroTik API words) have assignment-style secrets scrubbed in place.
func RedactArgs(args any) any {
	if args == nil {
		return nil
	}
	return redactValue(args)
}

func redactValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if sensitiveKey.MatchString(k) {
				out[k] = redacted
				continue
			}
			out[k] = redactValue(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = redactValue(item)
		}
		return out
	case []string:
		out := make([]string, len(t))
		for i, s := range t {
			out[i] = redactString(s)
		}
		return out
	case string:
		return redactString(t)
	default:
		return v
	}
}

func redactString(s string) string {
	if s == "" {
		return s
	}
	if sensitiveAssign.MatchString(s) {
		return sensitiveAssign.ReplaceAllStringFunc(s, func(m string) string {
			// Keep the key/prefix, replace only the value portion.
			idx := strings.LastIndexAny(m, "=:")
			if idx < 0 {
				return redacted
			}
			return m[:idx+1] + redacted
		})
	}
	return s
}
