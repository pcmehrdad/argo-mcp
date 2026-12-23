package gateway

import (
	"context"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/modules/arvan"
	"github.com/pcmehrdad/argo-mcp/internal/modules/cloudflare"
	"github.com/pcmehrdad/argo-mcp/internal/modules/gitea"
	"github.com/pcmehrdad/argo-mcp/internal/modules/gitlab"
	"github.com/pcmehrdad/argo-mcp/internal/modules/hetzner"
	"github.com/pcmehrdad/argo-mcp/internal/modules/hetznerrobot"
	"github.com/pcmehrdad/argo-mcp/internal/modules/kubernetes"
	"github.com/pcmehrdad/argo-mcp/internal/modules/mikrotik"
	"github.com/pcmehrdad/argo-mcp/internal/modules/nama"
	"github.com/pcmehrdad/argo-mcp/internal/modules/netbird"
	"github.com/pcmehrdad/argo-mcp/internal/modules/oracle"
	"github.com/pcmehrdad/argo-mcp/internal/modules/proxmox"
	"github.com/pcmehrdad/argo-mcp/internal/modules/talos"
	"github.com/pcmehrdad/argo-mcp/internal/modules/vlogs"
)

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
		modules := []map[string]any{
			modStatus("mikrotik", "MikroTik RouterOS API (read-only user). Tools: mikrotik_list_instances, mikrotik_api", mikrotik.ListPublic),
			modStatus("cloudflare", "Cloudflare API v4 (token-scoped). Tools: cloudflare_list_instances, cloudflare_api", cloudflare.ListPublic),
			modStatus("arvan", "ArvanCloud CDN API (Apikey-scoped). Tools: arvan_list_instances, arvan_api", arvan.ListPublic),
			modStatus("gitlab", "GitLab API v4 (token-scoped). Tools: gitlab_list_instances, gitlab_api", gitlab.ListPublic),
			modStatus("gitea", "Gitea API v1 (token-scoped). Tools: gitea_list_instances, gitea_api", gitea.ListPublic),
			modStatus("hetzner", "Hetzner Cloud API (token-scoped). Tools: hetzner_list_instances, hetzner_api", hetzner.ListPublic),
			modStatus("hetzner-robot", "Hetzner Robot Web Service (Basic auth). Tools: hetzner_robot_list_instances, hetzner_robot_api", hetznerrobot.ListPublic),
			modStatus("proxmox", "Proxmox VE API2/JSON (token-scoped). Tools: proxmox_list_instances, proxmox_api", proxmox.ListPublic),
			modStatus("oracle", "Oracle Cloud OCI REST (API-key signed). Tools: oracle_list_instances, oracle_api", oracle.ListPublic),
			modStatus("30nama", "30nama API (c-api-key + c-token). Tools: 30nama_list_instances, 30nama_search, 30nama_title, 30nama_downloads, 30nama_api", nama.ListPublic),
			modStatus("kubernetes", "Kubernetes API (kubeconfig file). Tools: kubernetes_list_instances, kubernetes_api", kubernetes.ListPublic),
			modStatus("talos", "Talos Linux API (talosconfig file). Tools: talos_list_instances, talos_api", talos.ListPublic),
			modStatus("netbird", "NetBird REST API (PAT Token/Bearer). Tools: netbird_list_instances, netbird_api", netbird.ListPublic),
			modStatus("vlogs", "VictoriaLogs LogsQL HTTP API (bearer/basic/none). Tools: vlogs_list_instances, vlogs_query, vlogs_api", vlogs.ListPublic),
		}
		return mcputil.TextOK("list_modules", nil, map[string]any{"modules": modules}), nil
	})
}

func modStatus[T any](id, desc string, list func() ([]T, error)) map[string]any {
	instances, err := list()
	m := map[string]any{"id": id, "description": desc}
	if err != nil {
		m["status"] = "unhealthy"
		m["error"] = err.Error()
		m["instances"] = []any{}
		return m
	}
	m["status"] = "active"
	m["instances"] = instances
	return m
}
