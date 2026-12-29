<p align="center">
  <img src="assets/argo-mcp.png" alt="argo-mcp" width="320">
</p>

<h1 align="center">argo-mcp</h1>

A single-tenant **MCP gateway** written in Go. It exposes your infrastructure APIs (MikroTik, Proxmox, Kubernetes, Cloudflare, Hetzner, and more) to AI clients over **Streamable HTTP**, behind one bearer token.

## Features

- **One endpoint, many backends:** 32 modules, each supporting multiple instances (e.g. several MikroTik routers or Proxmox nodes).
- **Drop-in YAML configs:** one file per instance under `configs/mcp/<module>/`, hot-reloaded every 2s — no restart needed.
- **Fault-isolated loading:** a broken file is skipped with a warning; other instances keep working.
- **Audit log:** every call is written to `audit.jsonl` with secrets redacted.
- **Single static binary:** multi-arch image (`linux/amd64`, `linux/arm64`) published to GHCR.

## Quick Start

1. Clone the repository and create your `.env`:

```bash
git clone https://github.com/pcmehrdad/argo-mcp.git
cd argo-mcp
cp example.env .env
```

2. Set a strong token in `.env` (at least 24 random characters — the gateway refuses to start with a weak one):

```env
MCP_AUTH_TOKEN=<random-token>
DC_MCP_HTTP_PORT=0.0.0.0:7777
```

```bash
openssl rand -hex 32   # quick way to generate one
```

3. Add an instance config for each backend you want to use. Copy the example and fill in credentials:

```bash
cp configs/mcp/mikrotik/mikrotik-home-1.example.yaml configs/mcp/mikrotik/mikrotik-home-1.yaml
```

4. Start the container:

```bash
docker compose up -d
```

Verify it's up:

```bash
curl -fsS http://127.0.0.1:7777/health
curl -fsS http://127.0.0.1:7777/ready
```

## Connecting an MCP Client

The MCP endpoint is `POST /mcp` with `Authorization: Bearer <MCP_AUTH_TOKEN>`. For Cursor (`~/.cursor/mcp.json`):

```json
{
  "mcpServers": {
    "argo-mcp": {
      "url": "http://127.0.0.1:7777/mcp",
      "headers": {
        "Authorization": "Bearer <MCP_AUTH_TOKEN>"
      }
    }
  }
}
```

## Modules

Each module reads its instances from `configs/mcp/<dir>/*.yaml` and exposes `<prefix>_api` (plus curated helpers for some modules). Gateway tools: `ping`, `list_modules`, `list_instances` (optional `module` filter — replaces per-module `*_list_instances`).

| Group | Modules |
|---|---|
| Virtualization / cluster | `mikrotik`, `proxmox`, `kubernetes`, `talos` |
| Cloud / network | `cloudflare`, `arvan`, `hetzner`, `hetzner-robot`, `oracle`, `netbird` |
| Git / code | `gitlab`, `gitea` |
| Observability | `vlogs` — VictoriaLogs (also `vlogs_query`) |
| Meta / proxy | `mcp` — external Streamable HTTP MCP servers (`mcp_list_tools`, `mcp_call`) |
| Telephony / PBX | `freepbx` — FreePBX official API module via OAuth2 (`freepbx_gql`, `freepbx_schema`, `freepbx_reload`, `freepbx_rest`) |
| Reverse proxy | `npm` — Nginx Proxy Manager REST API with JWT auto re-login (`npm_api`) |
| Mesh VPN | `tailscale` (Tailscale Cloud API v2), `headscale` (self-hosted Headscale API v1) |
| Hosting panels | `cpanel` — cPanel UAPI, account-scoped token (`cpanel_api`); `whm` — WHM API 1, server-scoped (`whm_api`) |
| Databases | `pgsql` (`pgsql_query`), `mysql` (`mysql_query`), `mongo` (`mongo_query`), `sqlserver` (`sqlserver_query`) — read-only by default, bound parameters, `allowWrite: true` opt-in. On a read-only SQL instance, data-modifying CTEs, `EXPLAIN` of writes, and `SELECT INTO` are refused; `pgsql` and `mysql` also run reads in a READ ONLY transaction. On a read-only mongo instance, `op=command` accepts only allowlisted read commands, and aggregate `$out` / `$merge` are refused |
| Monitoring | `kuma` — Uptime Kuma (`kuma_status`, `kuma_api`, `kuma_socket`); read-only by default, Socket.IO writes need `allowWrite: true` |
| Object storage | `s3` (`s3_ls_buckets`, `s3_usage`, `s3_api`) — any S3-compatible endpoint, SigV4; `s3-aws` (`s3_aws_ls_buckets`, `s3_aws_api`) — Amazon S3; `minio` (`minio_api`) — MinIO Console. Writes need `allowWrite: true` |
| DNS | `pihole` — Pi-hole v6 REST (`pihole_api`); session login, writes need `allowWrite: true` |
| Messaging | `rabbitmq` (`rabbitmq_api`) — Management HTTP; `amqp` (`amqp_inspect`, `amqp_get`, `amqp_publish`) — AMQP 0-9-1. Writes need `allowWrite: true` |
| Other | `30nama` (also `30nama_search`, `30nama_title`, `30nama_downloads`) |

