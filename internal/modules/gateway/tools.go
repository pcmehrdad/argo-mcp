package gateway

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/pcmehrdad/argo-mcp/internal/contract"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/modules/amqp"
	"github.com/pcmehrdad/argo-mcp/internal/modules/arvan"
	"github.com/pcmehrdad/argo-mcp/internal/modules/cloudflare"
	"github.com/pcmehrdad/argo-mcp/internal/modules/cpanel"
	"github.com/pcmehrdad/argo-mcp/internal/modules/freepbx"
	"github.com/pcmehrdad/argo-mcp/internal/modules/gitea"
	"github.com/pcmehrdad/argo-mcp/internal/modules/gitlab"
	"github.com/pcmehrdad/argo-mcp/internal/modules/headscale"
	"github.com/pcmehrdad/argo-mcp/internal/modules/hetzner"
	"github.com/pcmehrdad/argo-mcp/internal/modules/hetznerrobot"
	"github.com/pcmehrdad/argo-mcp/internal/modules/kubernetes"
	"github.com/pcmehrdad/argo-mcp/internal/modules/kuma"
	"github.com/pcmehrdad/argo-mcp/internal/modules/mcpproxy"
	"github.com/pcmehrdad/argo-mcp/internal/modules/mikrotik"
	"github.com/pcmehrdad/argo-mcp/internal/modules/minio"
	"github.com/pcmehrdad/argo-mcp/internal/modules/mongo"
	"github.com/pcmehrdad/argo-mcp/internal/modules/mysql"
	"github.com/pcmehrdad/argo-mcp/internal/modules/nama"
	"github.com/pcmehrdad/argo-mcp/internal/modules/netbird"
	"github.com/pcmehrdad/argo-mcp/internal/modules/npm"
	"github.com/pcmehrdad/argo-mcp/internal/modules/oracle"
	"github.com/pcmehrdad/argo-mcp/internal/modules/pgsql"
	"github.com/pcmehrdad/argo-mcp/internal/modules/pihole"
	"github.com/pcmehrdad/argo-mcp/internal/modules/proxmox"
	"github.com/pcmehrdad/argo-mcp/internal/modules/rabbitmq"
	"github.com/pcmehrdad/argo-mcp/internal/modules/s3"
	"github.com/pcmehrdad/argo-mcp/internal/modules/s3aws"
	"github.com/pcmehrdad/argo-mcp/internal/modules/sqlserver"
	"github.com/pcmehrdad/argo-mcp/internal/modules/tailscale"
	"github.com/pcmehrdad/argo-mcp/internal/modules/talos"
	"github.com/pcmehrdad/argo-mcp/internal/modules/vlogs"
	"github.com/pcmehrdad/argo-mcp/internal/modules/whm"
)

type moduleEntry struct {
	id   string
	desc string
	list func() (any, int, error)
}

