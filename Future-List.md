# argo-mcp — Future Module Ideas

Candidate modules for the argo-mcp gateway. Each follows the existing pattern: one YAML per instance under `configs/mcp/<module>/`, `*_list_instances` + `*_api` tools, secrets stay in local YAML (git-ignored).

Auth column: what the instance YAML stores. `Transport` column: `REST` = fits the current `internal/upstream` HTTP pattern; otherwise note what is special.

> **Note:** the existing 13 modules (mikrotik, cloudflare, arvan, gitlab, gitea, hetzner, hetzner-robot, proxmox, oracle, 30nama, kubernetes, talos, netbird) are not repeated here.

---

## Reverse Proxy / Ingress

### 1. nginx-proxy-manager

- **What:** Manage proxy hosts, redirections, TCP/UDP streams, Let's Encrypt certs, access lists.
- **Why:** The most common homelab reverse proxy; pairs perfectly with the existing Cloudflare module (expose a container end-to-end: DNS + proxy host + cert).
- **API:** REST at `:81/api` with JWT (`POST /api/tokens` with email/password → `Token` header).
- **Auth:** `baseUrl`, `email`, `password` (module handles JWT login + auto re-auth on 401). Use a dedicated non-admin NPM user.
- **Tools:** `npm_list_instances`, `npm_api`. Bonus composite tools later: `expose_service` (DNS record + proxy host in one call), `diagnose_service` (hop-by-hop read-only check from domain to container).
- **Transport:** REST.
- **Example YAML:**

```yaml
# Copy to: npm-main.yaml
id: npm-main
enabled: true
label: "Nginx Proxy Manager"
baseUrl: http://192.0.2.10:81
email: mcp@example.com
password: change-me-npm-password
timeoutMs: 30000
```

### 2. traefik

- **What:** Read routers, services, middlewares, entrypoints; watch config changes.
- **Why:** API is read-only by design — safest possible module; great for "why is my route 404?" debugging.
- **API:** `GET /api/http/routers`, `/api/http/services`, `/api/http/middlewares`, `/api/entrypoints`. Secure with basic auth on the api entrypoint.
- **Auth:** `baseUrl`, `username`, `password` (basic auth) — or none if the dashboard is LAN-locked.
- **Tools:** `traefik_list_instances`, `traefik_api`.
- **Transport:** REST.

```yaml
id: traefik-main
enabled: true
label: "Traefik"
baseUrl: http://192.0.2.10:8080
# username: mcp        # optional basic auth
# password: change-me
timeoutMs: 10000
```

### 3. caddy

- **What:** Inspect and adapt the running config via the Admin API.
- **Why:** No dashboard needed; JSON config in/out. Can validate a config before applying.
- **API:** Admin API on `localhost:2019` — `GET /config/`, `POST /load`, `POST /adapt`. Bind it to `127.0.0.1` or use `admin :2019 { security ... }`.
- **Auth:** `baseUrl` only (localhost by default); optional basic auth if exposed.
- **Tools:** `caddy_list_instances`, `caddy_api`.
- **Transport:** REST (JSON body, no standard CRUD — the `_api` tool maps well here).

```yaml
id: caddy-main
enabled: true
label: "Caddy"
baseUrl: http://127.0.0.1:2019
timeoutMs: 10000
```

### 4. haproxy

- **What:** Manage backends/servers via the Data Plane API; read runtime stats from the stats socket.
- **Why:** Complements nginx-proxy-manager when you need L4/L7 load balancing changes.
- **API:** Data Plane API on `:5555` (needs a separate container next to HAProxy) with basic auth. `/v2/services/haproxy/configuration/*`.
- **Auth:** `baseUrl`, `username`, `password`.
- **Tools:** `haproxy_list_instances`, `haproxy_api`.
- **Transport:** REST.

```yaml
id: haproxy-main
enabled: true
label: "HAProxy"
baseUrl: http://192.0.2.10:5555/v2
username: mcp
password: change-me-dpapi-password
timeoutMs: 30000
```

### 5. pangolin

- **What:** Self-hosted tunneled reverse proxy (alternative to Cloudflare Tunnel) — sites, resources, targets.
- **Why:** You run Cloudflare Tunnel today; Pangolin is the self-hosted equivalent for private exposure.
- **API:** REST with API key (created in the Pangolin dashboard: `Settings → API Keys`).
- **Auth:** `baseUrl`, `apiKey`.
- **Tools:** `pangolin_list_instances`, `pangolin_api`.
- **Transport:** REST.

```yaml
id: pangolin-main
enabled: true
label: "Pangolin"
baseUrl: https://pangolin.example.com/api/v1
apiKey: change-me-pangolin-api-key
timeoutMs: 30000
```

## Containers / PaaS

### 6. docker

- **What:** List/inspect containers, images, volumes, networks; read logs; restart containers.
- **Why:** The foundation module — almost every other homelab module ends with "restart this container".
- **API:** Docker Engine API (`/var/run/docker.sock` or TCP `2375/2376` with TLS).
- **Auth:** Unix socket path or TCP host + client certs. **Prefer socket over a local volume mount; expose TCP only with TLS.**
- **Tools:** `docker_list_instances`, `docker_api`, plus curated wrappers (`docker_ps`, `docker_logs`, `docker_restart`) so the AI never needs raw paths.
- **Transport:** Special — needs a Unix socket HTTP client (Docker exposes a plain HTTP-over-socket API; a small client on top of `net.Dial` works, no extra dependency required).

```yaml
id: docker-local
enabled: true
label: "Local Docker"
socket: /var/run/docker.sock
# host: tcp://192.0.2.10:2376   # alternative to socket; TLS strongly advised
# tlsCa: ca.pem                 # for TCP mode
# tlsCert: cert.pem
# tlsKey: key.pem
timeoutMs: 30000
```

### 7. portainer

- **What:** Manage Docker/K8s endpoints, stacks, containers, images through Portainer's API.
- **Why:** One token covers every Docker host you already run through Portainer; safer than raw Docker socket.
- **API:** REST at `/api` with `X-API-Key` header (Portainer → Settings → API keys).
- **Auth:** `baseUrl`, `apiKey`.
- **Tools:** `portainer_list_instances`, `portainer_api`.
- **Transport:** REST.

```yaml
id: portainer-main
enabled: true
label: "Portainer"
baseUrl: https://192.0.2.10:9443/api
apiKey: change-me-portainer-api-key
tlsInsecure: true   # only for self-signed LAN certs
timeoutMs: 30000
```

### 8. coolify

- **What:** Deploy and manage apps, databases, services; read logs; trigger redeploys.
- **Why:** PaaS layer on top of Docker; one call replaces a dozen UI clicks for redeploys.
- **API:** REST v4 at `/api/v1` with `Authorization: Bearer <token>` (Coolify → Settings → API).
- **Auth:** `baseUrl`, `apiToken`.
- **Tools:** `coolify_list_instances`, `coolify_api`.
- **Transport:** REST.

```yaml
id: coolify-main
enabled: true
label: "Coolify"
baseUrl: https://coolify.example.com/api/v1
apiToken: change-me-coolify-token
timeoutMs: 30000
```

### 9. dokploy

- **What:** Similar PaaS scope as Coolify — projects, apps, deployments, domains.
- **API:** REST with `Authorization: Bearer <token>` (generated in Dokploy settings).
- **Auth:** `baseUrl`, `apiToken`.
- **Tools:** `dokploy_list_instances`, `dokploy_api`.
- **Transport:** REST.

```yaml
id: dokploy-main
enabled: true
label: "Dokploy"
baseUrl: https://dokploy.example.com/api
apiToken: change-me-dokploy-token
timeoutMs: 30000
```

### 10. argocd

- **What:** App status/sync/health, trigger sync, rollback, diff.
- **Why:** With Talos/K8s modules you have the cluster control plane; ArgoCD adds the GitOps layer.
- **API:** gRPC/REST. Simplest: REST at `/api/v1` with JWT from `POST /api/v1/session` (username/password) — or a local account token.
- **Auth:** `baseUrl`, `username`+`password` **or** `token`.
- **Tools:** `argocd_list_instances`, `argocd_api`.
- **Transport:** REST.

```yaml
id: argocd-main
enabled: true
label: "ArgoCD"
baseUrl: https://argocd.example.com/api/v1
# token: change-me-argocd-jwt
username: mcp
password: change-me-argocd-password
timeoutMs: 30000
```

### 11. rancher

- **What:** Manage multiple downstream K8s clusters, node pools, projects.
- **Why:** If a second cluster ever appears, Rancher is the single control plane over both.
- **API:** REST at `/v3` with Bearer token (Rancher → Users → API Keys).
- **Auth:** `baseUrl`, `apiToken`.
- **Tools:** `rancher_list_instances`, `rancher_api`.
- **Transport:** REST.

```yaml
id: rancher-main
enabled: true
label: "Rancher"
baseUrl: https://rancher.example.com/v3
apiToken: token-change-me:r-change-me
timeoutMs: 30000
```

### 12. harbor

- **What:** Projects, repositories, tags, vulnerability scan reports, retention.
- **Why:** You push images to GHCR/Gitea registry; Harbor adds scanning + retention visibility for self-hosted registries.
- **API:** REST v2 at `/api/v2.0` with basic auth or robot account.
- **Auth:** `baseUrl`, `username`, `password` (robot account preferred: `robot$mcp+argo`).
- **Tools:** `harbor_list_instances`, `harbor_api`.
- **Transport:** REST.

```yaml
id: harbor-main
enabled: true
label: "Harbor"
baseUrl: https://harbor.example.com/api/v2.0
username: robot$mcp
password: change-me-robot-secret
timeoutMs: 30000
```

## Network / Firewall / DNS

### 13. opnsense

- **What:** Firewall rules, aliases, DHCP leases, VPN status, live log.
- **Why:** "Why is this device blocked?" without opening the UI. High-risk module — keep it read-only.
- **API:** REST at `/api` with key/secret pair (OPNsense → System → Access → Users → API key).
- **Auth:** `baseUrl`, `apiKey`, `apiSecret` (basic auth under the hood).
- **Tools:** `opnsense_list_instances`, `opnsense_api`.
- **Transport:** REST.

