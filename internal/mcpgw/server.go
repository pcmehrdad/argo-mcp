package mcpgw

import (
	"github.com/mark3labs/mcp-go/server"

	"github.com/pcmehrdad/argo-mcp/internal/modules/amqp"
	"github.com/pcmehrdad/argo-mcp/internal/modules/arvan"
	"github.com/pcmehrdad/argo-mcp/internal/modules/cloudflare"
	"github.com/pcmehrdad/argo-mcp/internal/modules/cpanel"
	"github.com/pcmehrdad/argo-mcp/internal/modules/freepbx"
	"github.com/pcmehrdad/argo-mcp/internal/modules/gateway"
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
	"github.com/pcmehrdad/argo-mcp/internal/version"
)

func New(configRoot string) *server.MCPServer {
	arvan.Init(configRoot)
	cloudflare.Init(configRoot)
	gitlab.Init(configRoot)
	gitea.Init(configRoot)
	hetzner.Init(configRoot)
	hetznerrobot.Init(configRoot)
	mikrotik.Init(configRoot)
	nama.Init(configRoot)
	oracle.Init(configRoot)
	proxmox.Init(configRoot)
	kubernetes.Init(configRoot)
	talos.Init(configRoot)
	netbird.Init(configRoot)
	vlogs.Init(configRoot)
	mcpproxy.Init(configRoot)
	freepbx.Init(configRoot)
	npm.Init(configRoot)
	tailscale.Init(configRoot)
	headscale.Init(configRoot)
	cpanel.Init(configRoot)
	whm.Init(configRoot)
	kuma.Init(configRoot)
	mongo.Init(configRoot)
	mysql.Init(configRoot)
	pgsql.Init(configRoot)
	sqlserver.Init(configRoot)
	s3.Init(configRoot)
	s3aws.Init(configRoot)
	minio.Init(configRoot)
	pihole.Init(configRoot)
	rabbitmq.Init(configRoot)
	amqp.Init(configRoot)

	s := server.NewMCPServer("argo-mcp", version.Version,
		server.WithToolCapabilities(true),
	)

	gateway.Register(s)
	mikrotik.Register(s)
	cloudflare.Register(s)
	arvan.Register(s)
	gitlab.Register(s)
	gitea.Register(s)
	hetzner.Register(s)
	hetznerrobot.Register(s)
	proxmox.Register(s)
	oracle.Register(s)
	nama.Register(s)
	kubernetes.Register(s)
	talos.Register(s)
	netbird.Register(s)
	vlogs.Register(s)
	mcpproxy.Register(s)
	freepbx.Register(s)
	npm.Register(s)
	tailscale.Register(s)
	headscale.Register(s)
	cpanel.Register(s)
	whm.Register(s)
	kuma.Register(s)
	mongo.Register(s)
	mysql.Register(s)
	pgsql.Register(s)
	sqlserver.Register(s)
	s3.Register(s)
	s3aws.Register(s)
	minio.Register(s)
	pihole.Register(s)
	rabbitmq.Register(s)
	amqp.Register(s)

	return s
}
