// Package cpanelclient provides shared helpers for the cpanel (UAPI) and whm (WHM API 1) modules:
// Authorization headers, form encoding, URL normalization, and logical error extraction from HTTP 200 envelopes.
package cpanelclient

import (
	"fmt"
	"net/url"
	"strings"
)

// NormalizeBase validates an http(s) origin and strips any trailing slash or API prefix (/execute, /json-api).
func NormalizeBase(raw, stripSuffix string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("baseUrl is required")
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("baseUrl must be an http(s) URL")
	}
	p := strings.TrimRight(u.Path, "/")
	if stripSuffix != "" {
		p = strings.TrimSuffix(p, stripSuffix)
	}
	return u.Scheme + "://" + u.Host + p, nil
}

// CleanPath strips a redundant prefix and rejects traversal or inline query strings.
func CleanPath(raw, prefix string) (string, error) {
	p := strings.TrimSpace(raw)
	p = strings.TrimPrefix(p, prefix)
	p = strings.TrimLeft(p, "/")
	if p == "" {
		return "", fmt.Errorf("path is required")
	}
	if strings.Contains(p, "..") || strings.ContainsAny(p, "?#") {
		return "", fmt.Errorf("path must be a plain route (put query params in query)")
	}
	return p, nil
}

// UAPIAuth returns the Authorization header value for cPanel UAPI tokens.
func UAPIAuth(user, token string) string {
	return "cpanel " + user + ":" + token
}

// WHMTokenAuth returns the Authorization header value for WHM API tokens.
func WHMTokenAuth(user, token string) string {
	return "whm " + user + ":" + token
}

// WHMHashAuth returns the Authorization header value for legacy WHM Remote Access Keys
// (stripping CR/LF that WHM embeds in the hash block).
func WHMHashAuth(user, hash string) string {
	clean := strings.NewReplacer("\r", "", "\n", "", " ", "").Replace(hash)
	return "WHM " + user + ":" + clean
}

// EncodeForm encodes a JSON object as application/x-www-form-urlencoded for upstream.Request.EncodeBody.
func EncodeForm(body any) (string, []byte, error) {
	m, ok := body.(map[string]any)
	if !ok {
		return "", nil, fmt.Errorf("body must be a JSON object")
	}
	v := url.Values{}
	for k, val := range m {
		switch t := val.(type) {
		case []any:
			for _, item := range t {
				v.Add(k, scalar(item))
			}
		default:
			v.Set(k, scalar(t))
		}
	}
	return "application/x-www-form-urlencoded", []byte(v.Encode()), nil
}

func scalar(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		if t {
			return "1"
		}
		return "0"
	case float64:
		if t == float64(int64(t)) {
			return fmt.Sprintf("%d", int64(t))
		}
		return fmt.Sprintf("%v", t)
	default:
		return fmt.Sprint(t)
	}
}

// CheckUAPIError inspects a decoded UAPI JSON envelope for logical failure (status == 0).
func CheckUAPIError(data any) error {
	m, ok := data.(map[string]any)
	if !ok {
		return nil
	}
	// UAPI may wrap in {"result": {"status": 0, "errors": [...]}} or top-level {"status": 0, "errors": [...]}.
	if inner, ok := m["result"].(map[string]any); ok {
		m = inner
	}
	st, hasStatus := m["status"].(float64)
	if !hasStatus || st != 0 {
		return nil
	}
	if errs, ok := m["errors"].([]any); ok && len(errs) > 0 {
		parts := make([]string, 0, len(errs))
		for _, e := range errs {
			parts = append(parts, fmt.Sprint(e))
		}
		return fmt.Errorf("UAPI error: %s", strings.Join(parts, "; "))
	}
	return fmt.Errorf("UAPI call failed (status=0)")
}

// CheckWHMError inspects a decoded WHM API 1 JSON envelope for logical failure (metadata.result == 0).
func CheckWHMError(data any) error {
	m, ok := data.(map[string]any)
	if !ok {
		return nil
	}
	meta, ok := m["metadata"].(map[string]any)
	if !ok {
		return nil
	}
	res, hasRes := meta["result"].(float64)
	if !hasRes || res != 0 {
		return nil
	}
	reason, _ := meta["reason"].(string)
	if reason == "" {
		reason = "WHM API call failed (result=0)"
	}
	return fmt.Errorf("WHM error: %s", reason)
}