```yaml
id: opnsense-main
enabled: true
label: "OPNsense"
baseUrl: https://192.0.2.1/api
apiKey: change-me-key
apiSecret: change-me-secret
tlsInsecure: true   # self-signed LAN cert
timeoutMs: 30000
```

### 14. pfsense

- **What:** Same scope as OPNsense on pfSense.
- **API:** Via the official pfSense REST API package (System → API). Token auth or basic.
- **Auth:** `baseUrl`, `token` (or username/password).
- **Tools:** `pfsense_list_instances`, `pfsense_api`.
- **Transport:** REST.

```yaml
id: pfsense-main
enabled: true
label: "pfSense"
baseUrl: https://192.0.2.1/api/v1
token: change-me-pfsense-token
tlsInsecure: true
timeoutMs: 30000
```

### 15. unifi

- **What:** UniFi Network controller: clients, APs, switches, WAN status, firmware.
- **Why:** "Which device is this MAC?" and "is the office AP down?" instantly.
- **API:** REST at `/proxy/network/api` (UDM/UCK) with API key or username/password + CSRF token. Controllers differ —UniFi OS vs classic — normalize internally.
- **Auth:** `baseUrl`, `apiKey` (preferred, Users → API Keys on UDM) or `username`/`password`.
- **Tools:** `unifi_list_instances`, `unifi_api`.
- **Transport:** REST (login flow differs between controller types).

```yaml
id: unifi-home
enabled: true
label: "UniFi"
baseUrl: https://192.0.2.1
apiKey: change-me-unifi-api-key
tlsInsecure: true
timeoutMs: 30000
```

### 16. adguard-home

- **What:** Query log, filtering status/rules, rewrites, blocked services, clients.
- **Why:** "Did this device get blocked by DNS?" — pairs with Unifi/MikroTik for network triage.
- **API:** REST at `/control` with basic auth.
- **Auth:** `baseUrl`, `username`, `password`.
- **Tools:** `adguard_list_instances`, `adguard_api`.
- **Transport:** REST.

```yaml
id: adguard-main
enabled: true
label: "AdGuard Home"
baseUrl: http://192.0.2.2:3000/control
username: mcp
password: change-me-password
timeoutMs: 10000
```

### 17. pihole

- **What:** Query log, domain lists (block/allow), stats, clients (v6 API).
- **Why:** Same as AdGuard for people running Pi-hole instead.
- **API:** REST v6 at `/api` with `X-FTL-SID` session (login via `POST /api/auth` with app password) or API token.
- **Auth:** `baseUrl`, `appPassword` (or `apiToken`).
- **Tools:** `pihole_list_instances`, `pihole_api`.
- **Transport:** REST (session handshake).

```yaml
id: pihole-main
enabled: true
label: "Pi-hole"
baseUrl: http://192.0.2.2/api
appPassword: change-me-app-password
timeoutMs: 10000
```

### 18. powerdns

- **What:** Authoritative DNS zones and RRsets — create/update records via API.
- **Why:** If you self-host DNS instead of/next to Cloudflare (also handy for split-horizon LAN DNS).
- **API:** REST at `/api/v1` with `X-API-Key`.
- **Auth:** `baseUrl`, `apiKey`.
- **Tools:** `powerdns_list_instances`, `powerdns_api`.
- **Transport:** REST.

```yaml
id: powerdns-main
enabled: true
label: "PowerDNS"
baseUrl: http://192.0.2.3:8081/api/v1
apiKey: change-me-api-key
timeoutMs: 10000
```

### 19. technitium

- **What:** DNS server zones, records, block lists, query logs, DHCP.
- **Why:** Modern self-hosted DNS with a complete API; alternative to AdGuard/Pi-hole.
- **API:** REST at `/api` with `token` (Users → Create Token).
- **Auth:** `baseUrl`, `token`.
- **Tools:** `technitium_list_instances`, `technitium_api`.
- **Transport:** REST.

```yaml
id: technitium-main
enabled: true
label: "Technitium DNS"
baseUrl: https://dns.example.com/api
token: change-me-token
timeoutMs: 10000
```

### 20. tailscale

- **What:** Devices, ACLs, keys, DNS (MagicDNS), users via the cloud API.
- **Why:** Complements NetBird for the Tailscale mesh you already use.
- **API:** REST at `https://api.tailscale.com/api/v2` with Bearer token (admin console → Settings → Keys).
- **Auth:** `apiToken` (no baseUrl needed — fixed).
- **Tools:** `tailscale_list_instances`, `tailscale_api`.
- **Transport:** REST.

```yaml
id: tailscale-main
enabled: true
label: "Tailscale"
apiToken: tskey-api-change-me
timeoutMs: 30000
```

### 21. headscale

- **What:** Self-hosted Tailscale control server: users, nodes, routes, API keys.
- **API:** REST at `/api/v1` with Bearer `ApiKey` (created via CLI `headscale apikeys create`).
- **Auth:** `baseUrl`, `apiToken`.
- **Tools:** `headscale_list_instances`, `headscale_api`.
- **Transport:** REST.

```yaml
id: headscale-main
enabled: true
label: "Headscale"
baseUrl: https://hs.example.com/api/v1
apiToken: change-me-api-key
timeoutMs: 30000
```

### 22. wg-easy

- **What:** WireGuard clients: list, create, enable/disable, QR, stats.
- **Why:** "Add a device to the VPN" becomes one AI call.
- **API:** REST at `/api` with session password (`POST /api/session`).
- **Auth:** `baseUrl`, `password`.
- **Tools:** `wgeasy_list_instances`, `wgeasy_api`.
- **Transport:** REST (session handshake).

```yaml
id: wgeasy-main
enabled: true
label: "wg-easy"
baseUrl: http://192.0.2.4:51821/api
password: change-me-password
timeoutMs: 10000
```

### 23. openwrt

- **What:** Router status, interfaces, wireless, firewall, packages; run `ubus` calls.
- **Why:** For routers that are not MikroTik (OpenWrt on generic hardware).
- **API:** `ubus` over JSON-RPC at `/ubus` with session token login, or LuCI RPC.
- **Auth:** `baseUrl`, `username`, `password`.
- **Tools:** `openwrt_list_instances`, `openwrt_api`.
- **Transport:** Special — session-based JSON-RPC (similar shape to the existing MikroTik binary-API client, but HTTP).

```yaml
id: openwrt-main
enabled: true
label: "OpenWrt"
baseUrl: http://192.0.2.5/ubus
username: root
password: change-me-password
timeoutMs: 10000
```

## Storage / Virtualization

### 24. truenas

- **What:** Pools, datasets, snapshots, shares, apps, jobs (SCALE WebSocket API).
- **Why:** Storage is the other half of the homelab after virtualization (Proxmox).
- **API:** WebSocket at `/websocket` or REST at `/api/v2.0` with `Authorization: Bearer <api-key>` (Credentials → API Keys).
- **Auth:** `baseUrl`, `apiKey`.
- **Tools:** `truenas_list_instances`, `truenas_api`.
- **Transport:** REST for reads (jobs/pools/datasets); WebSocket only if you want live job progress — REST is enough for v1.

```yaml
id: truenas-main
enabled: true
label: "TrueNAS"
baseUrl: https://192.0.2.6/api/v2.0
apiKey: change-me-api-key
tlsInsecure: true
timeoutMs: 60000
```

### 25. proxmox-backup-server

- **What:** Datastores, backup jobs, verify/prune jobs, snapshots per guest.
- **Why:** Complements the existing Proxmox module: answer "when did this VM last back up?".
- **API:** REST at `/api2/json` with API token (`user@pbs!token` + secret).
- **Auth:** `baseUrl`, `tokenId`, `secret`.
- **Tools:** `pbs_list_instances`, `pbs_api`.
- **Transport:** REST.

```yaml
id: pbs-main
enabled: true
label: "Proxmox Backup"
baseUrl: https://192.0.2.7:8007/api2/json
tokenId: mcp@pbs!argo
secret: change-me-secret
tlsInsecure: true
timeoutMs: 60000
```

### 26. xen-orchestra

- **What:** XCP-ng/XenServer: VMs, hosts, snapshots, backups (Xen Orchestra REST/XAPI).
- **Why:** The "other" hypervisor if it ever enters the homelab.
- **API:** REST at `/rest/v0` with token, or XO API via WebSocket.
- **Auth:** `baseUrl`, `token`.
- **Tools:** `xoa_list_instances`, `xoa_api`.
- **Transport:** REST (v0 REST API is token-based and straightforward).

```yaml
id: xoa-main
enabled: true
label: "Xen Orchestra"
baseUrl: https://xoa.example.com/rest/v0
token: change-me-token
timeoutMs: 30000
```

### 27. minio

- **What:** Buckets, objects, lifecycle rules, service accounts (S3 API).
- **Why:** Self-hosted S3 — backup targets for the other modules.
- **API:** S3 API (AWS SigV4 signing) or MinIO Admin API (`mc admin` endpoints).
- **Auth:** `baseUrl`, `accessKey`, `secretKey`, optional `region`.
- **Tools:** `minio_list_instances`, `minio_api` (+ curated `minio_ls_buckets`, `minio_usage`).
- **Transport:** Special — AWS SigV4 request signing (small pure-Go helper, no SDK needed).

```yaml
id: minio-main
enabled: true
label: "MinIO"
baseUrl: https://s3.example.com
accessKey: change-me-access
secretKey: change-me-secret
region: us-east-1
timeoutMs: 30000
```

### 28. synology

- **What:** DSM: tasks, shares, storage pools, cameras, Hyper Backup status.
- **Why:** Common NAS that is not TrueNAS; DSM Web API covers everything.
- **API:** DSM Web API at `/webapi/entry.cgi` — session login (`api=SYNO.API.Auth`) then SID cookie/token.
- **Auth:** `baseUrl`, `username`, `password` (+ optional `otp`).
- **Tools:** `synology_list_instances`, `synology_api`.
- **Transport:** REST (session handshake like NPM/Pi-hole).