Full inventory — every module, its tools, config keys and example file — lives in **[Modules.md](Modules.md)**. Candidate future modules are in **[Future-List.md](Future-List.md)**.

## Configuration

- **Instance files:** only `*.yaml` files are loaded; `*.example.yaml` and `*.yml` are ignored. If two files share the same `id`, the first one wins.
- **Kubernetes / Talos:** place the client config next to the instance YAML, e.g. `configs/mcp/kubernetes/k8s-home.kubeconfig` or `configs/mcp/talos/talos-home.talosconfig`.
- **TLS:** `tlsInsecure` defaults to `false`. Set `tlsInsecure: true` per instance for self-signed Proxmox or MikroTik `api-ssl`.
- **Proxy:** optional `proxy` on any instance YAML (`socks5://`, `socks5h://`, or `http://`, with optional `user:pass@`). Empty or omitted keeps the current direct / environment-proxy behavior. `socks5` resolves DNS locally; `socks5h` asks the proxy to resolve. When the gateway runs in Docker and the proxy listens on the host, point at `host.docker.internal` (`docker-compose.yml` already maps `host.docker.internal:host-gateway`). Proxy passwords are secrets and are never returned by `list_instances`.
- **Secrets:** real `*.yaml`, keys, kubeconfigs and talosconfigs under `configs/mcp/` are git-ignored.

### Uptime Kuma (`kuma`)

- **API keys (`uk<id>_<secret>`) are strictly read-only**: in Uptime Kuma they only authenticate Prometheus `/metrics` (via basic-auth password) and read-only `/api/…` routes — they **cannot** log into the web UI or Socket.IO API, and cannot create, edit, pause, or delete monitors.
- Set `apiKey` **and** `username` + `password` on the same instance to cover every surface: HTTP calls try the API key first and fall back to username:password on 401/403 (Kuma only accepts API keys there once any key exists); Socket.IO always uses username + password (or `token`).
- `kuma_status` and `kuma_api` are read-only. `kuma_status` (`source: auto`, the default) uses Socket.IO when `username` + `password` (or `token`) is set — live heartbeats, paused monitors included — and falls back to `/metrics`. Kuma's `/metrics` keeps stale series after a monitor's URL/hostname is edited, so a monitor can show an old status there; such records carry `stale_series`. Enable **Settings → Prometheus** in Kuma and restart it, otherwise `/metrics` answers 404.
- `kuma_socket` connects over Socket.IO using `username` + `password` (or `token` JWT for 2FA accounts). Read-only events (`getMonitorList`, `getMonitor`, `getMaintenanceList`, `getNotificationList`, `getTagList`, `getStatusPage`, …) work by default; `getMonitorList` / `getMaintenanceList` return the pushed `monitorList` / `maintenanceList` payload next to the ack. Mutating events (`pauseMonitor`, `resumeMonitor`, `add`, `editMonitor`, `deleteMonitor`, …) require `allowWrite: true` in the instance YAML.

### S3 (`s3`)

