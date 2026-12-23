// Package mikrotik ports RouterOS command normalization from the Node client.
// Behavior must match modules/mikrotik/client.ts exactly.
package mikrotik

import (
	"fmt"
	"strings"
)

var catastrophic = map[string]struct{}{
	"reboot":               {},
	"shutdown":             {},
	"reset-configuration":  {},
	"reset-configuration/": {},
	"format-drive":         {},
	"format-disk":          {},
	"quit":                 {},
}

var hasVerb = map[string]struct{}{
	"print":           {},
	"get":             {},
	"listen":          {},
	"monitor":         {},
	"monitor-traffic": {},
	"find":            {},
	"ping":            {},
	"ping6":           {},
	"traceroute":      {},
	"bandwidth-test":  {},
	"torch":           {},
	"sniffer":         {},
	"fetch":           {},
	"flood-ping":      {},
}

// ResolveCommand mirrors Node resolveCommand: bare menus get /print.
func ResolveCommand(command string) string {
	cmd := strings.TrimSpace(command)
	if !strings.HasPrefix(cmd, "/") {
		cmd = "/" + cmd
	}
	for strings.Contains(cmd, "//") {
		cmd = strings.ReplaceAll(cmd, "//", "/")
	}
	cmd = strings.TrimRight(cmd, "/")

	parts := strings.Split(cmd, "/")
	leaf := ""
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] != "" {
			leaf = strings.ToLower(parts[i])
			break
		}
	}
	if _, ok := hasVerb[leaf]; ok {
		return cmd
	}
	return cmd + "/print"
}

// NormalizeWords mirrors Node normalizeWords + catastrophic check.
func NormalizeWords(command string, args []string) ([]string, error) {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return nil, fmt.Errorf("command is required")
	}
	if !strings.HasPrefix(cmd, "/") {
		cmd = "/" + cmd
	}
	for strings.Contains(cmd, "//") {
		cmd = strings.ReplaceAll(cmd, "//", "/")
	}

	words := []string{cmd}
	for _, a := range args {
		a = strings.TrimSpace(a)
		if a != "" {
			words = append(words, a)
		}
	}

	parts := strings.Split(cmd, "/")
	leaf := ""
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] != "" {
			leaf = strings.ToLower(parts[i])
			break
		}
	}
	if _, ok := catastrophic[leaf]; ok {
		return nil, fmt.Errorf("Refused catastrophic command: %s", cmd)
	}
	if _, ok := catastrophic[strings.ToLower(cmd)]; ok {
		return nil, fmt.Errorf("Refused catastrophic command: %s", cmd)
	}
	return words, nil
}

// PrepareWords applies auto_print then normalize — same pipeline as mikrotikApi.
func PrepareWords(command string, args []string, autoPrint bool) ([]string, error) {
	resolved := strings.TrimSpace(command)
	if autoPrint {
		resolved = ResolveCommand(command)
	}
	return NormalizeWords(resolved, args)
}