```yaml
id: synology-main
enabled: true
label: "Synology"
baseUrl: https://192.0.2.8:5001/webapi
username: mcp
password: change-me-password
tlsInsecure: true
timeoutMs: 30000
```

### 29. ssh

- **What:** Run whitelisted commands on arbitrary hosts; read files, systemctl, df, journalctl — the universal adapter for anything without an API.
- **Why:** One module covers every Linux box, VPS, and appliance. Curated wrappers keep the AI away from raw shell.
- **API:** SSH exec (`golang.org/x/crypto/ssh`, already an indirect dep).
- **Auth:** **Key or password.** If `privateKeyPath` is set → key auth; otherwise `password` is used (password auth should stay enabled on the target `sshd` for those instances).
  - Key mode: `host`, `port`, `user`, `privateKeyPath` (key stays local; optional `passphrase` for encrypted keys, optional `hostKeyFingerprint` to pin the host key).
  - Password mode: `host`, `port`, `user`, `password`.
- **Tools:** `ssh_list_instances`, `ssh_exec` (allowlist-enforced), `ssh_read_file`, plus SFTP tools (`ssh_ls`, `ssh_get`, `ssh_put`) on the same connection.
- **Network devices:** optional `deviceType` (`linux` default, `cisco_ios`, `juniper_junos`, `huawei_vrp`, `fortinet`, …) switches to an interactive shell with prompt detection and paging disabled — see `cisco` (75).
- **Transport:** Special — SSH client. Allowlist patterns must be exact-prefix matched; audit every command line.
- **Key YAML:**

```yaml
id: ssh-pbs
enabled: true
label: "PBS host"
host: 192.0.2.7
port: 22
user: mcp
privateKeyPath: id_ed25519_mcp
# passphrase: change-me         # only if the key itself is encrypted
# hostKeyFingerprint: SHA256:…  # pin the host key (TOFU on first connect otherwise)
allowedCommands:
  - "systemctl status *"
  - "journalctl -u * --since *"
  - "df -h"
timeoutMs: 30000
```

- **Password YAML:**

```yaml
id: ssh-vps-1
enabled: true
label: "VPS #1 (password auth)"
host: 203.0.113.30
port: 22
user: root
password: change-me-ssh-password
allowedCommands:
  - "uptime"
  - "free -m"
  - "docker ps"
timeoutMs: 30000
```

## Cloud / VPS Providers

### 30. digitalocean

- **What:** Droplets, firewalls, load balancers, DNS, snapshots.
- **API:** REST at `https://api.digitalocean.com/v2` with Bearer token.
- **Auth:** `apiToken`.
- **Tools:** `do_list_instances`, `do_api`.
- **Transport:** REST.

```yaml
id: do-main
enabled: true
label: "DigitalOcean"
apiToken: dop_v1_change-me
timeoutMs: 30000
```

### 31. vultr

- **What:** Instances, firewall, DNS, snapshots, Kubernetes (VKE).
- **API:** REST at `https://api.vultr.com/v2` with Bearer token.
- **Auth:** `apiToken`.
- **Tools:** `vultr_list_instances`, `vultr_api`.
- **Transport:** REST.

```yaml
id: vultr-main
enabled: true
label: "Vultr"
apiToken: change-me-token
timeoutMs: 30000
```

### 32. linode

- **What:** Linodes, NodeBalancers, DNS, volumes, LKE.
- **API:** REST at `https://api.linode.com/v4` with Bearer token.
- **Auth:** `apiToken`.
- **Tools:** `linode_list_instances`, `linode_api`.
- **Transport:** REST.

```yaml
id: linode-main
enabled: true
label: "Linode"
apiToken: change-me-token
timeoutMs: 30000
```

### 33. aws

- **What:** EC2, Route53, S3, IAM read-only — the big three for infra Q&A.
- **API:** SigV4-signed REST per service; scoped IAM user or role.
- **Auth:** `accessKey`, `secretKey`, `region` (+ optional `sessionToken`).
- **Tools:** `aws_list_instances`, `aws_api` (+ curated `aws_ec2_ls`, `aws_route53_ls`).
- **Transport:** Special — SigV4 signing helper shared with the MinIO module.

```yaml
id: aws-main
enabled: true
label: "AWS"
accessKey: AKIA…
secretKey: change-me-secret
region: eu-central-1
timeoutMs: 30000
```

### 34. ovhcloud

- **What:** VPS, dedicated servers, IP failover, DNS, domains (huge API surface).
- **API:** REST at `https://eu.api.ovh.com/1.0` with OVH signature (method+url+body+timestamp+appSecret).
- **Auth:** `endpoint`, `appKey`, `appSecret`, `consumerKey`.
- **Tools:** `ovh_list_instances`, `ovh_api`.
- **Transport:** Special — OVH request signature (deterministic SHA1/hmac, easy in Go).

```yaml
id: ovh-main
enabled: true
label: "OVHcloud"
endpoint: https://eu.api.ovh.com/1.0
appKey: change-me
appSecret: change-me
consumerKey: change-me
timeoutMs: 30000
```

### 35. contabo

- **What:** VPS instances, snapshots, storage.
- **API:** REST at `https://api.contabo.com/v1` with OAuth2 client-credentials token (auto-refresh).
- **Auth:** `clientId`, `clientSecret`, `apiUser`, `apiVersion` header.
- **Tools:** `contabo_list_instances`, `contabo_api`.
- **Transport:** REST (OAuth2 client-credentials flow with token caching).

```yaml
id: contabo-main
enabled: true
label: "Contabo"
clientId: change-me
clientSecret: change-me
apiUser: change-me
timeoutMs: 30000
```

### 36. scaleway

- **What:** Instances, K8s (Kapsule), DNS, storage, serverless.
- **API:** REST at `https://api.scaleway.com` with `X-Auth-Token`.
- **Auth:** `secretKey` (+ optional `organizationId`).
- **Tools:** `scaleway_list_instances`, `scaleway_api`.
- **Transport:** REST.

```yaml
id: scaleway-main
enabled: true
label: "Scaleway"
secretKey: change-me-secret-key
organizationId: change-me-org-id
timeoutMs: 30000
```

## Observability

### 37. grafana

- **What:** Dashboards, alert rules, Prometheus/Loki queries through datasources, annotations.
- **Why:** "Why was the NAS slow last night?" in one place. Official MCP server exists as reference for tool design.
- **API:** REST at `/api` with a Service Account token (Viewer role enough for reads).
- **Auth:** `baseUrl`, `apiToken`.
- **Tools:** `grafana_list_instances`, `grafana_api` (+ curated `grafana_query_prom`, `grafana_query_loki`, `grafana_alerts`).
- **Transport:** REST.

```yaml
id: grafana-main
enabled: true
label: "Grafana"
baseUrl: https://grafana.example.com/api
apiToken: change-me-sa-token
timeoutMs: 30000
```

### 38. prometheus

- **What:** PromQL instant/range queries, targets, rules, alerts.
- **Why:** Direct metrics access without Grafana in the path; pairs with alertmanager.
- **API:** REST at `/api/v1` — usually no auth; if behind a proxy, basic/bearer.
- **Auth:** `baseUrl` (+ optional `username`/`password` or `token`).
- **Tools:** `prom_list_instances`, `prom_api` (+ curated `prom_query`, `prom_series`).
- **Transport:** REST.

```yaml
id: prom-main
enabled: true
label: "Prometheus"
baseUrl: http://192.0.2.9:9090/api/v1
timeoutMs: 30000
```

### 39. loki

- **What:** LogQL queries, labels, series.
- **Why:** Log triage from the AI without opening Grafana.
- **API:** REST at `/loki/api/v1` (`query_range`, `labels`, `series`).
- **Auth:** `baseUrl` (+ optional auth like Prometheus).
- **Tools:** `loki_list_instances`, `loki_api` (+ curated `loki_query`).
- **Transport:** REST.

```yaml
id: loki-main
enabled: true
label: "Loki"
baseUrl: http://192.0.2.9:3100/loki/api/v1
timeoutMs: 30000
```

### 40. alertmanager

- **What:** Active alerts, silences, receivers.
- **Why:** "Mute this alert for 2h" without the UI; completes the Prometheus pair.
- **API:** REST v2 at `/api/v2`.
- **Auth:** `baseUrl` (+ optional auth).
- **Tools:** `am_list_instances`, `am_api` (+ curated `am_alerts`, `am_silence`).
- **Transport:** REST.

```yaml
id: am-main
enabled: true
label: "Alertmanager"
baseUrl: http://192.0.2.9:9093/api/v2
timeoutMs: 30000
```

### 41. uptime-kuma

- **What:** Monitors, heartbeats/status, maintenance windows, status pages.
- **Why:** The de-facto homelab uptime tracker.
- **API:** v1: REST+Socket.IO; **v2 (2026): Socket.IO-first**. Read-only first.
- **Auth:** `baseUrl`, `username`, `password` (or JWT for 2FA accounts).
- **Tools:** `kuma_list_instances`, `kuma_status`, `kuma_api`.
- **Transport:** Special — Socket.IO client (a Go socket.io lib or hand-rolled engine.io frames; keep v2-only to avoid dual-protocol work).

```yaml
id: kuma-main
enabled: true
label: "Uptime Kuma"
baseUrl: http://192.0.2.10:3001
username: mcp
password: change-me-password
timeoutMs: 30000
```

### 42. zabbix

- **What:** Hosts, triggers, problems, host groups, maintenance.
- **Why:** If monitoring came from Zabbix instead of Prometheus stack.
- **API:** JSON-RPC at `/api_jsonrpc.php` with `Authorization: Bearer <token>` (API token or user.login).
- **Auth:** `baseUrl`, `apiToken` (or username/password).
- **Tools:** `zabbix_list_instances`, `zabbix_api`.
- **Transport:** REST (JSON-RPC envelope; easy mapping in the `_api` tool).

```yaml
id: zabbix-main
enabled: true
label: "Zabbix"
baseUrl: https://zabbix.example.com/api_jsonrpc.php
apiToken: change-me-token
timeoutMs: 30000
```

