package configstore

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ListYAML returns sorted non-example *.yaml paths under dir.
func ListYAML(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".example.yaml") {
			continue
		}
		names = append(names, filepath.Join(dir, name))
	}
	sort.Strings(names)
	return names, nil
}

// Cache reloads a module's credentials when directory mtime changes (or TTL expires).
type Cache[T any] struct {
	mu      sync.RWMutex
	dir     string
	ttl     time.Duration
	load    func(dir string) ([]T, error)
	items   []T
	loaded  time.Time
	dirMod  time.Time
	lastErr error
}

func NewCache[T any](dir string, ttl time.Duration, load func(string) ([]T, error)) *Cache[T] {
	if ttl <= 0 {
		ttl = 2 * time.Second
	}
	return &Cache[T]{dir: dir, ttl: ttl, load: load}
}

func (c *Cache[T]) All() ([]T, error) {
	c.mu.RLock()
	if time.Since(c.loaded) < c.ttl && c.items != nil && c.lastErr == nil {
		out := copySlice(c.items)
		c.mu.RUnlock()
		return out, nil
	}
	c.mu.RUnlock()

	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.loaded) < c.ttl && c.items != nil && c.lastErr == nil {
		return copySlice(c.items), nil
	}

	mod := dirModTime(c.dir)
	if c.items != nil && !mod.IsZero() && mod.Equal(c.dirMod) && time.Since(c.loaded) < 30*time.Second && c.lastErr == nil {
		c.loaded = time.Now()
		return copySlice(c.items), nil
	}

	items, err := c.load(c.dir)
	c.loaded = time.Now()
	c.dirMod = mod
	c.lastErr = err
	if err != nil {
		return nil, err
	}
	c.items = items
	return copySlice(c.items), nil
}

func copySlice[T any](in []T) []T {
	if in == nil {
		return nil
	}
	out := make([]T, len(in))
	copy(out, in)
	return out
}

func (c *Cache[T]) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loaded = time.Time{}
	c.items = nil
}

func dirModTime(dir string) time.Time {
	st, err := os.Stat(dir)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}
