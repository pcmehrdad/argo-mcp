package talos

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cosi-project/runtime/pkg/resource"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/siderolabs/talos/pkg/machinery/client"
	clientconfig "github.com/siderolabs/talos/pkg/machinery/client/config"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"gopkg.in/yaml.v3"

	"github.com/pcmehrdad/argo-mcp/internal/configstore"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/proxy"
)

type Credentials struct {
	ID, Label, TalosconfigPath, Context string
	Endpoints, Nodes                    []string
	Timeout                             time.Duration
	Proxy                               string
}

type Public struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Configured  bool     `json:"configured"`
	Context     string   `json:"context,omitempty"`
	Endpoints   []string `json:"endpoints,omitempty"`
	Talosconfig string   `json:"talosconfig"`
}

type fileDoc struct {
	ID          string   `yaml:"id"`
	Enabled     *bool    `yaml:"enabled"`
	Label       string   `yaml:"label"`
	Talosconfig string   `yaml:"talosconfig"`
	TalosConfig string   `yaml:"talosConfig"`
	Context     string   `yaml:"context"`
	Endpoints   []string `yaml:"endpoints"`
	Nodes       []string `yaml:"nodes"`
	TimeoutMs   int      `yaml:"timeoutMs"`
	Proxy       string   `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

type clientCacheEntry struct {
	mu          sync.Mutex
	cli         *client.Client
	mtime       time.Time
	fingerprint string
}

var (
	clientCacheMu sync.Mutex
	clientCache   = map[string]*clientCacheEntry{}
)

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "talos"), 2*time.Second, loadAll)
}

func talosFingerprint(creds Credentials) string {
	return fmt.Sprintf("%s|%s|%v|%v|%s", creds.TalosconfigPath, creds.Context, creds.Endpoints, creds.Nodes, creds.Proxy)
}

func resolvePath(configFile, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || filepath.IsAbs(ref) {
		return ref
	}
	return filepath.Join(filepath.Dir(configFile), ref)
}

func loadAll(dir string) ([]Credentials, error) {
	files, err := configstore.ListYAML(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Credentials, 0, len(files))
	seen := map[string]string{}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			configstore.SkipWarn("talos", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("talos", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("talos", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("talos", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("talos", path, perr)
			continue
		}
		tc := strings.TrimSpace(doc.Talosconfig)
		if tc == "" {
			tc = strings.TrimSpace(doc.TalosConfig)
		}
		if tc == "" {
			configstore.SkipWarn("talos", path, fmt.Errorf("talosconfig path is required (copy ~/.talos/config beside the YAML)"))
			continue
		}
		tcPath := resolvePath(path, tc)
		if _, err := os.Stat(tcPath); err != nil {
			configstore.SkipWarn("talos", path, fmt.Errorf("talosconfig not found: %s", tcPath))
			continue
		}
		timeout := doc.TimeoutMs
		if timeout <= 0 {
			timeout = 60_000
		}
		label := strings.TrimSpace(doc.Label)
		if label == "" {
			label = doc.ID
		}
		ctxName := strings.TrimSpace(doc.Context)
		if ctxName == "" {
			if cfg, err := clientconfig.Open(tcPath); err == nil {
				ctxName = cfg.Context
			}
		}
		seen[doc.ID] = path
		out = append(out, Credentials{
			ID: doc.ID, Label: label, TalosconfigPath: tcPath, Context: ctxName,
			Endpoints: append([]string{}, doc.Endpoints...), Nodes: append([]string{}, doc.Nodes...),
			Timeout: time.Duration(timeout) * time.Millisecond, Proxy: proxyURL,
		})
	}
	return out, nil
}

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		out = append(out, Public{
			ID: c.ID, Label: c.Label, Configured: true, Context: c.Context,
			Endpoints: c.Endpoints, Talosconfig: filepath.Base(c.TalosconfigPath),
		})
	}
	return out, nil
}

func resolve(id string) (Credentials, error) {
	all, err := cache.All()
	if err != nil {
		return Credentials{}, err
	}
	for _, c := range all {
		if c.ID == id {
			return c, nil
		}
	}
	return Credentials{}, fmt.Errorf("Unknown Talos instance: %s. Add configs/mcp/talos/%s.yaml", id, id)
}

func openClient(creds Credentials) (*client.Client, error) {
	opts := []client.OptionFunc{
		// Fail fast on unreachable endpoints; RPC ctx still bounds the call.
		client.WithGRPCDialOptions(
			grpc.WithConnectParams(grpc.ConnectParams{MinConnectTimeout: creds.Timeout}),
		),
	}
	if strings.TrimSpace(creds.Proxy) != "" {
		// Instance YAML proxy wins over talosconfig proxy-url: clear that field so
		// machinery does not append a later WithContextDialer that would override ours.
		cfg, err := clientconfig.Open(creds.TalosconfigPath)
		if err != nil {
			return nil, err
		}
		for _, tctx := range cfg.Contexts {
			if tctx != nil {
				tctx.ProxyURL = ""
			}
		}
		opts = append([]client.OptionFunc{client.WithConfig(cfg)}, opts...)
		dial, err := proxy.DialContext(creds.Proxy, creds.Timeout)
		if err != nil {
			return nil, err
		}
		opts = append(opts, client.WithGRPCDialOptions(
			grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
				return dial(ctx, "tcp", addr)
			}),
		))
	} else {
		opts = append([]client.OptionFunc{client.WithConfigFromFile(creds.TalosconfigPath)}, opts...)
	}
	if creds.Context != "" {
		opts = append(opts, client.WithContextName(creds.Context))
	}
	if len(creds.Endpoints) > 0 {
		opts = append(opts, client.WithEndpoints(creds.Endpoints...))
	}
	// client.New ignores its context arg (lazy dial); first RPC uses call ctx.
	return client.New(context.Background(), opts...)
}

func clientFor(creds Credentials) (*client.Client, error) {
	st, err := os.Stat(creds.TalosconfigPath)
	if err != nil {
		return nil, err
	}
	mtime := st.ModTime()
	fp := talosFingerprint(creds)

	clientCacheMu.Lock()
	entry, ok := clientCache[creds.ID]
	if !ok {
		entry = &clientCacheEntry{}
		clientCache[creds.ID] = entry
	}
	clientCacheMu.Unlock()

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.cli != nil && entry.mtime.Equal(mtime) && entry.fingerprint == fp {
		return entry.cli, nil
	}
	if entry.cli != nil {
		_ = entry.cli.Close()
		entry.cli = nil
	}
	cli, err := openClient(creds)
	if err != nil {
		return nil, err
	}
	entry.cli = cli
	entry.mtime = mtime
	entry.fingerprint = fp
	return cli, nil
}

func withNodeCtx(ctx context.Context, creds Credentials, nodes []string) context.Context {
	ns := nodes
	if len(ns) == 0 {
		ns = creds.Nodes
	}
	if len(ns) > 0 {
		return client.WithNodes(ctx, ns...)
	}
	return ctx
}

func protoToAny(msg proto.Message) any {
	b, err := protojson.MarshalOptions{EmitUnpopulated: false}.Marshal(msg)
	if err != nil {
		return fmt.Sprint(msg)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return string(b)
	}
	return v
}

type yamlBytesMarshaler interface {
	MarshalYAMLBytes() ([]byte, error)
}

func marshalSpec(spec any) any {
	if spec == nil {
		return nil
	}
	if y, ok := spec.(yamlBytesMarshaler); ok {
		if b, err := y.MarshalYAMLBytes(); err == nil && len(b) > 0 {
			var v any
			if yaml.Unmarshal(b, &v) == nil {
				return v
			}
		}
	}
	if b, err := json.Marshal(spec); err == nil {
		var v any
		if json.Unmarshal(b, &v) == nil {
			return v
		}
	}
	if b, err := yaml.Marshal(spec); err == nil {
		var v any
		if yaml.Unmarshal(b, &v) == nil {
			return v
		}
	}
	return fmt.Sprint(spec)
}

func resourceToMap(r resource.Resource) map[string]any {
	md := r.Metadata()
	spec := r.Spec()
	if a, ok := r.(*resource.Any); ok {
		spec = a.Value()
	}
	return map[string]any{
		"metadata": map[string]any{
			"namespace": md.Namespace(),
			"type":      md.Type(),
			"id":        md.ID(),
			"version":   md.Version().String(),
			"phase":     md.Phase().String(),
		},
		"spec": marshalSpec(spec),
	}
}

func call(ctx context.Context, creds Credentials, action string, args map[string]any) (any, error) {
	action = strings.ToLower(strings.TrimSpace(action))

	// Bound dial (lazy) + RPC with the same deadline.
	ctx, cancel := context.WithTimeout(ctx, creds.Timeout)
	defer cancel()

	cli, err := clientFor(creds)
	if err != nil {
		return nil, err
	}

	var nodes []string
	if raw, ok := args["nodes"].([]any); ok {
		for _, n := range raw {
			if s, ok := n.(string); ok && s != "" {
				nodes = append(nodes, s)
			}
		}
	}
	if s := mcputil.ArgString(args, "node"); s != "" {
		nodes = append(nodes, s)
	}
	ctx = withNodeCtx(ctx, creds, nodes)

	switch action {
	case "version":
		resp, err := cli.Version(ctx)
		if err != nil {
			return nil, err
		}
		return protoToAny(resp), nil
	case "disks":
		resp, err := cli.Disks(ctx)
		if err != nil {
			return nil, err
		}
		return protoToAny(resp), nil
	case "memory":
		resp, err := cli.Memory(ctx)
		if err != nil {
			return nil, err
		}
		return protoToAny(resp), nil
	case "processes":
		resp, err := cli.Processes(ctx)
		if err != nil {
			return nil, err
		}
		return protoToAny(resp), nil
	case "services":
		resp, err := cli.ServiceList(ctx)
		if err != nil {
			return nil, err
		}
		return protoToAny(resp), nil
	case "service_info", "service":
		id := mcputil.ArgString(args, "service_id")
		if id == "" {
			id = mcputil.ArgString(args, "id")
		}
		if id == "" {
			return nil, fmt.Errorf("service_id is required for action=%s", action)
		}
		infos, err := cli.ServiceInfo(ctx, id)
		if err != nil {
			return nil, err
		}
		out := make([]any, 0, len(infos))
		for _, info := range infos {
			item := map[string]any{}
			if info.Metadata != nil {
				item["metadata"] = protoToAny(info.Metadata)
			}
			if info.Service != nil {
				item["service"] = protoToAny(info.Service)
			}
			out = append(out, item)
		}
		return out, nil
	case "get":
		typ := mcputil.ArgString(args, "resource_type")
		if typ == "" {
			typ = mcputil.ArgString(args, "type")
		}
		id := mcputil.ArgString(args, "resource_id")
		if id == "" {
			id = mcputil.ArgString(args, "id")
		}
		ns := resource.Namespace(mcputil.ArgString(args, "namespace"))
		if typ == "" || id == "" {
			return nil, fmt.Errorf("resource_type and resource_id are required for action=get")
		}
		rd, err := cli.ResolveResourceKind(ctx, &ns, typ)
		if err != nil {
			return nil, err
		}
		r, err := cli.COSI.Get(ctx, resource.NewMetadata(ns, rd.Metadata().ID(), id, resource.VersionUndefined))
		if err != nil {
			return nil, err
		}
		return resourceToMap(r), nil
	case "list":
		typ := mcputil.ArgString(args, "resource_type")
		if typ == "" {
			typ = mcputil.ArgString(args, "type")
		}
		ns := resource.Namespace(mcputil.ArgString(args, "namespace"))
		if typ == "" {
			return nil, fmt.Errorf("resource_type is required for action=list")
		}
		rd, err := cli.ResolveResourceKind(ctx, &ns, typ)
		if err != nil {
			return nil, err
		}
		list, err := cli.COSI.List(ctx, resource.NewMetadata(ns, rd.Metadata().ID(), "", resource.VersionUndefined))
		if err != nil {
			return nil, err
		}
		items := make([]any, 0, len(list.Items))
		for _, r := range list.Items {
			items = append(items, resourceToMap(r))
		}
		return map[string]any{"count": len(items), "items": items}, nil
	default:
		return nil, fmt.Errorf("unsupported action %q (use version|disks|memory|processes|services|service_info|get|list)", action)
	}
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("talos_api",
		mcp.WithDescription("Call Talos machine API using a copied talosconfig. Actions: version, disks, memory, processes, services, service_info, get, list. Optional node(s) target."),
		mcp.WithString("instance_id", mcp.Required()),
		mcp.WithString("action", mcp.Required(), mcp.Description("version|disks|memory|processes|services|service_info|get|list")),
		mcp.WithString("node", mcp.Description("Single target node IP/hostname")),
		mcp.WithArray("nodes", mcp.WithStringItems(), mcp.Description("Target node list")),
		mcp.WithString("service_id", mcp.Description("For service_info")),
		mcp.WithString("resource_type", mcp.Description("For get/list (e.g. machine.servicestatuses)")),
		mcp.WithString("resource_id", mcp.Description("For get")),
		mcp.WithString("namespace", mcp.Description("Resource namespace (optional)")),
		mcp.WithString("type", mcp.Description("Alias of resource_type")),
		mcp.WithString("id", mcp.Description("Alias of resource_id / service_id")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		instanceID := mcputil.ArgString(args, "instance_id")
		action := mcputil.ArgString(args, "action")
		auditArgs := map[string]any{"instance_id": instanceID, "action": action}
		creds, err := resolve(instanceID)
		if err != nil {
			return mcputil.TextErr("talos_api", auditArgs, err), nil
		}
		data, err := call(ctx, creds, action, args)
		if err != nil {
			return mcputil.TextErr("talos_api", auditArgs, err), nil
		}
		return mcputil.TextOK("talos_api", auditArgs, map[string]any{
			"instance_id": instanceID,
			"action":      action,
			"data":        data,
		}), nil
	})
}