## Security / Identity / Secrets

### 43. vault

- **What:** KV secrets read/write, PKI issue certs, mounts, policies.
- **Why:** The AI can pull a one-off DB credential or issue a cert without you copying secrets.
- **API:** REST at `/v1` with `X-Vault-Token`.
- **Auth:** `baseUrl`, `token`.
- **Tools:** `vault_list_instances`, `vault_api` (+ curated `vault_read`, `vault_write`, `vault_issue_pki`).
- **Transport:** REST.

```yaml
id: vault-main
enabled: true
label: "Vault"
baseUrl: https://vault.example.com/v1
token: hvs.change-me
timeoutMs: 30000
```

### 44. authentik

- **What:** Applications, providers, users, groups, flows, events.
- **Why:** SSO partner for the reverse-proxy modules (forward-auth wiring).
- **API:** REST at `/api/v3` with Bearer token (token created per user/service-account).
- **Auth:** `baseUrl`, `apiToken`.
- **Tools:** `authentik_list_instances`, `authentik_api`.
- **Transport:** REST.

```yaml
id: authentik-main
enabled: true
label: "Authentik"
baseUrl: https://auth.example.com/api/v3
apiToken: change-me-token
timeoutMs: 30000
```

### 45. keycloak

- **What:** Realms, clients, users, roles, groups (Admin REST).
- **Auth:** `baseUrl`, realm admin credentials or a service-account client (client-credentials OAuth2, token cached).
- **Tools:** `keycloak_list_instances`, `keycloak_api`.
- **Transport:** REST (OAuth2 flow shared with Contabo).

```yaml
id: keycloak-main
enabled: true
label: "Keycloak"
baseUrl: https://kc.example.com
realm: master
clientId: argo-mcp
clientSecret: change-me-secret
timeoutMs: 30000
```

### 46. crowdsec

- **What:** Decisions (bans), alerts, scenarios, bouncers via the Local API.
- **Why:** "Which IPs got banned today and why?" — network security visibility next to OPNsense.
- **API:** REST at `/v1` with a machine/token key (`cscli lapi key add`).
- **Auth:** `baseUrl`, `apiKey`.
- **Tools:** `crowdsec_list_instances`, `crowdsec_api`.
- **Transport:** REST.

```yaml
id: crowdsec-main
enabled: true
label: "CrowdSec LAPI"
baseUrl: http://192.0.2.1:8080/v1
apiKey: change-me-lapi-key
timeoutMs: 10000
```

### 47. wazuh

- **What:** Agents, vulnerability detections, FIM alerts, rules.
- **Why:** Host security posture readout from the AI.
- **API:** REST at Wazuh server `:55000` with basic auth (WUI/API user).
- **Auth:** `baseUrl`, `username`, `password`.
- **Tools:** `wazuh_list_instances`, `wazuh_api`.
- **Transport:** REST.

```yaml
id: wazuh-main
enabled: true
label: "Wazuh"
baseUrl: https://192.0.2.7:55000
username: mcp
password: change-me-password
tlsInsecure: true
timeoutMs: 30000
```

## CI / Automation / Smart Home

### 48. github

- **What:** Repos, Actions runs/workflows, releases, packages (GHCR), issues, PRs.
- **Why:** You already publish argo-mcp and neo-mirror to GHCR; this module closes the loop with GitLab/Gitea modules.
- **API:** REST at `https://api.github.com` with `Authorization: Bearer <PAT>` (+ `Accept: application/vnd.github+json`).
- **Auth:** `apiToken` (fine-grained PAT, read-only first) — no baseUrl needed.
- **Tools:** `github_list_instances`, `github_api`.
- **Transport:** REST.

```yaml
id: github-main
enabled: true
label: "GitHub"
apiToken: github_pat_change-me
timeoutMs: 30000
```

### 49. n8n

- **What:** Workflows, executions, trigger via webhook, credentials (metadata only).
- **Why:** The automation hub — AI can start a workflow and read its result.
- **API:** REST at `/api/v1` with `X-N8N-API-KEY` (Settings → API).
- **Auth:** `baseUrl`, `apiKey`.
- **Tools:** `n8n_list_instances`, `n8n_api` (+ curated `n8n_run_workflow`).
- **Transport:** REST.

```yaml
id: n8n-main
enabled: true
label: "n8n"
baseUrl: https://n8n.example.com/api/v1
apiKey: change-me-api-key
timeoutMs: 30000
```

### 50. home-assistant

- **What:** Entities/states, services calls, automations, templates, logs.
- **Why:** The smart-home leg of the homelab; Long-Lived Token makes it trivial.
- **API:** REST at `/api` with `Authorization: Bearer <token>` (Profile → Long-Lived Access Tokens). WebSocket API exists for richer eventing later.
- **Auth:** `baseUrl`, `apiToken`.
- **Tools:** `hass_list_instances`, `hass_api` (+ curated `hass_states`, `hass_call_service`).
- **Transport:** REST (WebSocket optional later).

```yaml
id: hass-home
enabled: true
label: "Home Assistant"
baseUrl: http://192.0.2.11:8123/api
apiToken: change-me-long-lived-token
timeoutMs: 30000
```

## Hosting Panels

### 51. cpanel

- **What:** A cPanel/WHM hosting account — files, databases (MySQL/Postgres), email accounts, DNS zones, cron jobs, SSL, subdomains/addon domains, backups, bandwidth/usage stats.
- **Why:** Classic shared-hosting admin without the web UI: "create a DB and user, point subdomain X at folder Y, set a cron" in a couple of calls.
- **API:**
  - **UAPI (per-account):** `https://<domain>:2083/execute/<Module>/<Function>` with `Authorization: cpanel <user>:<api_token>` (cPanel → Manage API Tokens). Scoped per account — the safe default.
  - **WHM API 1 (reseller/root):** `https://<host>:2087/json-api/<function>` with `hash` auth (WHM → Setup Remote Access Key) or an API token — full server control, use only if you really manage the box.
  - Same functions, two surfaces: UAPI is account-scoped, WHM API 1 is server-scoped.
- **Auth (YAML):**
  - Account mode: `baseUrl` (e.g. `https://example.com:2083`), `username`, `apiToken`.
  - WHM mode: `baseUrl` (e.g. `https://host.example.com:2087`), `username` (`root` or reseller), `apiToken` or `accessHash`.
- **Tools:** `cpanel_list_instances`, `cpanel_api` (+ curated `cpanel_dbs`, `cpanel_dns`, `cpanel_cron`, `cpanel_ssl`).
- **Transport:** REST (JSON; UAPI `execute/` paths, WHM `json-api/` paths — one client, two prefixes).
- **Account-mode YAML:**

```yaml
id: cpanel-example
enabled: true
label: "cPanel example.com"
baseUrl: https://example.com:2083
username: userex1
apiToken: change-me-cpanel-api-token
timeoutMs: 30000
```

- **WHM-mode YAML:**

```yaml
id: whm-main
enabled: true
label: "WHM root"
baseUrl: https://host.example.com:2087
username: root
apiToken: change-me-whm-token
# accessHash: change-me-remote-access-key   # alternative to apiToken
timeoutMs: 30000
```

---

## Generic

### 52. http

- **What:** A generic REST adapter — any API with a base URL and static headers becomes a module instance without writing Go code.
- **Why:** Highest value per line of code: dozens of small services (internal tools, webhooks, lesser-known SaaS) get covered by YAML alone.
- **API:** Whatever the target exposes; the gateway forwards `method`, `path`, `query`, `body`.
- **Auth:** `baseUrl`, `headers` map (e.g. `Authorization`, `X-API-Key`), optional `basicAuth`, optional `allowedMethods` / `allowedPathPrefixes`.
- **Tools:** `http_list_instances`, `http_api`.
- **Transport:** REST (reuses `internal/upstream` as-is).

```yaml
id: http-internal-tool
enabled: true
label: "Internal tool API"
baseUrl: https://tool.example.com/api
headers:
  Authorization: "Bearer change-me-token"
  X-Tenant: "main"
# basicAuth:
#   username: mcp
#   password: change-me
allowedMethods: [GET, POST]
allowedPathPrefixes: ["/v1/"]
timeoutMs: 30000
```

## Xray / VPN Panels

### 53. 3x-ui

- **What:** Inbounds, clients (add/remove/enable), per-client traffic and expiry, traffic reset, online clients, server status (MHSanaei/3x-ui).
- **Why:** Manage panel users and quotas from chat instead of the web UI.
- **API:** `POST /login` (form `username`, `password`) sets a session cookie; then `/panel/api/inbounds/list`, `/panel/api/inbounds/addClient`, `/panel/api/inbounds/getClientTraffics/{email}`, `/panel/api/inbounds/resetAllClientTraffics/{id}`, `/panel/api/inbounds/onlines`. Prefix with the panel's custom `webBasePath` if set.
- **Auth:** `baseUrl` (including `webBasePath`), `username`, `password`.
- **Tools:** `3xui_list_instances`, `3xui_api` (+ curated `3xui_clients`, `3xui_add_client`, `3xui_traffic`).
- **Transport:** REST (session-cookie login; re-login on 401/redirect to login page).

```yaml
id: 3xui-de-1
enabled: true
label: "3x-ui DE #1"
baseUrl: https://panel.example.com:2053/secretpath
username: admin
password: change-me-password
timeoutMs: 30000
```

### 54. marzban

- **What:** Users (create, renew, reset usage, revoke subscription), nodes, inbounds, system stats, subscription links.
- **Why:** Marzban-family panels (Marzban, PasarGuard, Marzneshin) share most of the API — one module with a `flavor` switch covers all three.
- **API:** `POST /api/admin/token` (form `username`, `password`) returns a JWT; then `/api/users`, `/api/user/{username}`, `/api/nodes`, `/api/system`, `/api/inbounds`.
- **Auth:** `baseUrl`, `username`, `password`, optional `flavor: marzban|pasarguard|marzneshin`.
- **Tools:** `marzban_list_instances`, `marzban_api` (+ curated `marzban_users`, `marzban_user_usage`).
- **Transport:** REST (JWT login + auto refresh on 401).

