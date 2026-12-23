package env

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config is process env for the gateway. AuthToken is mandatory.
type Config struct {
	Host      string
	Port      int
	AuthToken string
	ConfigDir string
	LogDir    string
	// AllowedHosts is the extra Host-header allowlist for the MCP endpoint
	// (MCP_ALLOWED_HOSTS, comma separated), e.g. "mcp.example.com" behind a proxy.
	AllowedHosts []string
}

func Load() (Config, error) {
	token := strings.TrimSpace(os.Getenv("MCP_AUTH_TOKEN"))
	if token == "" {
		return Config{}, fmt.Errorf("MCP_AUTH_TOKEN is required — refusing to start without authentication")
	}
	if WeakAuthToken(token) {
		return Config{}, fmt.Errorf("MCP_AUTH_TOKEN is a placeholder or shorter than 24 characters — generate one with `openssl rand -hex 32`")
	}

	host := strings.TrimSpace(os.Getenv("MCP_HOST"))
	if host == "" {
		host = "0.0.0.0"
	}

	port := 3100
	if raw := strings.TrimSpace(os.Getenv("MCP_PORT")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 65535 {
			return Config{}, fmt.Errorf("invalid MCP_PORT: %q", raw)
		}
		port = n
	}

	configDir := strings.TrimSpace(os.Getenv("MCP_CONFIG_DIR"))
	if configDir == "" {
		configDir = "configs/mcp"
	}

	logDir := strings.TrimSpace(os.Getenv("MCP_LOG_DIR"))
	if logDir == "" {
		logDir = "logs/mcp"
	}

	var allowedHosts []string
	for _, h := range strings.Split(os.Getenv("MCP_ALLOWED_HOSTS"), ",") {
		if h = strings.TrimSpace(h); h != "" {
			allowedHosts = append(allowedHosts, h)
		}
	}

	return Config{
		Host:         host,
		Port:         port,
		AuthToken:    token,
		ConfigDir:    configDir,
		LogDir:       logDir,
		AllowedHosts: allowedHosts,
	}, nil
}

func (c Config) Addr() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

// WeakAuthToken reports placeholder / short tokens that must never serve a
// network-facing deploy. Load refuses to start when this is true.
func WeakAuthToken(token string) bool {
	t := strings.TrimSpace(token)
	if len(t) < 24 {
		return true
	}
	switch strings.ToLower(t) {
	case "change-me-mcp-token", "change-me", "changeme", "secret", "password",
		"example", "test", "token", "mcp-token", "your-token":
		return true
	default:
		return false
	}
}