func activeModules() []moduleEntry {
	return []moduleEntry{
		{"mikrotik", "MikroTik RouterOS API (read-only user). Tool: mikrotik_api", wrapList(mikrotik.ListPublic)},
		{"cloudflare", "Cloudflare API v4 (token-scoped). Tool: cloudflare_api", wrapList(cloudflare.ListPublic)},
		{"arvan", "ArvanCloud CDN API (Apikey-scoped). Tool: arvan_api", wrapList(arvan.ListPublic)},
		{"gitlab", "GitLab API v4 (token-scoped). Tool: gitlab_api", wrapList(gitlab.ListPublic)},
		{"gitea", "Gitea API v1 (token-scoped). Tool: gitea_api", wrapList(gitea.ListPublic)},
		{"hetzner", "Hetzner Cloud API (token-scoped). Tool: hetzner_api", wrapList(hetzner.ListPublic)},
		{"hetzner-robot", "Hetzner Robot Web Service (Basic auth). Tool: hetzner_robot_api", wrapList(hetznerrobot.ListPublic)},
		{"proxmox", "Proxmox VE API2/JSON (token-scoped). Tool: proxmox_api", wrapList(proxmox.ListPublic)},
		{"oracle", "Oracle Cloud OCI REST (API-key signed). Tool: oracle_api", wrapList(oracle.ListPublic)},
		{"30nama", "30nama API (c-api-key + c-token). Tools: 30nama_search, 30nama_title, 30nama_downloads, 30nama_api", wrapList(nama.ListPublic)},
		{"kubernetes", "Kubernetes API (kubeconfig file). Tool: kubernetes_api", wrapList(kubernetes.ListPublic)},
		{"talos", "Talos Linux API (talosconfig file). Tool: talos_api", wrapList(talos.ListPublic)},
		{"netbird", "NetBird REST API (PAT Token/Bearer). Tool: netbird_api", wrapList(netbird.ListPublic)},
		{"vlogs", "VictoriaLogs LogsQL HTTP API (bearer/basic/none). Tools: vlogs_query, vlogs_api", wrapList(vlogs.ListPublic)},
		{"mcp", "External MCP servers (Streamable HTTP) proxied through this gateway. Tools: mcp_list_tools, mcp_call", wrapList(mcpproxy.ListPublic)},
		{"freepbx", "FreePBX API module (OAuth2 client_credentials): GraphQL + REST. Tools: freepbx_gql, freepbx_schema, freepbx_reload, freepbx_rest", wrapList(freepbx.ListPublic)},
		{"npm", "Nginx Proxy Manager REST API (JWT). Tool: npm_api", wrapList(npm.ListPublic)},
		{"tailscale", "Tailscale Cloud REST API v2 (Bearer). Tool: tailscale_api", wrapList(tailscale.ListPublic)},
		{"headscale", "Headscale REST API v1 (Bearer API key). Tool: headscale_api", wrapList(headscale.ListPublic)},
		{"cpanel", "cPanel UAPI (account-scoped, cpanel token). Tool: cpanel_api", wrapList(cpanel.ListPublic)},
		{"whm", "WHM API 1 (server-scoped, whm token or accessHash). Tool: whm_api", wrapList(whm.ListPublic)},
		{"kuma", "Uptime Kuma monitoring: /metrics + API routes + Socket.IO (allowWrite opt-in). Tools: kuma_status, kuma_api, kuma_socket", wrapList(kuma.ListPublic)},
		{"pgsql", "PostgreSQL queries (pgx), read-only by default with a READ ONLY transaction and allowWrite opt-in. Tool: pgsql_query", wrapList(pgsql.ListPublic)},
		{"mysql", "MySQL/MariaDB queries, read-only by default with a READ ONLY transaction and allowWrite opt-in. Tool: mysql_query", wrapList(mysql.ListPublic)},
		{"mongo", "MongoDB operations (find/aggregate/count; command is allowlisted while read-only; writes with allowWrite). Tool: mongo_query", wrapList(mongo.ListPublic)},
		{"sqlserver", "Microsoft SQL Server queries, read-only by default with allowWrite opt-in. Tool: sqlserver_query", wrapList(sqlserver.ListPublic)},
		{"s3", "S3-compatible storage (SigV4): MinIO, Ceph, Garage, …. Read-only default, writes need allowWrite. Tools: s3_ls_buckets, s3_usage, s3_api", wrapList(s3.ListPublic)},
		{"s3-aws", "Amazon S3 (SigV4, virtual-hosted style, optional session token). Tools: s3_aws_ls_buckets, s3_aws_api", wrapList(s3aws.ListPublic)},
		{"minio", "MinIO Console API (/api/v1, session cookie). Read-only default, writes need allowWrite. Tool: minio_api", wrapList(minio.ListPublic)},
		{"pihole", "Pi-hole v6 REST API (/api, X-FTL-SID session). Read-only default, writes need allowWrite. Tool: pihole_api", wrapList(pihole.ListPublic)},
		{"rabbitmq", "RabbitMQ Management HTTP API (/api, Basic or Bearer). Read-only default, writes need allowWrite. Tool: rabbitmq_api", wrapList(rabbitmq.ListPublic)},
		{"amqp", "AMQP 0-9-1 publish/get/inspect. Read-only default; publish and consuming get need allowWrite. Tools: amqp_inspect, amqp_get, amqp_publish", wrapList(amqp.ListPublic)},
	}
}