```yaml
id: marzban-main
enabled: true
label: "Marzban main"
baseUrl: https://marzban.example.com
username: admin
password: change-me-password
flavor: marzban
timeoutMs: 30000
```

### 55. remnawave

- **What:** Users, nodes, hosts, inbounds, subscription settings, bandwidth stats.
- **API:** REST under `/api` with `Authorization: Bearer <api-token>` (generated in panel settings).
- **Auth:** `baseUrl`, `apiToken`.
- **Tools:** `remnawave_list_instances`, `remnawave_api`.
- **Transport:** REST.

```yaml
id: remnawave-main
enabled: true
label: "Remnawave"
baseUrl: https://remna.example.com/api
apiToken: change-me-api-token
timeoutMs: 30000
```

### 56. hiddify

- **What:** Users, usage, expiry, admin info, server status (Hiddify Manager API v2).
- **API:** REST under `/<admin_proxy_path>/api/v2/admin/...` with header `Hiddify-API-Key: <admin-uuid>`.
- **Auth:** `baseUrl` (including the admin proxy path), `apiKey`.
- **Tools:** `hiddify_list_instances`, `hiddify_api`.
- **Transport:** REST.

```yaml
id: hiddify-main
enabled: true
label: "Hiddify"
baseUrl: https://hiddify.example.com/change-me-proxy-path
apiKey: change-me-admin-uuid
timeoutMs: 30000
```

### 57. s-ui

- **What:** sing-box panel (same author as 3x-ui): inbounds, clients, traffic.
- **API:** REST with session login (similar shape to 3x-ui); verify endpoints against the installed version before pinning tools.
- **Auth:** `baseUrl`, `username`, `password`.
- **Tools:** `sui_list_instances`, `sui_api`.
- **Transport:** REST (session-cookie login, shared helper with 3x-ui).

```yaml
id: sui-main
enabled: true
label: "S-UI"
baseUrl: https://sui.example.com:2095/app
username: admin
password: change-me-password
timeoutMs: 30000
```

### 58. xray-core

- **What:** Talk to Xray core directly — add/remove users on an inbound, query per-user and per-inbound traffic stats, without any panel.
- **Why:** Works on bare Xray installs and on nodes behind any panel.
- **API:** gRPC on the `api` inbound (e.g. `127.0.0.1:10085`): `HandlerService` (`AlterInbound` with add/remove user ops) and `StatsService` (`QueryStats`, `GetStats`). Go types come from `github.com/xtls/xray-core/app/proxyman/command` and `app/stats/command`.
- **Auth:** `address` only (bind the API inbound to localhost or a private network).
- **Tools:** `xray_list_instances`, `xray_stats`, `xray_add_user`, `xray_remove_user`.
- **Transport:** Special — gRPC (already in `go.mod`).

```yaml
id: xray-node-1
enabled: true
label: "Xray node #1"
address: 192.0.2.40:10085
timeoutMs: 10000
```

### 59. outline

- **What:** Outline VPN servers: access keys (create, rename, delete, data limit), transfer metrics, server info.
- **API:** Management API at the secret `apiUrl` (e.g. `https://203.0.113.50:12345/<secret>`): `/access-keys`, `/metrics/transfer`, `/server`. The server uses a self-signed cert identified by `certSha256`.
- **Auth:** `apiUrl` (contains the secret), `certSha256` (pin the cert instead of `tlsInsecure`).
- **Tools:** `outline_list_instances`, `outline_api`.
- **Transport:** REST (with cert pinning).

```yaml
id: outline-main
enabled: true
label: "Outline"
apiUrl: https://203.0.113.50:12345/change-me-secret
certSha256: CHANGE-ME-CERT-SHA256
timeoutMs: 30000
```

## Messaging / Social

### 60. telegram-bot

- **What:** Send messages/files, manage channels and groups (pin, ban, invite links), read updates, edit posts.
- **Why:** Also doubles as a notification channel for every other module (alerts, deploy results).
- **API:** `https://api.telegram.org/bot<token>/<method>` (`sendMessage`, `sendDocument`, `getUpdates`, `getChat`, `banChatMember`, …).
- **Auth:** `botToken`, optional `baseUrl` override. **Bale** is Bot-API compatible at `https://tapi.bale.ai/bot<token>/` — same module, different `baseUrl`. **Eitaa** uses Eitaayar (`https://eitaayar.ir/api/<token>/sendMessage`) — small subset, can be a `flavor`.
- **Tools:** `telegram_list_instances`, `telegram_api` (+ curated `telegram_send`, `telegram_updates`).
- **Transport:** REST.

```yaml
id: tg-ops-bot
enabled: true
label: "Ops bot"
botToken: "123456:change-me"
# baseUrl: https://tapi.bale.ai      # for Bale
defaultChatId: "-1001234567890"
timeoutMs: 30000
```

### 61. telegram-user

- **What:** A real user account: read chats and channels, search messages, download media, post as the user.
- **Why:** Reaches what bots can't (channels you're only a member of, history search).
- **API:** MTProto via `github.com/gotd/td`. `apiId` / `apiHash` from my.telegram.org. First login needs a phone code — do it once out-of-band with a small CLI that writes the session file; the module only loads the session.
- **Auth:** `apiId`, `apiHash`, `sessionFile` (stays local, git-ignored).
- **Tools:** `tguser_list_instances`, `tguser_dialogs`, `tguser_history`, `tguser_search`, `tguser_send`, `tguser_download`.
- **Transport:** Special — MTProto client with a persistent connection.

```yaml
id: tguser-main
enabled: true
label: "Telegram user"
apiId: 1234567
apiHash: change-me-api-hash
sessionFile: tguser-main.session
timeoutMs: 60000
```

### 62. x

- **What:** Search posts, user timelines, post/reply, DMs, lists (X / Twitter API v2).
- **API:** `https://api.x.com/2` — app-only Bearer token for reads; OAuth 2.0 user context (PKCE, refresh token) for posting and DMs. Available endpoints depend on the account's API tier.
- **Auth:** `bearerToken` and/or `clientId`, `clientSecret`, `refreshToken`.
- **Tools:** `x_list_instances`, `x_api` (+ curated `x_search`, `x_post`).
- **Transport:** REST (OAuth2 refresh helper).

```yaml
id: x-main
enabled: true
label: "X account"
bearerToken: change-me-bearer
# clientId: change-me
# clientSecret: change-me
# refreshToken: change-me
timeoutMs: 30000
```

### 63. instagram

- **What:** Media list, publish posts/reels/stories, comments, insights, DMs (business/creator accounts).
- **API:** Instagram Graph API at `https://graph.facebook.com/<version>/<ig-user-id>/...` (Facebook-login flavor) or `https://graph.instagram.com` (Instagram-login flavor). Long-lived tokens last ~60 days and must be refreshed.
- **Auth:** `accessToken`, `igUserId`, optional `flavor`.
- **Tools:** `instagram_list_instances`, `instagram_api` (+ curated `instagram_media`, `instagram_insights`).
- **Transport:** REST (token refresh before expiry).

```yaml
id: ig-main
enabled: true
label: "Instagram business"
igUserId: "17841400000000000"
accessToken: change-me-long-lived-token
timeoutMs: 30000
```

### 64. youtube

- **What:** Channel/video/playlist metadata, search, comments, analytics; uploads and edits with OAuth.
- **API:** Data API v3 at `https://www.googleapis.com/youtube/v3` — `key=` for public reads, OAuth (refresh token) for channel writes. Quota is 10,000 units/day by default (search = 100 units). Optional companion: a `yt-dlp` tool for metadata/download.
- **Auth:** `apiKey` and/or `clientId`, `clientSecret`, `refreshToken`.
- **Tools:** `youtube_list_instances`, `youtube_api` (+ curated `youtube_search`, `youtube_video`).
- **Transport:** REST (Google OAuth refresh helper, shared with Google Workspace).

```yaml
id: yt-main
enabled: true
label: "YouTube"
apiKey: change-me-api-key
# clientId: change-me
# clientSecret: change-me
# refreshToken: change-me
timeoutMs: 30000
```

### 65. whatsapp-cloud

- **What:** Send template/text/media messages, read message status, manage templates (WhatsApp Business Cloud API).
- **API:** `https://graph.facebook.com/<version>/<phone-number-id>/messages` with `Authorization: Bearer <token>`.
- **Auth:** `accessToken`, `phoneNumberId`, `wabaId`.
- **Tools:** `whatsapp_list_instances`, `whatsapp_api` (+ curated `whatsapp_send`).
- **Transport:** REST.

```yaml
id: wa-main
enabled: true
label: "WhatsApp Business"
phoneNumberId: "100000000000000"
wabaId: "100000000000001"
accessToken: change-me-system-user-token
timeoutMs: 30000
```

### 66. discord

- **What:** Guilds, channels, messages, roles, members, webhooks.
- **API:** `https://discord.com/api/v10` with `Authorization: Bot <token>`.
- **Auth:** `botToken`.
- **Tools:** `discord_list_instances`, `discord_api` (+ curated `discord_send`).
- **Transport:** REST (respect per-route rate-limit headers).

```yaml
id: discord-main
enabled: true
label: "Discord bot"
botToken: change-me-bot-token
timeoutMs: 30000
```

### 67. slack

- **What:** Channels, messages, threads, users, files.
- **API:** `https://slack.com/api/<method>` with `Authorization: Bearer xoxb-…` (bot) or `xoxp-…` (user).
- **Auth:** `token`.
- **Tools:** `slack_list_instances`, `slack_api` (+ curated `slack_send`, `slack_history`).
- **Transport:** REST.

```yaml
id: slack-main
enabled: true
label: "Slack workspace"
token: xoxb-change-me
timeoutMs: 30000
```

### 68. mattermost

- **What:** Teams, channels, posts, users (self-hosted Slack alternative).
- **API:** `/api/v4` with `Authorization: Bearer <personal-access-token>`.
- **Auth:** `baseUrl`, `token`.
- **Tools:** `mattermost_list_instances`, `mattermost_api`.
- **Transport:** REST.

