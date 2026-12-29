# argo-mcp — Modules

Every module follows the same shape: one YAML file per instance under `configs/mcp/<module>/`, plus a `<prefix>_api` passthrough tool (and curated helpers for some modules). Instance discovery for all modules goes through the single gateway tool `list_instances` (never returns secrets).

- **32 active modules** — see [Active modules](#active-modules).
- **Future ideas** — see [Future-List.md](Future-List.md).

## Contents

- [Gateway tools](#gateway-tools)
- [Active modules](#active-modules)
- [Tool catalog](#tool-catalog)
- [Instance config reference](#instance-config-reference)

---

## Gateway tools

Three tools belong to the gateway itself, not to any module. They make no upstream calls.

| Tool | Purpose |
|---|---|
| `ping` | Health check, echoes an optional `message`. |
| `list_modules` | Lists every module with `status` (`active` / `unhealthy`), a description, and its loaded instances. |
| `list_instances` | Lists configured instances (ids/labels/endpoints only, no secrets). Pass `module` to filter, or omit for all modules. |

`list_modules` is the authoritative source of truth at runtime; the tables below mirror it.

---

## Active modules

| # | Module ID | Config dir | Upstream / Auth | Config example |
|---|---|---|---|---|
| 1 | `mikrotik` | `configs/mcp/mikrotik/` | RouterOS API — `user` / `password` (plain `api` or `api-ssl`) | [`mikrotik-home-1.example.yaml`](configs/mcp/mikrotik/mikrotik-home-1.example.yaml) |
| 2 | `cloudflare` | `configs/mcp/cloudflare/` | Cloudflare API v4 — API token | [`cloudflare-all.example.yaml`](configs/mcp/cloudflare/cloudflare-all.example.yaml) |
| 3 | `arvan` | `configs/mcp/arvan/` | ArvanCloud CDN API — `Apikey` header | [`arvancloud.example.yaml`](configs/mcp/arvan/arvancloud.example.yaml) |
| 4 | `gitlab` | `configs/mcp/gitlab/` | GitLab API v4 — personal/project/private token | [`gitlab-main.example.yaml`](configs/mcp/gitlab/gitlab-main.example.yaml) |
| 5 | `gitea` | `configs/mcp/gitea/` | Gitea API v1 — access token | [`gitea-main.example.yaml`](configs/mcp/gitea/gitea-main.example.yaml) |
| 6 | `hetzner` | `configs/mcp/hetzner/` | Hetzner Cloud API — API token | [`hetzner-main.example.yaml`](configs/mcp/hetzner/hetzner-main.example.yaml) |
| 7 | `hetzner-robot` | `configs/mcp/hetzner-robot/` | Hetzner Robot Web Service — HTTP Basic (`user` / `password`) | [`hetzner-robot-main.example.yaml`](configs/mcp/hetzner-robot/hetzner-robot-main.example.yaml) |
| 8 | `proxmox` | `configs/mcp/proxmox/` | Proxmox VE API2/JSON — API token (`token_id` + `secret`) | [`proxmox-home-1.example.yaml`](configs/mcp/proxmox/proxmox-home-1.example.yaml) |
| 9 | `oracle` | `configs/mcp/oracle/` | OCI REST — API-key signing (`userOcid`, `tenancyOcid`, `fingerprint`, `keyFile`) | [`oci-main.example.yaml`](configs/mcp/oracle/oci-main.example.yaml) |
| 10 | `30nama` | `configs/mcp/30nama/` | 30nama API — `apiKey` (`c-api-key`) + `token` (`c-token`) | [`30nama-main.example.yaml`](configs/mcp/30nama/30nama-main.example.yaml) |
| 11 | `kubernetes` | `configs/mcp/kubernetes/` | Kubernetes API — kubeconfig file | [`k8s-home.example.yaml`](configs/mcp/kubernetes/k8s-home.example.yaml) |
| 12 | `talos` | `configs/mcp/talos/` | Talos Linux API — talosconfig file | [`talos-home.example.yaml`](configs/mcp/talos/talos-home.example.yaml) |
| 13 | `netbird` | `configs/mcp/netbird/` | NetBird REST API — PAT / bearer token | [`netbird-main.example.yaml`](configs/mcp/netbird/netbird-main.example.yaml) |
| 14 | `vlogs` | `configs/mcp/vlogs/` | VictoriaLogs LogsQL HTTP API — bearer token, Basic auth, or none | [`vlogs-main.example.yaml`](configs/mcp/vlogs/vlogs-main.example.yaml) |
| 15 | `mcp` | `configs/mcp/mcp/` | Generic proxy to external Streamable HTTP MCP servers — optional bearer token and extra headers | [`ext-mcp-1.example.yaml`](configs/mcp/mcp/ext-mcp-1.example.yaml) |
| 16 | `freepbx` | `configs/mcp/freepbx/` | FreePBX official API module (OAuth2 `client_credentials`) — GraphQL, schema introspection, reload, REST | [`pbx-main.example.yaml`](configs/mcp/freepbx/pbx-main.example.yaml) |
| 17 | `npm` | `configs/mcp/npm/` | Nginx Proxy Manager REST API — email/password login with JWT auto re-auth | [`npm-main.example.yaml`](configs/mcp/npm/npm-main.example.yaml) |
| 18 | `tailscale` | `configs/mcp/tailscale/` | Tailscale Cloud REST API v2 — Bearer API token | [`tailscale-main.example.yaml`](configs/mcp/tailscale/tailscale-main.example.yaml) |
| 19 | `headscale` | `configs/mcp/headscale/` | Headscale REST API v1 — Bearer API key (`headscale apikeys create`) | [`headscale-main.example.yaml`](configs/mcp/headscale/headscale-main.example.yaml) |
| 20 | `cpanel` | `configs/mcp/cpanel/` | cPanel UAPI, account-scoped (`/execute/<Module>/<Function>`) — API token per account | [`cpanel-account.example.yaml`](configs/mcp/cpanel/cpanel-account.example.yaml) |
| 21 | `whm` | `configs/mcp/whm/` | WHM API 1, server-scoped (`/json-api/<function>`) — API token or `accessHash` | [`whm-main.example.yaml`](configs/mcp/whm/whm-main.example.yaml) |
| 22 | `pgsql` | `configs/mcp/pgsql/` | PostgreSQL via `pgx` — read-only by default (READ ONLY transaction; hidden writes refused), bound `$1` args, `allowWrite` opt-in | [`pgsql-main.example.yaml`](configs/mcp/pgsql/pgsql-main.example.yaml) |
| 23 | `mysql` | `configs/mcp/mysql/` | MySQL / MariaDB — read-only by default (+ session `transaction_read_only` and READ ONLY transaction), bound `?` args | [`mysql-main.example.yaml`](configs/mcp/mysql/mysql-main.example.yaml) |
| 24 | `mongo` | `configs/mcp/mongo/` | MongoDB driver v2 — find/aggregate/count, read-only by default; `op=command` is allowlisted while read-only, `allowWrite` opt-in | [`mongo-main.example.yaml`](configs/mcp/mongo/mongo-main.example.yaml) |
| 25 | `sqlserver` | `configs/mcp/sqlserver/` | Microsoft SQL Server — read-only statement guard, including SELECT INTO (pair with `db_datareader`), bound `@p1` args | [`sqlserver-main.example.yaml`](configs/mcp/sqlserver/sqlserver-main.example.yaml) |
| 26 | `kuma` | `configs/mcp/kuma/` | Uptime Kuma — `/metrics` + `/api` (API key, username/password fallback) and Socket.IO (username/password, `allowWrite` for mutations) | [`kuma-main.example.yaml`](configs/mcp/kuma/kuma-main.example.yaml) |
| 27 | `s3` | `configs/mcp/s3/` | S3-compatible storage (MinIO, Ceph, Garage, …) — AWS SigV4, path-style; GET/HEAD always, writes need `allowWrite` | [`s3-main.example.yaml`](configs/mcp/s3/s3-main.example.yaml) |
| 28 | `s3-aws` | `configs/mcp/s3-aws/` | Amazon S3 — SigV4, virtual-hosted URLs, optional `sessionToken`; GET/HEAD always, writes need `allowWrite` | [`s3-aws-main.example.yaml`](configs/mcp/s3-aws/s3-aws-main.example.yaml) |
| 29 | `minio` | `configs/mcp/minio/` | MinIO Console API (`/api/v1`, port 9001) — accessKey/secretKey login, session cookie; GET always, writes need `allowWrite` | [`minio-main.example.yaml`](configs/mcp/minio/minio-main.example.yaml) |
| 30 | `pihole` | `configs/mcp/pihole/` | Pi-hole v6 REST `/api` — app password login, `X-FTL-SID` session; GET always, writes need `allowWrite` | [`pihole-main.example.yaml`](configs/mcp/pihole/pihole-main.example.yaml) |
| 31 | `rabbitmq` | `configs/mcp/rabbitmq/` | RabbitMQ Management HTTP `/api` (port 15672) — Basic auth or Bearer `apiToken`; GET always, writes need `allowWrite` | [`rabbitmq-main.example.yaml`](configs/mcp/rabbitmq/rabbitmq-main.example.yaml) |
| 32 | `amqp` | `configs/mcp/amqp/` | AMQP 0-9-1 (port 5672) — inspect and peek are read-only; publish and consuming get need `allowWrite` | [`amqp-main.example.yaml`](configs/mcp/amqp/amqp-main.example.yaml) |

Notes:

- The **module ID** is what `list_modules` returns; the **tool prefix** is usually the ID with `-` replaced by `_` (`hetzner-robot` → `hetzner_robot_*`).
- `kubernetes` and `talos` also read a client config file placed next to the instance YAML (`.kubeconfig` / `.talosconfig`).
- Files ending in `.example.yaml` and anything with a `.yml` suffix are **not** loaded.

---

## Tool catalog

### Modules with a single `*_api` tool

Most modules expose only the generic passthrough tool:

| Module ID | Tool |
|---|---|
| `mikrotik` | `mikrotik_api` |
| `cloudflare` | `cloudflare_api` |
| `arvan` | `arvan_api` |
| `gitlab` | `gitlab_api` |
| `gitea` | `gitea_api` |
| `hetzner` | `hetzner_api` |
| `hetzner-robot` | `hetzner_robot_api` |
| `proxmox` | `proxmox_api` |
| `oracle` | `oracle_api` |
| `kubernetes` | `kubernetes_api` |
| `talos` | `talos_api` |
| `netbird` | `netbird_api` |

### Modules with extra curated tools

| Module ID | Tools |
|---|---|
| `30nama` | `30nama_search`, `30nama_title`, `30nama_downloads`, `30nama_api` |
| `vlogs` | `vlogs_query`, `vlogs_api` |
| `mcp` | `mcp_list_tools`, `mcp_call` |
| `freepbx` | `freepbx_gql`, `freepbx_schema`, `freepbx_reload`, `freepbx_rest` |
| `npm` | `npm_api` |
| `tailscale` | `tailscale_api` |
| `headscale` | `headscale_api` |
| `cpanel` | `cpanel_api` |
| `whm` | `whm_api` |
| `pgsql` | `pgsql_query` |
| `mysql` | `mysql_query` |
| `mongo` | `mongo_query` |
| `sqlserver` | `sqlserver_query` |
| `kuma` | `kuma_status` (`source`: auto \| metrics \| socket), `kuma_api`, `kuma_socket` |
| `s3` | `s3_ls_buckets`, `s3_usage`, `s3_api` |
| `s3-aws` | `s3_aws_ls_buckets`, `s3_aws_api` |
| `minio` | `minio_api` |
| `pihole` | `pihole_api` |
| `rabbitmq` | `rabbitmq_api` |
| `amqp` | `amqp_inspect`, `amqp_get`, `amqp_publish` |

`mcp_list_tools` discovers the tools of one upstream MCP server (name, description, inputSchema). `mcp_call` invokes one of them with an `arguments` object. The gateway keeps one pooled upstream connection per instance and reconnects when its config changes. `mcp_call` is never retried on failure, because the upstream tool may already have side effects.

`vlogs_query` runs LogsQL against `/select/logsql/query` and returns parsed rows, capped by `limit` (instance `defaultLimit` / `maxLimit`). Always scope it with a time filter such as `_time:15m error`. `vlogs_api` reaches any other endpoint (`hits`, `facets`, `stats_query`, `field_names`, `streams`, …); POST bodies are form-encoded and JSON-lines responses come back as rows. The streaming `/select/logsql/tail` endpoint is refused.

### Gateway

| Tool | Purpose |
|---|---|
| `ping` | Gateway health check |
| `list_modules` | Module status + instance inventory |
| `list_instances` | Configured instances (all modules or filtered by `module`) |

The full flat list is pinned in [`internal/contract/tools.go`](internal/contract/tools.go) (`ExpectedToolNames`); that file is the contract for client compatibility — do not reorder or rename without updating it and the clients.

---

## Instance config reference

### Common keys (all modules)

| Key | Type | Default | Meaning |
|---|---|---|---|
| `id` | string | *(required)* | Unique instance ID, used as `instance_id` in tool calls. Duplicate → first file wins. |
| `enabled` | bool | `true` | Set to `false` to keep the file but skip the instance. |
| `label` | string | `""` | Human-readable name returned by `list_instances`. |
| `timeoutMs` | int | module default | Per-request timeout in milliseconds. |
| `proxy` | string | unused | Optional outbound proxy for this instance only. Accepted: `socks5://[user:pass@]host:port`, `socks5h://[user:pass@]host:port`, `http://[user:pass@]host:port`. Scheme is case-insensitive. Missing, empty, or whitespace-only keeps the current no-instance-proxy behavior (HTTP clients still honor environment proxies; raw dialers connect directly). When set, that instance sends upstream traffic through this proxy only and environment proxies are ignored for it. `socks5` resolves DNS locally and sends the IP to the proxy; `socks5h` sends the hostname so the proxy resolves it. Passwords in `proxy` are secrets: they are never returned by `list_instances`. An invalid `proxy` skips that instance file with a warning. |

### Module-specific keys

| Module ID | Keys |
|---|---|
| `mikrotik` | `host`, `port` (8728 / 8729), `user`, `password`, `tls`, `tlsInsecure` |
| `cloudflare` | `apiToken`, `accountId`, `accounts[]` (`id`, `name`, `label`), `baseUrl` |
| `arvan` | `apiKey`, `baseUrl` |
| `gitlab` | `token`, `authStyle`, `baseUrl` |
| `gitea` | `token`, `authStyle`, `baseUrl` |
| `hetzner` | `apiToken`, `baseUrl` |
| `hetzner-robot` | `user`, `password`, `baseUrl` |
| `proxmox` | `host`, `port`, `token_id`, `secret`, `tlsInsecure`, `baseUrl` |
| `oracle` | `userOcid`, `tenancyOcid`, `fingerprint`, `region`, `keyFile`, `compartmentId` |
| `30nama` | `apiKey`, `token`, `session`, `baseUrl`, `preferredProtocol`, `endpointBackupUrl`, `userAgent`, `platform`, `appVersion`, `tlsInsecure` |
| `kubernetes` | `kubeconfig`, `context`, `namespace`, `insecure` / `tlsInsecure` |
| `talos` | `talosconfig`, `context`, `endpoints[]`, `nodes[]` |
| `netbird` | `baseUrl` (alias `url`), `token` (alias `apiToken`, `personalAccessToken`), `authStyle`, `tlsInsecure` |
| `vlogs` | `baseUrl` (alias `url`), `bearerToken` (alias `token`) **or** `user` (alias `username`) + `password`, `headers`, `accountId`, `projectId`, `defaultLimit` (100), `maxLimit` (1000), `tlsInsecure`; default `timeoutMs` 60000 |
| `mcp` | `url` (alias `baseUrl`, Streamable HTTP endpoint), `token` (alias `bearerToken`, sent as `Authorization: Bearer`), `headers` (values never returned), `tlsInsecure`; default `timeoutMs` 60000 |
| `freepbx` | `baseUrl` (alias `url`, panel origin or API URL), `clientId`, `clientSecret`, optional `scope` (default: all scopes granted to the app), `tlsInsecure`; default `timeoutMs` 60000 |
| `npm` | `baseUrl` (alias `url`, e.g. `http://192.0.2.10:81`; `/api` suffix accepted), `email`, `password` (JWT login, re-auth on 401), `tlsInsecure`; default `timeoutMs` 60000 |
| `tailscale` | `apiToken` (alias `token`, Bearer), optional `tailnet` metadata, optional `baseUrl` (default `https://api.tailscale.com/api/v2`); default `timeoutMs` 30000 |
| `headscale` | `baseUrl` (alias `url`, e.g. `https://hs.example.com/api/v1`), `apiToken` (alias `token`/`apiKey`, Bearer), `tlsInsecure`; default `timeoutMs` 30000 |
| `cpanel` | `baseUrl` (alias `url`, e.g. `https://example.com:2083`), `username`, `apiToken` (alias `token`), `tlsInsecure`; default `timeoutMs` 30000. Auth header: `Authorization: cpanel <user>:<token>` |
| `whm` | `baseUrl` (alias `url`, e.g. `https://host.example.com:2087`), `username` (`root` or reseller), `apiToken` (alias `token`) **or** `accessHash`, `tlsInsecure`; default `timeoutMs` 30000. Auth header: `Authorization: whm <user>:<token>` (or `WHM <user>:<hash>` with `accessHash`) |
| `pgsql` | `host`, `port` (5432), `database`, `username`, `password`, `sslMode` (`prefer`), or `dsn`; `allowWrite` (`false`), `maxRows` (500, cap 5000), `queryTimeoutMs` (30000), `maxOpenConns` (4) |
| `mysql` | `host`, `port` (3306), `database`, `username`, `password`, `sslMode` (`preferred`), or `dsn`; `allowWrite` (`false`), `maxRows` (500, cap 5000), `queryTimeoutMs` (30000), `maxOpenConns` (4) |
| `mongo` | `host`, `port` (27017), `database`, `username`, `password`, `authSource`, or `uri`; `allowWrite` (`false`), `maxRows` (500, cap 5000), `queryTimeoutMs` (30000) |
| `sqlserver` | `host`, `port` (1433), `instance`, `database`, `username`, `password`, or `dsn`; `allowWrite` (`false`), `maxRows` (500, cap 5000), `queryTimeoutMs` (30000), `maxOpenConns` (4) |
| `kuma` | `baseUrl` (e.g. `http://192.0.2.10:3001`), `apiKey` (`/metrics` + `/api`, tried first), `username` + `password` (Socket.IO, and HTTP fallback when the key is rejected) or `token` (JWT, 2FA, Socket.IO); `allowWrite` (`false`), `tlsInsecure`, `timeoutMs` (30000) |
| `s3` | `baseUrl` (e.g. `https://s3.example.com`), `accessKey`, `secretKey`, `region` (default `us-east-1`), `pathStyle` (`true`; `false` is not supported yet), `allowWrite` (`false`), `tlsInsecure`; default `timeoutMs` 30000 |
| `s3-aws` | `region` (default `us-east-1`; `baseUrl` defaults to `https://s3.<region>.amazonaws.com`), `accessKey`, `secretKey`, optional `sessionToken`, `pathStyle` (`false`, virtual-hosted), `allowWrite` (`false`), `tlsInsecure`; default `timeoutMs` 30000 |
| `minio` | `baseUrl` (console, e.g. `http://192.0.2.10:9001`), `accessKey` (alias `username`), `secretKey` (alias `password`), `allowWrite` (`false`), `tlsInsecure`; default `timeoutMs` 30000 |
| `pihole` | `baseUrl` (host or host plus `/api`, e.g. `http://192.0.2.2/api`), `appPassword` (aliases `apiToken`, `password`), `allowWrite` (`false`), `tlsInsecure`; default `timeoutMs` 10000 |
| `rabbitmq` | `baseUrl` (management, e.g. `http://192.0.2.10:15672`; `/api` suffix accepted), `username` + `password` **or** `apiToken` (Bearer), `allowWrite` (`false`), `tlsInsecure`; default `timeoutMs` 15000 |
| `amqp` | `url` (`amqp://` or `amqps://`) **or** `host` + `port` (5672), `username`, `password`, `vhost` (`/`), `tls`, `tlsInsecure`, `allowWrite` (`false`); default `timeoutMs` 10000 |

Snake_case aliases exist for some keys for backward compatibility (e.g. `api_key` for `apiKey`, `key_file` for `keyFile`, `talosConfig` for `talosconfig`) — prefer the camelCase form in new files.

### TLS

`tlsInsecure` defaults to `false`. Set it to `true` per instance for self-signed certificates — e.g. Proxmox or a MikroTik `api-ssl` on a remapped port (in that case `tls: true` is also required).

### Secrets

Real `*.yaml` instance files, keys, kubeconfigs and talosconfigs under `configs/mcp/` are git-ignored. Only `*.example.yaml` placeholders are committed. `list_instances` never returns secret fields.

---

Candidate future modules are tracked in [Future-List.md](Future-List.md), each with API notes, auth fields, transport type and the expected tool names. A module is either implemented and listed above, or not exposed at all.