func wrapList[T any](fn func() ([]T, error)) func() (any, int, error) {
	return func() (any, int, error) {
		v, err := fn()
		if err != nil {
			return nil, 0, err
		}
		return v, len(v), nil
	}
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("ping",
		mcp.WithDescription("Health check for the argo-mcp gateway (no upstream calls)."),
		mcp.WithString("message", mcp.Description("Optional echo message"), mcp.MaxLength(200)),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		var echo any
		if msg := mcputil.ArgString(args, "message"); msg != "" {
			echo = msg
		} else {
			echo = nil
		}
		return mcputil.TextOK("ping", map[string]any{"message": echo}, map[string]any{
			"status":  "ok",
			"service": "argo-mcp",
			"echo":    echo,
			"ts":      time.Now().UTC().Format(time.RFC3339Nano),
		}), nil
	})

	s.AddTool(mcp.NewTool("list_modules",
		mcp.WithDescription("List infrastructure modules exposed by this gateway and their status."),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		entries := activeModules()
		modules := make([]map[string]any, 0, len(entries))
		for _, e := range entries {
			instances, _, err := e.list()
			m := map[string]any{"id": e.id, "description": e.desc}
			if err != nil {
				m["status"] = "unhealthy"
				m["error"] = err.Error()
				m["instances"] = []any{}
			} else {
				m["status"] = "active"
				m["instances"] = instances
			}
			modules = append(modules, m)
		}
		return mcputil.TextOK("list_modules", nil, map[string]any{"modules": modules}), nil
	})

	s.AddTool(mcp.NewTool("list_instances",
		mcp.WithDescription("List configured instances (ids/labels/endpoints only — secrets are never returned). Pass module to filter (e.g. mikrotik, proxmox, cloudflare, kubernetes, talos, netbird, vlogs, mcp, freepbx, npm, tailscale, headscale, cpanel, whm, kuma, pgsql, mysql, mongo, sqlserver, s3, s3-aws, minio, pihole, rabbitmq, amqp, hetzner, hetzner-robot, gitlab, gitea, arvan, oracle, 30nama), or omit for all modules."),
		mcp.WithString("module", mcp.Description("Optional module id to filter by")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		mod := strings.ToLower(strings.TrimSpace(mcputil.ArgString(req.GetArguments(), "module")))
		if mod == "hetzner_robot" {
			mod = "hetzner-robot"
		}
		entries := activeModules()
		if mod != "" {
			for _, e := range entries {
				if e.id == mod {
					list, n, err := e.list()
					if err != nil {
						return mcputil.TextErr("list_instances", map[string]any{"module": mod}, err), nil
					}
					return mcputil.TextOK("list_instances", map[string]any{"module": mod, "count": n}, map[string]any{
						"module":    mod,
						"count":     n,
						"instances": list,
					}), nil
				}
			}
			return mcputil.TextErr("list_instances", map[string]any{"module": mod}, fmt.Errorf("unknown module %q (valid: %s)", mod, strings.Join(contract.ActiveModuleIDs, ", "))), nil
		}
		all := make(map[string]any, len(entries))
		total := 0
		for _, e := range entries {
			list, n, err := e.list()
			if err != nil {
				all[e.id] = map[string]any{"error": err.Error()}
				continue
			}
			all[e.id] = list
			total += n
		}
		return mcputil.TextOK("list_instances", map[string]any{"count": total}, map[string]any{
			"count":     total,
			"instances": all,
		}), nil
	})
}