```yaml
id: mm-main
enabled: true
label: "Mattermost"
baseUrl: https://chat.example.com/api/v4
token: change-me-pat
timeoutMs: 30000
```

### 69. reddit

- **What:** Subreddit listings, search, post/comment, inbox.
- **API:** OAuth2 at `https://oauth.reddit.com` (script app: client id/secret + username/password grant). A descriptive `User-Agent` is required.
- **Auth:** `clientId`, `clientSecret`, `username`, `password`, `userAgent`.
- **Tools:** `reddit_list_instances`, `reddit_api`.
- **Transport:** REST (OAuth2 password grant + token cache).

```yaml
id: reddit-main
enabled: true
label: "Reddit"
clientId: change-me
clientSecret: change-me
username: change-me
password: change-me
userAgent: "argo-mcp/1.0 by change-me"
timeoutMs: 30000
```

### 70. mastodon

- **What:** Timelines, post/boost/reply, notifications, search (any Mastodon-compatible instance).
- **API:** `/api/v1` and `/api/v2` with `Authorization: Bearer <access-token>` (Preferences → Development → New application).
- **Auth:** `baseUrl`, `accessToken`.
- **Tools:** `mastodon_list_instances`, `mastodon_api`.
- **Transport:** REST.

```yaml
id: mastodon-main
enabled: true
label: "Mastodon"
baseUrl: https://mastodon.example.com
accessToken: change-me-token
timeoutMs: 30000
```

### 71. bluesky

- **What:** Feed, post, reply, search, follows (AT Protocol).
- **API:** XRPC at `https://bsky.social/xrpc/` — `com.atproto.server.createSession` with handle + **app password** returns `accessJwt`/`refreshJwt`; then `app.bsky.feed.*`, `com.atproto.repo.createRecord`.
- **Auth:** `service` (PDS URL), `handle`, `appPassword`.
- **Tools:** `bluesky_list_instances`, `bluesky_api`.
- **Transport:** REST (session + refresh JWT).

```yaml
id: bsky-main
enabled: true
label: "Bluesky"
service: https://bsky.social
handle: change-me.bsky.social
appPassword: change-me-app-password
timeoutMs: 30000
```

## File Transfer / Storage

### 72. ftp

- **What:** List, upload, download, delete, rename, mkdir on FTP / FTPS servers (shared hosting, legacy appliances, cameras).
- **API:** FTP protocol via `github.com/jlaffaye/ftp`. Explicit TLS (`AUTH TLS`) or implicit FTPS on 990.
- **Auth:** `host`, `port`, `user`, `password`, `tls: none|explicit|implicit`, optional `tlsInsecure`, optional `rootDir` jail.
- **Tools:** `ftp_list_instances`, `ftp_ls`, `ftp_get`, `ftp_put`, `ftp_rm`, `ftp_mv`.
- **Transport:** Special — FTP control + passive data connections. Cap transfer size; return small files inline, larger ones as a path on the gateway volume.
- **Note:** SFTP is covered by the `ssh` module (29) — same host/user/key-or-password config.

```yaml
id: ftp-host-1
enabled: true
label: "Hosting FTP"
host: ftp.example.com
port: 21
user: change-me
password: change-me-password
tls: explicit
rootDir: /public_html
timeoutMs: 30000
```

### 73. webdav

- **What:** Files over WebDAV; with `flavor: nextcloud` also OCS API (shares, users, apps).
- **API:** WebDAV `PROPFIND`/`GET`/`PUT`/`MOVE`/`DELETE` (Nextcloud: `/remote.php/dav/files/<user>/`); OCS at `/ocs/v2.php/...` with header `OCS-APIRequest: true`.
- **Auth:** `baseUrl`, `username`, `password` (Nextcloud app password).
- **Tools:** `webdav_list_instances`, `webdav_ls`, `webdav_get`, `webdav_put`, `webdav_api`.
- **Transport:** REST + WebDAV verbs (the generic client must allow custom methods).

```yaml
id: nextcloud-main
enabled: true
label: "Nextcloud"
baseUrl: https://cloud.example.com
username: change-me
password: change-me-app-password
flavor: nextcloud
timeoutMs: 60000
```

### 74. rclone

- **What:** One module, 70+ storage backends (Google Drive, OneDrive, S3, Mega, B2, SFTP, …) via `rclone rcd`.
- **API:** rclone remote-control API: `POST /operations/list`, `/operations/copyfile`, `/sync/copy`, `/core/stats`, `/job/status`, `/config/listremotes`.
- **Auth:** `baseUrl`, `username`, `password` (`--rc-user`/`--rc-pass`).
- **Tools:** `rclone_list_instances`, `rclone_api` (+ curated `rclone_ls`, `rclone_copy`).
- **Transport:** REST (JSON POST).

```yaml
id: rclone-main
enabled: true
label: "rclone rcd"
baseUrl: http://192.0.2.20:5572
username: mcp
password: change-me-password
timeoutMs: 60000
```

## Network Devices

### 75. cisco

- **What:** Cisco IOS / IOS-XE / NX-OS: `show` commands (interfaces, routes, ARP, MAC table, logs), and config via RESTCONF on IOS-XE.
- **API (two modes):**
  - **CLI over SSH:** reuse the `ssh` module (29) with `deviceType: cisco_ios` — handles enable mode, prompt detection, and `terminal length 0` paging. The same switch covers `juniper_junos`, `huawei_vrp`, `mikrotik_routeros` (CLI), `fortinet`, etc. (netmiko-style).
  - **RESTCONF (IOS-XE 16.x+):** `https://<host>/restconf/data/...` with basic auth and `Accept: application/yang-data+json`.
- **Auth:** SSH: `host`, `port`, `user`, `password` or `privateKeyPath`, optional `enablePassword`. RESTCONF: `baseUrl`, `username`, `password`.
- **Tools:** `cisco_list_instances`, `cisco_show` (allowlisted CLI), `cisco_restconf`.
- **Transport:** SSH interactive shell (special) or REST.

```yaml
id: cisco-core-sw
enabled: true
label: "Core switch"
mode: ssh              # ssh | restconf
host: 192.0.2.30
port: 22
user: mcp
password: change-me-password
enablePassword: change-me-enable
deviceType: cisco_ios
allowedCommands:
  - "show *"
timeoutMs: 30000
```

### 76. meraki

- **What:** Cisco Meraki cloud: organizations, networks, devices, clients, uplink status, firewall rules.
- **API:** `https://api.meraki.com/api/v1` with `Authorization: Bearer <api-key>`.
- **Auth:** `apiKey`.
- **Tools:** `meraki_list_instances`, `meraki_api`.
- **Transport:** REST (honor `Retry-After` on 429).

```yaml
id: meraki-main
enabled: true
label: "Meraki"
apiKey: change-me-api-key
timeoutMs: 30000
```

### 77. fortigate

- **What:** Firewall policies, addresses, VPN tunnels, interfaces, sessions, system status.
- **API:** `https://<host>/api/v2/cmdb/...` (config) and `/api/v2/monitor/...` (live state) with `Authorization: Bearer <api-key>` from a REST API admin (trusted hosts restricted).
- **Auth:** `baseUrl`, `apiKey`, optional `vdom`.
- **Tools:** `fortigate_list_instances`, `fortigate_api`.
- **Transport:** REST.

```yaml
id: fgt-main
enabled: true
label: "FortiGate"
baseUrl: https://192.0.2.31
apiKey: change-me-api-key
vdom: root
tlsInsecure: true
timeoutMs: 30000
```

### 78. juniper

- **What:** Junos routers/switches/SRX: interfaces, routes, BGP, config diff.
- **API:** NETCONF over SSH (port 830, `<get-interface-information/>` RPCs), or the Junos REST API (`/rpc/<rpc-name>`, ports 3000/3443) with basic auth. CLI is also available through `ssh` + `deviceType: juniper_junos`.
- **Auth:** `host`, `port`, `user`, `password` or `privateKeyPath`.
- **Tools:** `juniper_list_instances`, `juniper_rpc`.
- **Transport:** Special — NETCONF (XML over SSH), or REST.

```yaml
id: junos-edge
enabled: true
label: "Junos edge"
host: 192.0.2.32
port: 830
user: mcp
password: change-me-password
timeoutMs: 30000
```

### 79. snmp

- **What:** Read OIDs from any SNMP device — bandwidth counters, uptime, interface status, CPU, printer toner, UPS battery.
- **API:** SNMP v2c (community) or v3 (user + auth/priv) via `github.com/gosnmp/gosnmp`; `get`, `walk`, `bulkwalk`.
- **Auth:** `host`, `port`, `version`, `community` or v3 `user`, `authProtocol`, `authPassword`, `privProtocol`, `privPassword`.
- **Tools:** `snmp_list_instances`, `snmp_get`, `snmp_walk` (+ named OID presets: `ifTable`, `sysUpTime`, `hrStorage`).
- **Transport:** Special — UDP/161.

```yaml
id: snmp-ups
enabled: true
label: "UPS"
host: 192.0.2.33
port: 161
version: v3
user: mcp
authProtocol: SHA
authPassword: change-me-auth
privProtocol: AES
privPassword: change-me-priv
timeoutMs: 5000
```

## Hosting / Billing / Domains

### 80. directadmin

- **What:** Domains, subdomains, email accounts, databases, DNS, SSL, backups (user/reseller/admin level).
- **API:** Legacy `CMD_API_*` endpoints (form-encoded) and the newer JSON API under `/api/...`, both on port 2222 with basic auth using a **login key** (not the main password).
- **Auth:** `baseUrl`, `username`, `loginKey`.
- **Tools:** `directadmin_list_instances`, `directadmin_api`.
- **Transport:** REST.

```yaml
id: da-main
enabled: true
label: "DirectAdmin"
baseUrl: https://host.example.com:2222
username: change-me
loginKey: change-me-login-key
timeoutMs: 30000
```

### 81. plesk

