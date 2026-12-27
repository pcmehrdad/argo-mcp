// Package contract pins the public MCP surface that clients depend on.
// Tool names and JSON envelopes are a compatibility promise: changing them
// breaks existing clients, so additive changes only.
package contract

// ExpectedToolNames is the exact tools/list catalog the gateway must expose.
// Order is registration order: gateway tools first, then each module.
var ExpectedToolNames = []string{
	"ping",
	"list_modules",
	"list_instances",
	"mikrotik_api",
	"cloudflare_api",
	"arvan_api",
	"gitlab_api",
	"gitea_api",
	"hetzner_api",
	"hetzner_robot_api",
	"proxmox_api",
	"oracle_api",
	"30nama_search",
	"30nama_title",
	"30nama_downloads",
	"30nama_api",
	"kubernetes_api",
	"talos_api",
	"netbird_api",
	"vlogs_query",
	"vlogs_api",
	"mcp_list_tools",
	"mcp_call",
	"freepbx_gql",
	"freepbx_schema",
	"freepbx_reload",
	"freepbx_rest",
	"npm_api",
	"tailscale_api",
	"headscale_api",
	"cpanel_api",
	"whm_api",
	"pgsql_query",
	"mysql_query",
	"mongo_query",
	"sqlserver_query",
	"kuma_status",
	"kuma_api",
	"kuma_socket",
	"s3_ls_buckets",
	"s3_usage",
	"s3_api",
	"s3_aws_ls_buckets",
	"s3_aws_api",
	"minio_api",
	"pihole_api",
	"rabbitmq_api",
	"amqp_inspect",
	"amqp_get",
	"amqp_publish",
}

// HealthBody is GET /health JSON.
type HealthBody struct {
	Status  string `json:"status"`
	Service string `json:"service"`
	Version string `json:"version"`
	MCP     string `json:"mcp"`
}

const (
	HealthStatus  = "ok"
	HealthService = "argo-mcp"
	HealthMCPPath = "/mcp"
)

// PingResult is the JSON inside ping tool text content.
type PingResult struct {
	Status  string  `json:"status"`
	Service string  `json:"service"`
	Echo    *string `json:"echo"`
	TS      string  `json:"ts"`
}

// ListModulesResult is the JSON inside list_modules text content.
type ListModulesResult struct {
	Modules []ModuleInfo `json:"modules"`
}

type ModuleInfo struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Description string `json:"description"`
	Instances   any    `json:"instances,omitempty"`
}

// ActiveModuleIDs must stay present with status "active".
var ActiveModuleIDs = []string{
	"mikrotik",
	"cloudflare",
	"arvan",
	"gitlab",
	"gitea",
	"hetzner",
	"hetzner-robot",
	"proxmox",
	"oracle",
	"30nama",
	"kubernetes",
	"talos",
	"netbird",
	"vlogs",
	"mcp",
	"freepbx",
	"npm",
	"tailscale",
	"headscale",
	"cpanel",
	"whm",
	"pgsql",
	"mysql",
	"mongo",
	"sqlserver",
	"kuma",
	"s3",
	"s3-aws",
	"minio",
	"pihole",
	"rabbitmq",
	"amqp",
}

// REST tool success envelopes (generic *_api tools).
type RestAPIResult struct {
	InstanceID string `json:"instance_id"`
	Method     string `json:"method"`
	URL        string `json:"url"`
	Status     int    `json:"status"`
	Data       any    `json:"data"`
}

// MikroTikAPIResult is mikrotik_api success JSON.
type MikroTikAPIResult struct {
	InstanceID string           `json:"instance_id"`
	Words      []string         `json:"words"`
	Count      int              `json:"count"`
	Truncated  bool             `json:"truncated"`
	Rows       []map[string]any `json:"rows"`
}

// ToolTextContent is the MCP content item shape used everywhere today.
type ToolTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Env / compose contract (must remain compatible with existing .env + volumes).
const (
	DefaultHost      = "0.0.0.0"
	DefaultPort      = 3100
	DefaultConfigDir = "/etc/mcp"
	DefaultLogDir    = "/var/log/mcp"
	EnvHost          = "MCP_HOST"
	EnvPort          = "MCP_PORT"
	EnvAuthToken     = "MCP_AUTH_TOKEN"
	EnvConfigDir     = "MCP_CONFIG_DIR"
	EnvLogDir        = "MCP_LOG_DIR"
	AuditFileName    = "audit.jsonl"
	MCPPath          = "/mcp"
	HealthPath       = "/health"
)
