package mcpgw

import (
	appserver "github.com/pcmehrdad/argo-mcp/internal/server"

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

// Ready probes each module's config cache (cheap with the 2s TTL).
func Ready() []appserver.ModuleStatus {
	checks := []struct {
		id string
		fn func() (int, error)
	}{
		{"mikrotik", count(mikrotik.ListPublic)},
		{"cloudflare", count(cloudflare.ListPublic)},
		{"arvan", count(arvan.ListPublic)},
		{"gitlab", count(gitlab.ListPublic)},
		{"gitea", count(gitea.ListPublic)},
		{"hetzner", count(hetzner.ListPublic)},
		{"hetzner-robot", count(hetznerrobot.ListPublic)},
		{"proxmox", count(proxmox.ListPublic)},
		{"oracle", count(oracle.ListPublic)},
		{"30nama", count(nama.ListPublic)},
		{"kubernetes", count(kubernetes.ListPublic)},
		{"talos", count(talos.ListPublic)},
		{"netbird", count(netbird.ListPublic)},
		{"vlogs", count(vlogs.ListPublic)},
		{"mcp", count(mcpproxy.ListPublic)},
		{"freepbx", count(freepbx.ListPublic)},
		{"npm", count(npm.ListPublic)},
		{"tailscale", count(tailscale.ListPublic)},
		{"headscale", count(headscale.ListPublic)},
		{"cpanel", count(cpanel.ListPublic)},
		{"whm", count(whm.ListPublic)},
		{"kuma", count(kuma.ListPublic)},
		{"mongo", count(mongo.ListPublic)},
		{"mysql", count(mysql.ListPublic)},
		{"pgsql", count(pgsql.ListPublic)},
		{"sqlserver", count(sqlserver.ListPublic)},
		{"s3", count(s3.ListPublic)},
		{"s3-aws", count(s3aws.ListPublic)},
		{"minio", count(minio.ListPublic)},
		{"pihole", count(pihole.ListPublic)},
		{"rabbitmq", count(rabbitmq.ListPublic)},
		{"amqp", count(amqp.ListPublic)},
	}
	out := make([]appserver.ModuleStatus, 0, len(checks))
	for _, c := range checks {
		n, err := c.fn()
		st := appserver.ModuleStatus{ID: c.id, OK: err == nil, Instances: n}
		if err != nil {
			st.Error = err.Error()
		}
		out = append(out, st)
	}
	return out
}

func count[T any](fn func() ([]T, error)) func() (int, error) {
	return func() (int, error) {
		v, err := fn()
		if err != nil {
			return 0, err
		}
		return len(v), nil
	}
}