- **What:** Domains, subscriptions, databases, mail, DNS, CLI-equivalent calls.
- **API:** REST `/api/v2` on port 8443 with `X-API-Key` (created with `plesk bin secret_key -c`) or basic auth. `/api/v2/cli/<command>/call` exposes Plesk CLI utilities.
- **Auth:** `baseUrl`, `apiKey`.
- **Tools:** `plesk_list_instances`, `plesk_api`.
- **Transport:** REST.

```yaml
id: plesk-main
enabled: true
label: "Plesk"
baseUrl: https://host.example.com:8443/api/v2
apiKey: change-me-secret-key
timeoutMs: 30000
```

### 82. aapanel

- **What:** Sites, databases, FTP accounts, SSL, cron, system stats (aaPanel / BT panel).
- **API:** Form POST with `request_time` and `request_token = md5(request_time + md5(api_sk))`; caller IP must be in the panel's API whitelist.
- **Auth:** `baseUrl` (panel port, e.g. 7800), `apiKey` (`api_sk`).
- **Tools:** `aapanel_list_instances`, `aapanel_api`.
- **Transport:** REST (per-request signature helper).

```yaml
id: aapanel-main
enabled: true
label: "aaPanel"
baseUrl: https://192.0.2.34:7800
apiKey: change-me-api-sk
timeoutMs: 30000
```

### 83. hestiacp

- **What:** Users, web domains, DNS, mail, databases, cron, backups (HestiaCP / VestaCP family).
- **API:** `POST /api/` on port 8083 with `hash=<access_key>:<secret_key>`, `cmd=v-list-users`, `arg1…`, `returncode=no` — every Hestia CLI command is callable.
- **Auth:** `baseUrl`, `accessKey`, `secretKey`.
- **Tools:** `hestia_list_instances`, `hestia_cmd` (allowlisted `v-*` commands).
- **Transport:** REST (form-encoded).

```yaml
id: hestia-main
enabled: true
label: "HestiaCP"
baseUrl: https://host.example.com:8083/api/
accessKey: change-me-access
secretKey: change-me-secret
allowedCommands: ["v-list-*"]
timeoutMs: 30000
```

### 84. virtualizor

- **What:** VPS lifecycle (list, create, start/stop/restart, rebuild), plans, IP pools, node stats.
- **API:** Admin API at `https://<host>:4085/index.php?act=<action>&api=json&apikey=<key>&apipass=<pass>`; enduser API on 4083.
- **Auth:** `baseUrl`, `apiKey`, `apiPass`.
- **Tools:** `virtualizor_list_instances`, `virtualizor_api`.
- **Transport:** REST (query-string auth).

```yaml
id: virtualizor-main
enabled: true
label: "Virtualizor"
baseUrl: https://192.0.2.35:4085/index.php
apiKey: change-me-key
apiPass: change-me-pass
timeoutMs: 60000
```

### 85. whmcs

- **What:** Clients, products/services, invoices, orders, tickets, domains.
- **API:** `POST /includes/api.php` with `identifier`, `secret`, `action=<GetClients|GetInvoices|…>`, `responsetype=json`. Caller IP must be whitelisted (or use an access key).
- **Auth:** `baseUrl`, `identifier`, `secret`, optional `accessKey`.
- **Tools:** `whmcs_list_instances`, `whmcs_api`.
- **Transport:** REST (form-encoded actions).

```yaml
id: whmcs-main
enabled: true
label: "WHMCS"
baseUrl: https://billing.example.com/includes/api.php
identifier: change-me-identifier
secret: change-me-secret
timeoutMs: 30000
```

### 86. namecheap

- **What:** Domains (list, renew, check), DNS hosts, nameservers.
- **API:** `https://api.namecheap.com/xml.response?ApiUser=…&ApiKey=…&UserName=…&ClientIp=…&Command=namecheap.domains.getList`. `ClientIp` must be whitelisted. Responses are XML.
- **Auth:** `apiUser`, `apiKey`, `username`, `clientIp`.
- **Tools:** `namecheap_list_instances`, `namecheap_api` (XML → JSON in the module).
- **Transport:** REST (XML responses).

```yaml
id: namecheap-main
enabled: true
label: "Namecheap"
apiUser: change-me
apiKey: change-me-api-key
username: change-me
clientIp: 203.0.113.60
timeoutMs: 30000
```

### 87. porkbun

- **What:** Domains, DNS records, SSL bundle retrieval, pricing.
- **API:** `https://api.porkbun.com/api/json/v3/...` — every call is `POST` with JSON body containing `apikey` and `secretapikey`.
- **Auth:** `apiKey`, `secretApiKey`.
- **Tools:** `porkbun_list_instances`, `porkbun_api`.
- **Transport:** REST.

```yaml
id: porkbun-main
enabled: true
label: "Porkbun"
apiKey: pk1_change-me
secretApiKey: sk1_change-me
timeoutMs: 30000
```

## Databases

### 88. postgres

- **What:** Run SQL queries, list schemas/tables, explain plans, check slow queries (`pg_stat_statements`), locks, replication lag.
- **API:** Native protocol via `github.com/jackc/pgx/v5`. Read-only by default: every session runs `SET default_transaction_read_only = on`; `maxRows` caps result size.
- **Auth:** `dsn` (or `host`, `port`, `user`, `password`, `database`, `sslmode`), `readOnly` (default `true`), `maxRows`.
- **Tools:** `postgres_list_instances`, `postgres_query`, `postgres_schema`.
- **Transport:** Special — database driver.

```yaml
id: pg-main
enabled: true
label: "Postgres main"
host: 192.0.2.36
port: 5432
user: mcp_ro
password: change-me-password
database: app
sslmode: prefer
readOnly: true
maxRows: 500
timeoutMs: 15000
```

### 89. mysql

- **What:** Same scope as Postgres for MySQL / MariaDB (processlist, slow queries, table sizes).
- **API:** `github.com/go-sql-driver/mysql`; read-only via `SET SESSION TRANSACTION READ ONLY` plus a read-only DB user.
- **Auth:** `host`, `port`, `user`, `password`, `database`, `readOnly`, `maxRows`.
- **Tools:** `mysql_list_instances`, `mysql_query`, `mysql_schema`.
- **Transport:** Special — database driver.

```yaml
id: mysql-main
enabled: true
label: "MySQL main"
host: 192.0.2.37
port: 3306
user: mcp_ro
password: change-me-password
database: app
readOnly: true
maxRows: 500
timeoutMs: 15000
```

### 90. redis

- **What:** `INFO`, key scan, `GET`/`HGETALL`/`TTL`, memory usage, slowlog, pub/sub peek.
- **API:** `github.com/redis/go-redis/v9` with a command allowlist (no `FLUSH*`, `CONFIG SET`, `KEYS *` on large DBs — use `SCAN`).
- **Auth:** `address`, `username`, `password`, `db`, optional `tls`, `allowedCommands`.
- **Tools:** `redis_list_instances`, `redis_cmd`.
- **Transport:** Special — RESP protocol.

```yaml
id: redis-main
enabled: true
label: "Redis"
address: 192.0.2.38:6379
password: change-me-password
db: 0
allowedCommands: [INFO, SCAN, GET, HGETALL, TTL, TYPE, SLOWLOG, MEMORY]
timeoutMs: 5000
```

### 91. mongodb

- **What:** List databases/collections, `find`, `aggregate`, `countDocuments`, indexes, server status.
- **API:** `go.mongodb.org/mongo-driver/v2`; read-only tools only by default.
- **Auth:** `uri` (`mongodb://` or `mongodb+srv://`), `readOnly`, `maxDocs`.
- **Tools:** `mongo_list_instances`, `mongo_find`, `mongo_aggregate`, `mongo_schema`.
- **Transport:** Special — database driver.

```yaml
id: mongo-main
enabled: true
label: "MongoDB"
uri: mongodb://mcp_ro:change-me@192.0.2.39:27017/?authSource=admin
readOnly: true
maxDocs: 200
timeoutMs: 15000
```

## Email

### 92. mail

- **What:** Read/search mailboxes (IMAP) and send mail (SMTP) for any provider.
- **API:** IMAP via `github.com/emersion/go-imap/v2` (`SEARCH`, `FETCH` headers/body, move, flag); SMTP via `net/smtp` with STARTTLS or implicit TLS.
- **Auth:** `imapHost`, `imapPort`, `smtpHost`, `smtpPort`, `username`, `password` (app password for Gmail/Outlook).
- **Tools:** `mail_list_instances`, `mail_search`, `mail_read`, `mail_send`.
- **Transport:** Special — IMAP + SMTP.

```yaml
id: mail-ops
enabled: true
label: "Ops mailbox"
imapHost: imap.example.com
imapPort: 993
smtpHost: smtp.example.com
smtpPort: 587
username: ops@example.com
password: change-me-app-password
timeoutMs: 30000
```

### 93. mailcow

- **What:** Domains, mailboxes, aliases, quotas, DKIM, queue, logs.
- **API:** `/api/v1/get/...`, `/api/v1/add/...`, `/api/v1/edit/...` with `X-API-Key` (read-only or read-write key; IP allowlist in mailcow UI).
- **Auth:** `baseUrl`, `apiKey`.
- **Tools:** `mailcow_list_instances`, `mailcow_api`.
- **Transport:** REST.

```yaml
id: mailcow-main
enabled: true
label: "mailcow"
baseUrl: https://mail.example.com/api/v1
apiKey: change-me-api-key
timeoutMs: 30000
```

## Media / Downloads

### 94. qbittorrent

- **What:** Torrents (list, add magnet/URL, pause/resume, delete), categories, transfer speeds, limits.
- **API:** WebUI API v2: `POST /api/v2/auth/login` (form) returns `SID` cookie; then `/api/v2/torrents/info`, `/api/v2/torrents/add`, `/api/v2/transfer/info`.
- **Auth:** `baseUrl`, `username`, `password`.
- **Tools:** `qbit_list_instances`, `qbit_api` (+ curated `qbit_add`, `qbit_list`).
- **Transport:** REST (session-cookie login).