- Requests are signed with AWS SigV4 (path-style). `region` must match the server.
- Works against any S3-compatible server. `s3_ls_buckets` lists buckets. `s3_api` is the generic signed call (`GET /bucket?list-type=2`, lifecycle, policies). `s3_usage` calls MinIO Admin paths (`/minio/admin/v3/…`) and only succeeds on MinIO with an admin key; other S3 servers return the refusal inside the result.
- GET and HEAD always run. PUT, POST and DELETE require `allowWrite: true` in the instance YAML.

### MinIO Console (`minio`)

- Talks to the MinIO Console API on the console port (default `9001`), not the S3 API on port `9000`. Object bytes stay on the `s3` module.
- Login is `POST /api/v1/login` with `accessKey` and `secretKey` (`username` / `password` are aliases). The console returns a `token` cookie; later calls reuse it and re-login on 401/403.
- `minio_api` path is relative to `/api/v1`, for example `/session`, `/buckets`, `/users`, `/policies`, `/groups`, `/service-accounts`, `/admin/info`.
- GET is always allowed. POST, PUT, PATCH and DELETE require `allowWrite: true`.

### Amazon S3 (`s3-aws`)

- Separate from `s3` because AWS wants a regional endpoint (`https://s3.<region>.amazonaws.com`) and virtual-hosted URLs (`https://<bucket>.s3.<region>.amazonaws.com/<key>`). `baseUrl` is optional and defaults from `region`.
- Tool paths stay path-style (`/bucket/key`); the module rewrites them. A bucket name containing a dot stays path-style, because the AWS wildcard certificate does not cover dotted names over TLS.
- `sessionToken` is signed as `x-amz-security-token` for temporary credentials.
- GET and HEAD always run. PUT, POST and DELETE require `allowWrite: true`.

### Pi-hole (`pihole`)

- Talks to Pi-hole v6 at `/api`. `baseUrl` may be `http://host` or `http://host/api`.
- Login is `POST /api/auth` with `{"password": ...}` from `appPassword` (`apiToken` and `password` are aliases). Pi-hole v6 has no static API token; the returned session id is sent as `X-FTL-SID`. The session is reused and refreshed on 401.
- `pihole_api` covers the query log (`/queries`), stats (`/stats/summary`, `/stats/top_domains`, `/stats/top_clients`), domain lists (`/domains`, `/lists`), clients (`/clients`), and blocking (`/dns/blocking`).
- GET is always allowed. POST, PUT, PATCH and DELETE require `allowWrite: true`. An app password can change lists and blocking; changing Pi-hole configuration needs `webserver.api.app_sudo` on the Pi-hole itself.

### RabbitMQ (`rabbitmq`)

- Talks to the Management HTTP API on the management port (default `15672`), not AMQP on `5672`.
- Auth is HTTP Basic (`username` + `password`) with a user tagged `monitoring`, `management`, or `administrator`. `apiToken` sends `Authorization: Bearer` when OAuth is enabled.
- `rabbitmq_api` path is relative to `/api`, for example `/overview`, `/queues`, `/exchanges`, `/vhosts`, `/connections`, `/nodes`. The default vhost `/` must be encoded as `%2F`.
- Queue and exchange lists can be large; pass `page` and `page_size` (max 500) in `query`.
- GET is always allowed. PUT, POST, PATCH and DELETE require `allowWrite: true`.

### AMQP (`amqp`)

- Talks AMQP 0-9-1 on the broker port (default `5672`). Queue listing and cluster overview stay on the `rabbitmq` management module.
- `amqp_inspect` does a passive declare and returns message and consumer counts. `amqp_get` defaults to `requeue: true` (peek). `requeue: false` acks the message and needs `allowWrite: true`.
- `amqp_publish` waits for a broker confirm and needs `allowWrite: true`. An empty `exchange` uses the default exchange; `routing_key` is then the queue name.
- Config accepts `url` (`amqp://` or `amqps://`) or `host` + `port`, plus `username`, `password`, and `vhost` (default `/`).

### Environment variables

