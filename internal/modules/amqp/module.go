// Package amqp talks AMQP 0-9-1 to RabbitMQ (default port 5672).
// Management HTTP stays on the rabbitmq module.
// amqp_inspect and a requeued amqp_get are read-only.
// Publish and a consuming get (requeue=false) need allowWrite: true.
package amqp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	amqp091 "github.com/rabbitmq/amqp091-go"
	"gopkg.in/yaml.v3"

	"github.com/pcmehrdad/argo-mcp/internal/configstore"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/proxy"
)

type Credentials struct {
	ID, Label, URL, Host string
	Port                 int
	Username, Password   string
	Vhost                string
	AllowWrite           bool
	TLS, TLSInsecure     bool
	Timeout              time.Duration
	Proxy                string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Vhost      string `json:"vhost"`
	Username   string `json:"username"`
	AllowWrite bool   `json:"allowWrite"`
}

type fileDoc struct {
	ID          string `yaml:"id"`
	Enabled     *bool  `yaml:"enabled"`
	Label       string `yaml:"label"`
	URL         string `yaml:"url"`
	Host        string `yaml:"host"`
	Port        int    `yaml:"port"`
	Username    string `yaml:"username"`
	Password    string `yaml:"password"`
	Vhost       string `yaml:"vhost"`
	AllowWrite  *bool  `yaml:"allowWrite"`
	TLS         *bool  `yaml:"tls"`
	TLSInsecure *bool  `yaml:"tlsInsecure"`
	TimeoutMs   int    `yaml:"timeoutMs"`
	Proxy       string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "amqp"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("amqp", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("amqp", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("amqp", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("amqp", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("amqp", path, perr)
			continue
		}
		c, err := credentialsFromDoc(doc)
		if err != nil {
			configstore.SkipWarn("amqp", path, err)
			continue
		}
		c.Proxy = proxyURL
		seen[doc.ID] = path
		out = append(out, c)
	}
	return out, nil
}

func credentialsFromDoc(doc fileDoc) (Credentials, error) {
	c := Credentials{
		ID: doc.ID, Username: strings.TrimSpace(doc.Username), Password: doc.Password,
		Vhost: strings.TrimSpace(doc.Vhost),
	}
	if c.Vhost == "" {
		c.Vhost = "/"
	}
	if raw := strings.TrimSpace(doc.URL); raw != "" {
		u, err := amqp091.ParseURI(raw)
		if err != nil {
			return Credentials{}, fmt.Errorf("url: %w", err)
		}
		c.URL = raw
		c.Host = u.Host
		c.Port = u.Port
		if c.Username == "" {
			c.Username = u.Username
		}
		if c.Password == "" {
			c.Password = u.Password
		}
		if strings.TrimSpace(doc.Vhost) == "" && u.Vhost != "" {
			c.Vhost = u.Vhost
		}
		c.TLS = u.Scheme == "amqps"
	} else {
		c.Host = strings.TrimSpace(doc.Host)
		c.Port = doc.Port
		if c.Port <= 0 {
			c.Port = 5672
		}
	}
	if c.Host == "" || c.Username == "" || c.Password == "" {
		return Credentials{}, fmt.Errorf("url or host, plus username and password, are required")
	}
	if doc.Label != "" {
		c.Label = strings.TrimSpace(doc.Label)
	} else {
		c.Label = doc.ID
	}
	if doc.AllowWrite != nil {
		c.AllowWrite = *doc.AllowWrite
	}
	if doc.TLS != nil {
		c.TLS = *doc.TLS
	}
	if doc.TLSInsecure != nil {
		c.TLSInsecure = *doc.TLSInsecure
	}
	c.Timeout = time.Duration(doc.TimeoutMs) * time.Millisecond
	if c.Timeout <= 0 {
		c.Timeout = 10 * time.Second
	}
	return c, nil
}

func (c Credentials) amqpURL() string {
	scheme := "amqp"
	if c.TLS || c.TLSInsecure {
		scheme = "amqps"
	}
	u := amqp091.URI{
		Scheme: scheme, Host: c.Host, Port: c.Port,
		Username: c.Username, Password: c.Password, Vhost: c.Vhost,
	}
	return u.String()
}

func ListPublic() ([]Public, error) {
	all, err := cache.All()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(all))
	for _, c := range all {
		out = append(out, Public{
			ID: c.ID, Label: c.Label, Configured: true, Host: c.Host, Port: c.Port,
			Vhost: c.Vhost, Username: c.Username, AllowWrite: c.AllowWrite,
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
	return Credentials{}, fmt.Errorf("Unknown amqp instance: %s. Add configs/mcp/amqp/%s.yaml", id, id)
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("amqp_inspect",
		mcp.WithDescription("Inspect an existing AMQP queue with a passive declare. Returns message and consumer counts. Does not create queues. Management listing stays on rabbitmq_api."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("amqp id from list_instances(module=\"amqp\")")),
		mcp.WithString("queue", mcp.Required(), mcp.Description("Existing queue name")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		queue := strings.TrimSpace(mcputil.ArgString(args, "queue"))
		auditArgs := map[string]any{"instance_id": id, "queue": queue}
		if queue == "" {
			return mcputil.TextErr("amqp_inspect", auditArgs, fmt.Errorf("queue is required")), nil
		}
		c, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("amqp_inspect", auditArgs, err), nil
		}
		sess, err := open(c)
		if err != nil {
			return mcputil.TextErr("amqp_inspect", auditArgs, err), nil
		}
		defer sess.close()
		q, err := inspectQueue(sess, queue)
		if err != nil {
			return mcputil.TextErr("amqp_inspect", auditArgs, err), nil
		}
		return mcputil.TextOK("amqp_inspect", auditArgs, map[string]any{
			"instance_id": id, "vhost": c.Vhost, "queue": q.Name,
			"messages": q.Messages, "consumers": q.Consumers,
		}), nil
	})

	s.AddTool(mcp.NewTool("amqp_get",
		mcp.WithDescription("Get one message from an AMQP queue. Default requeue=true puts the message back (peek). requeue=false acks and removes it, and needs allowWrite: true."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("amqp id from list_instances(module=\"amqp\")")),
		mcp.WithString("queue", mcp.Required(), mcp.Description("Queue name")),
		mcp.WithBoolean("requeue", mcp.Description("Put the message back after reading, default true")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		queue := strings.TrimSpace(mcputil.ArgString(args, "queue"))
		requeue := mcputil.ArgBool(args, "requeue", true)
		auditArgs := map[string]any{"instance_id": id, "queue": queue, "requeue": requeue}
		if queue == "" {
			return mcputil.TextErr("amqp_get", auditArgs, fmt.Errorf("queue is required")), nil
		}
		c, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("amqp_get", auditArgs, err), nil
		}
		if !requeue && !c.AllowWrite {
			return mcputil.TextErr("amqp_get", auditArgs, fmt.Errorf("consuming get refused: instance is read-only (set allowWrite: true, or leave requeue=true)")), nil
		}
		sess, err := open(c)
		if err != nil {
			return mcputil.TextErr("amqp_get", auditArgs, err), nil
		}
		defer sess.close()
		out, err := getOne(sess, queue, requeue)
		if err != nil {
			return mcputil.TextErr("amqp_get", auditArgs, err), nil
		}
		out["instance_id"] = id
		out["vhost"] = c.Vhost
		return mcputil.TextOK("amqp_get", auditArgs, out), nil
	})

	s.AddTool(mcp.NewTool("amqp_publish",
		mcp.WithDescription("Publish one message over AMQP and wait for a broker confirm. Needs allowWrite: true. Empty exchange publishes to the default exchange; routing_key is then the queue name."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("amqp id from list_instances(module=\"amqp\")")),
		mcp.WithString("exchange", mcp.Description("Exchange name, default empty (default exchange)")),
		mcp.WithString("routing_key", mcp.Required(), mcp.Description("Routing key, or queue name when exchange is empty")),
		mcp.WithString("body", mcp.Required(), mcp.Description("Message body")),
		mcp.WithString("content_type", mcp.Description("Content type, default text/plain")),
		mcp.WithBoolean("persistent", mcp.Description("Mark the message persistent, default false")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		exchange := mcputil.ArgString(args, "exchange")
		key := strings.TrimSpace(mcputil.ArgString(args, "routing_key"))
		body := mcputil.ArgString(args, "body")
		auditArgs := map[string]any{"instance_id": id, "exchange": exchange, "routing_key": key}
		if key == "" {
			return mcputil.TextErr("amqp_publish", auditArgs, fmt.Errorf("routing_key is required")), nil
		}
		c, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("amqp_publish", auditArgs, err), nil
		}
		if !c.AllowWrite {
			return mcputil.TextErr("amqp_publish", auditArgs, fmt.Errorf("publish refused: instance is read-only (set allowWrite: true in the instance YAML)")), nil
		}
		if len(body) > maxBodyBytes {
			return mcputil.TextErr("amqp_publish", auditArgs, fmt.Errorf("body exceeds %d bytes", maxBodyBytes)), nil
		}
		sess, err := open(c)
		if err != nil {
			return mcputil.TextErr("amqp_publish", auditArgs, err), nil
		}
		defer sess.close()
		if err := publish(ctx, sess, exchange, key, mcputil.ArgString(args, "content_type"), []byte(body), mcputil.ArgBool(args, "persistent", false)); err != nil {
			return mcputil.TextErr("amqp_publish", auditArgs, err), nil
		}
		return mcputil.TextOK("amqp_publish", auditArgs, map[string]any{
			"instance_id": id, "vhost": c.Vhost, "exchange": exchange, "routing_key": key, "confirmed": true,
		}), nil
	})
}