```yaml
id: qbit-main
enabled: true
label: "qBittorrent"
baseUrl: http://192.0.2.41:8080
username: admin
password: change-me-password
timeoutMs: 30000
```

### 95. aria2

- **What:** Add HTTP/FTP/magnet downloads, list active/waiting/stopped, pause/remove, global stats.
- **Why:** Pairs directly with `30nama_downloads` — hand the returned links straight to aria2.
- **API:** JSON-RPC at `/jsonrpc`; secret passed as the first param `"token:<secret>"`; methods `aria2.addUri`, `aria2.tellActive`, `aria2.tellStatus`, `aria2.getGlobalStat`.
- **Auth:** `baseUrl`, `secret`.
- **Tools:** `aria2_list_instances`, `aria2_rpc` (+ curated `aria2_add`, `aria2_active`).
- **Transport:** REST (JSON-RPC envelope).

```yaml
id: aria2-main
enabled: true
label: "aria2"
baseUrl: http://192.0.2.42:6800/jsonrpc
secret: change-me-rpc-secret
timeoutMs: 30000
```

### 96. jellyfin

- **What:** Libraries, items, sessions (now playing), users, scheduled tasks, library scan.
- **API:** REST with header `Authorization: MediaBrowser Token="<api-key>"` (or `X-Emby-Token`). API key from Dashboard → API Keys. Emby uses the same shape; Plex uses `X-Plex-Token`.
- **Auth:** `baseUrl`, `apiKey`, optional `flavor: jellyfin|emby|plex`.
- **Tools:** `jellyfin_list_instances`, `jellyfin_api`.
- **Transport:** REST.

```yaml
id: jellyfin-main
enabled: true
label: "Jellyfin"
baseUrl: http://192.0.2.43:8096
apiKey: change-me-api-key
flavor: jellyfin
timeoutMs: 30000
```

### 97. arr

- **What:** Sonarr / Radarr / Lidarr / Prowlarr — series/movies, queue, calendar, history, indexers, manual search.
- **API:** `/api/v3` (Sonarr, Radarr) or `/api/v1` (Prowlarr, Lidarr) with header `X-Api-Key`.
- **Auth:** `baseUrl`, `apiKey`, `flavor: sonarr|radarr|lidarr|prowlarr`.
- **Tools:** `arr_list_instances`, `arr_api`.
- **Transport:** REST.

```yaml
id: radarr-main
enabled: true
label: "Radarr"
baseUrl: http://192.0.2.44:7878/api/v3
apiKey: change-me-api-key
flavor: radarr
timeoutMs: 30000
```

### 98. immich

- **What:** Photo/video assets, albums, search (incl. smart search), server stats, jobs.
- **API:** REST under `/api` with header `x-api-key`.
- **Auth:** `baseUrl`, `apiKey`.
- **Tools:** `immich_list_instances`, `immich_api`.
- **Transport:** REST.

```yaml
id: immich-main
enabled: true
label: "Immich"
baseUrl: https://photos.example.com/api
apiKey: change-me-api-key
timeoutMs: 30000
```

## Productivity / AI / Payments

### 99. google-workspace

- **What:** Drive (files, search, export), Sheets (read/write ranges), Calendar (events), Gmail (search/read/send).
- **API:** Drive v3, Sheets v4, Calendar v3, Gmail v1 under `https://www.googleapis.com/`. Auth via OAuth refresh token (personal account) or a service-account JSON key (Workspace, with domain-wide delegation).
- **Auth:** `clientId`, `clientSecret`, `refreshToken` **or** `serviceAccountFile` + `subject`; `scopes`.
- **Tools:** `gws_list_instances`, `gws_api` (+ curated `gdrive_search`, `gsheets_read`, `gcal_events`).
- **Transport:** REST (Google OAuth helper, shared with YouTube).

```yaml
id: gws-main
enabled: true
label: "Google account"
clientId: change-me.apps.googleusercontent.com
clientSecret: change-me
refreshToken: change-me
scopes:
  - https://www.googleapis.com/auth/drive.readonly
  - https://www.googleapis.com/auth/spreadsheets
timeoutMs: 30000
```

### 100. notion

- **What:** Search, pages, databases (query/create/update), blocks.
- **API:** `https://api.notion.com/v1` with `Authorization: Bearer <integration-secret>` and a pinned `Notion-Version` header. Pages must be shared with the integration.
- **Auth:** `token`, `notionVersion`.
- **Tools:** `notion_list_instances`, `notion_api` (+ curated `notion_search`, `notion_query_db`).
- **Transport:** REST.

```yaml
id: notion-main
enabled: true
label: "Notion"
token: ntn_change-me
notionVersion: "2022-06-28"
timeoutMs: 30000
```

### 101. ollama

- **What:** Local LLM calls (`/api/chat`, `/api/generate`, `/api/embeddings`), model list (`/api/tags`), pull/delete models. With `flavor: openai` it targets any OpenAI-compatible endpoint (vLLM, LM Studio, LiteLLM).
- **Why:** Offload summarization/classification of big tool outputs to a local model.
- **API:** Ollama REST on `:11434` (no auth by default); OpenAI-compatible `/v1/chat/completions` with Bearer key.
- **Auth:** `baseUrl`, optional `apiKey`, `flavor: ollama|openai`, `defaultModel`.
- **Tools:** `llm_list_instances`, `llm_chat`, `llm_api`.
- **Transport:** REST (streaming optional; buffer to a single response for MCP).

```yaml
id: ollama-gpu
enabled: true
label: "Ollama GPU box"
baseUrl: http://192.0.2.45:11434
flavor: ollama
defaultModel: qwen3:14b
timeoutMs: 120000
```

### 102. stripe

- **What:** Customers, payments, charges, subscriptions, invoices, balance, payouts, refunds.
- **API:** `https://api.stripe.com/v1` with `Authorization: Bearer <key>`; form-encoded request bodies. Prefer a **restricted key** (`rk_…`) with read-only scopes.
- **Auth:** `apiKey`.
- **Tools:** `stripe_list_instances`, `stripe_api`.
- **Transport:** REST (form-encoded bodies).

```yaml
id: stripe-main
enabled: true
label: "Stripe"
apiKey: rk_live_change-me
timeoutMs: 30000
```

---

## Priority Roadmap

**Tier 1 — biggest value, trivial with the current upstream pattern (pure REST):**

1. `nginx-proxy-manager` (1)
2. `portainer` (7)
3. `github` (48)
4. `grafana` (37)
5. `prometheus` (38)
6. `opnsense` (13)
7. `adguard-home` (16)
8. `truenas` (24)
9. `proxmox-backup-server` (25)
10. `vault` (43)

**Tier 2 — needs a small client feature first:**

- `docker` (6) — Unix socket HTTP client
- `ssh` (29) — SSH exec client (key + password auth) + command allowlist
- `cpanel` (51) — plain REST on ports 2083/2087 with a custom `Authorization: cpanel <user>:<token>` / `whm <user>:<token>` header
- `unifi` (15), `pihole` (17), `wg-easy` (22), `n8n` (49) — login/session handshake (JWT/SID cookie), one shared helper covers all
- `contabo` (35), `keycloak` (45) — OAuth2 client-credentials helper
- `minio` (27), `aws` (33) — SigV4 signing helper
- `ovhcloud` (34) — OVH signature helper

**Tier 3 — special transports, do last:**

- `uptime-kuma` (41) — Socket.IO
- `openwrt` (23) — ubus JSON-RPC session
- `home-assistant` (50) — REST now; WebSocket events later

**Extended set (52–102) — suggested order:**

- **Tier 1 (pure REST, static auth):** `http` (52), `telegram-bot` (60, Bale/Eitaa via `baseUrl`/`flavor`), `remnawave` (55), `hiddify` (56), `arr` (97), `immich` (98), `jellyfin` (96), `mailcow` (93), `porkbun` (87), `meraki` (76), `fortigate` (77), `plesk` (81), `notion` (100), `stripe` (102), `discord` (66), `slack` (67), `mattermost` (68), `mastodon` (70)
- **Tier 2 (login/session or signature helper):** `3x-ui` (53) + `s-ui` (57) — cookie session; `marzban` (54) — JWT login; `qbittorrent` (94) — SID cookie; `aria2` (95) — JSON-RPC token; `outline` (59) — cert pinning; `bluesky` (71) — session JWT; `aapanel` (82) — md5 signature; `hestiacp` (83), `virtualizor` (84), `whmcs` (85), `directadmin` (80) — form/query auth; `namecheap` (86) — XML; `x` (62), `reddit` (69), `youtube` (64), `google-workspace` (99) — OAuth2 refresh helper; `instagram` (63), `whatsapp-cloud` (65) — Graph API token
- **Tier 3 (special transports):** `xray-core` (58) — gRPC; `ftp` (72); `webdav` (73) — custom HTTP verbs; `rclone` (74); `cisco` (75) / `juniper` (78) — SSH interactive shell + `deviceType`, NETCONF; `snmp` (79) — UDP; `postgres` (88), `mysql` (89), `redis` (90), `mongodb` (91) — DB drivers; `mail` (92) — IMAP/SMTP; `telegram-user` (61) — MTProto; `ollama` (101) — long timeouts/streaming

**Shared helpers that unlock many modules at once:**

- Session-cookie login + auto re-login → 3x-ui, s-ui, qbittorrent, pihole, synology, wg-easy, unifi
- JWT login + refresh → marzban, nginx-proxy-manager, argocd, bluesky
- OAuth2 (client-credentials / refresh-token) → contabo, keycloak, x, reddit, youtube, google-workspace
- Request signing → aws/minio (SigV4), ovhcloud, aapanel
- SSH client (key or password, `deviceType`) → ssh, SFTP, cisco, juniper, huawei
- Read-only DB guard (`readOnly`, `maxRows`, timeouts) → postgres, mysql, redis, mongodb

**Composite cross-module tools (after Tier 1):**

- `expose_service` — Cloudflare DNS + NPM proxy host + cert in one approved plan
- `diagnose_service` — read-only hop-by-hop path check: DNS → proxy → container → upstream health