| Variable | Default | Purpose |
|---|---|---|
| `MCP_AUTH_TOKEN` | — (required) | Bearer token for `/mcp` (24+ random chars enforced) |
| `DC_MCP_HTTP_PORT` | `127.0.0.1:3100` | Host bind for the compose port mapping |
| `MCP_HOST` / `MCP_PORT` | `0.0.0.0` / `3100` | Listen address inside the container |
| `MCP_CONFIG_DIR` | `/etc/mcp` | Instance config tree |
| `MCP_LOG_DIR` | `/var/log/mcp` | Audit log directory |
| `MCP_AUDIT_STDOUT` | off | Set to `1` to mirror redacted audit lines to stdout |
| `MCP_ALLOWED_HOSTS` | — | Comma-separated extra `Host` allowlist for `/mcp` (see below) |
| `UID` / `GID` | `1000` | Container user |
| `DC_TZ` | `UTC` | Container timezone |

## HTTP Endpoints

| Path | Auth | Purpose |
|---|---|---|
| `GET /health` | no | Liveness — includes the build `version` |
| `GET /ready` | no | Config directory and per-module load status |
| `POST /mcp` | bearer | MCP Streamable HTTP |

## Security

- **One token unlocks everything** the configs allow, including destructive calls (Proxmox, Kubernetes, etc.). Limit blast radius with upstream permissions: a read-only MikroTik user, a `PVEAuditor` Proxmox token, scoped Cloudflare tokens.
- The gateway **refuses to start** without `MCP_AUTH_TOKEN`, with a known placeholder, or with a token shorter than 24 characters.
- `list_instances` never returns secrets.
- Audit lines go to `MCP_LOG_DIR/audit.jsonl` (mode `0600`, rotated); arguments such as `password`, `secret`, `token` are redacted.
- The config tree is mounted read-only in `docker-compose.yml`.

### Bind address & DNS-rebinding protection

The MCP endpoint enforces the mcp-go **DNS-rebinding guard**: a request arriving
over a *loopback connection* whose `Host` header is not a localhost value is
rejected with `403`. (Per [MCP security best practices](https://modelcontextprotocol.io/specification/2025-11-25/basic/security_best_practices#local-mcp-server-compromise).)

- **Local client use (default):** `docker-compose.yml` publishes the port on
  `127.0.0.1` (`DC_MCP_HTTP_PORT=127.0.0.1:7777`), and clients use
  `http://127.0.0.1:7777/mcp` — the guard stays fully armed.
- **Behind a reverse proxy:** the guard also accepts any `Host` listed in
  `MCP_ALLOWED_HOSTS` (comma separated). Set it to the hostname clients use,
  e.g. `MCP_ALLOWED_HOSTS=mcp.example.com`. This works both for a proxy on the
  same host (which forwards over localhost) and a remote one; alternatively,
  configure the proxy to rewrite `Host` to `localhost`.
- **Direct remote exposure:** a request that arrives on a non-loopback
  connection is not subject to the guard; keep the bearer token and keep TLS in
  front (proxy) for anything exposed beyond the host.

## Development

Requires **Go 1.27+**.

```bash
make run          # run locally (needs MCP_AUTH_TOKEN; reads ./configs/mcp)
make test         # go test ./...
make test-live    # live contract tests against real upstreams
make vet          # go vet ./...
make build        # compile static binary ./argo-mcp (VERSION/COMMIT/BUILD_DATE from git)
./argo-mcp --version
make docker-build # build local image tagged ghcr.io/pcmehrdad/argo-mcp:latest
make build-push   # multi-arch buildx push (:latest and :<git-sha>)
```

## Releases

Pushing a `v*` tag runs a **release gate first** (`gofmt`, `go vet`,
`go test -race`) — GoReleaser and the Docker publish job only run when it
passes (`needs: verify`). The multi-arch image is then published to
`ghcr.io/pcmehrdad/argo-mcp` (`:<version>`, `:<major>.<minor>`, `:latest`); the
`VERSION` build-arg stamps `GET /health` and the MCP server version. CI runs
the same gate plus a Docker build on every push and pull request to `main`.

## License

[MIT](LICENSE) © 2026 Mehrdad Amini
