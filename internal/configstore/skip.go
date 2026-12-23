package configstore

import "log/slog"

// SkipWarn logs a bad YAML path and is the standard signal to continue loading
// other instance files in the same module directory.
func SkipWarn(module, path string, err error) {
	slog.Warn("skipping invalid module config", "module", module, "path", path, "err", err)
}

// DuplicateIDWarn logs when a later file reuses an instance id (first wins).
func DuplicateIDWarn(module, id, keptPath, skippedPath string) {
	slog.Warn("duplicate instance id; keeping first",
		"module", module, "id", id, "kept", keptPath, "skipped", skippedPath)
}
