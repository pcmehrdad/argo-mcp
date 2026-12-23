package jsonx

import "encoding/json"

// Pretty matches Node JSON.stringify(..., null, 2) for tool text payloads.
func Pretty(v any) (string, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func MustPretty(v any) string {
	s, err := Pretty(v)
	if err != nil {
		return `{"error":"marshal failed"}`
	}
	return s
}
