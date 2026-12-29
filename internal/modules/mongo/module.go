// Package mongo exposes MongoDB operations through the official Go driver v2. Read-only by
// default (find/aggregate/count/distinct/listCollections/listDatabases, plus allowlisted
// read-only commands). Writes, including mutating command documents and aggregate $out/$merge,
// require allowWrite: true in the instance YAML.
package mongo

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"gopkg.in/yaml.v3"

	"github.com/pcmehrdad/argo-mcp/internal/configstore"
	"github.com/pcmehrdad/argo-mcp/internal/mcputil"
	"github.com/pcmehrdad/argo-mcp/internal/proxy"
)

type Credentials struct {
	ID, Label, URI, Host, Database, Username, Password, AuthSource string
	Port                                                           int
	AllowWrite                                                     bool
	MaxRows                                                        int
	QueryTimeout                                                   time.Duration
	fingerprint                                                    string
	Proxy                                                          string
}

type Public struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	Database   string `json:"database"`
	AllowWrite bool   `json:"allowWrite"`
}

type fileDoc struct {
	ID             string `yaml:"id"`
	Enabled        *bool  `yaml:"enabled"`
	Label          string `yaml:"label"`
	URI            string `yaml:"uri"`
	Host           string `yaml:"host"`
	Port           int    `yaml:"port"`
	Database       string `yaml:"database"`
	Username       string `yaml:"username"`
	Password       string `yaml:"password"`
	AuthSource     string `yaml:"authSource"`
	AllowWrite     *bool  `yaml:"allowWrite"`
	MaxRows        int    `yaml:"maxRows"`
	QueryTimeoutMs int    `yaml:"queryTimeoutMs"`
	Proxy          string `yaml:"proxy"`
}

var cache *configstore.Cache[Credentials]

func Init(configRoot string) {
	cache = configstore.NewCache(filepath.Join(configRoot, "mongo"), 2*time.Second, loadAll)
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
			configstore.SkipWarn("mongo", path, err)
			continue
		}
		var doc fileDoc
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			configstore.SkipWarn("mongo", path, fmt.Errorf("yaml: %w", err))
			continue
		}
		if doc.ID == "" {
			configstore.SkipWarn("mongo", path, fmt.Errorf("id is required"))
			continue
		}
		if prev, ok := seen[doc.ID]; ok {
			configstore.DuplicateIDWarn("mongo", doc.ID, prev, path)
			continue
		}
		if doc.Enabled != nil && !*doc.Enabled {
			continue
		}
		proxyURL, perr := proxy.Normalize(doc.Proxy)
		if perr != nil {
			configstore.SkipWarn("mongo", path, perr)
			continue
		}
		c := Credentials{
			ID: doc.ID, URI: strings.TrimSpace(doc.URI), Host: strings.TrimSpace(doc.Host),
			Port: doc.Port, Database: strings.TrimSpace(doc.Database),
			Username: strings.TrimSpace(doc.Username), Password: doc.Password,
			AuthSource: strings.TrimSpace(doc.AuthSource), MaxRows: doc.MaxRows,
			Proxy: proxyURL}
		if doc.AllowWrite != nil {
			c.AllowWrite = *doc.AllowWrite
		}
		if c.Port == 0 {
			c.Port = 27017
		}
		if c.Database == "" {
			configstore.SkipWarn("mongo", path, fmt.Errorf("database is required"))
			continue
		}
		if c.URI == "" && c.Username == "" {
			configstore.SkipWarn("mongo", path, fmt.Errorf("uri or username/password is required"))
			continue
		}
		c.QueryTimeout = time.Duration(doc.QueryTimeoutMs) * time.Millisecond
		if c.QueryTimeout <= 0 {
			c.QueryTimeout = 30 * time.Second
		}
		if c.MaxRows <= 0 {
			c.MaxRows = 500
		}
		if doc.Label != "" {
			c.Label = strings.TrimSpace(doc.Label)
		} else {
			c.Label = doc.ID
		}
		c.fingerprint = fingerprint(c)
		c.Proxy = proxyURL
		seen[doc.ID] = path
		out = append(out, c)
	}
	return out, nil
}

func fingerprint(c Credentials) string {
	return fmt.Sprintf("%s|%s|%d|%s|%s|%s|%s|%v|%d|%d|%s", c.URI, c.Host, c.Port, c.Database, c.Username, c.Password,
		c.AuthSource, c.AllowWrite, c.MaxRows, c.QueryTimeout, c.Proxy)
}

// URI builds the connection string, URL-encoding credentials.
func URI(c Credentials) string {
	if c.URI != "" {
		return c.URI
	}
	host := c.Host
	if host == "" {
		host = "localhost"
	}
	u := url.URL{Scheme: "mongodb", Host: net.JoinHostPort(host, strconv.Itoa(c.Port))}
	if c.Username != "" {
		u.User = url.UserPassword(c.Username, c.Password)
	}
	q := url.Values{"appName": {"argo-mcp"}}
	src := c.AuthSource
	if src == "" {
		src = c.Database
	}
	q.Set("authSource", src)
	u.RawQuery = q.Encode()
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
			ID: c.ID, Label: c.Label, Configured: true, Database: c.Database, AllowWrite: c.AllowWrite,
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
	return Credentials{}, fmt.Errorf("Unknown mongo instance: %s. Add configs/mcp/mongo/%s.yaml", id, id)
}

// ---- connection pool ----

type poolEntry struct {
	client *mongo.Client
	fp     string
}

var (
	poolMu sync.Mutex
	pool   = map[string]*poolEntry{}
)

func clientFor(ctx context.Context, c Credentials) (*mongo.Client, error) {
	poolMu.Lock()
	defer poolMu.Unlock()
	if e, ok := pool[c.ID]; ok && e.fp == c.fingerprint {
		return e.client, nil
	}
	if e, ok := pool[c.ID]; ok {
		_ = e.client.Disconnect(context.Background())
		delete(pool, c.ID)
	}
	opts := options.Client().ApplyURI(URI(c)).SetTimeout(c.QueryTimeout)
	if strings.TrimSpace(c.Proxy) != "" {
		dial, err := proxy.DialContext(c.Proxy, c.QueryTimeout)
		if err != nil {
			return nil, err
		}
		opts.SetDialer(proxy.ContextDialer{Dial: dial})
	}
	connectCtx, cancel := context.WithTimeout(ctx, c.QueryTimeout)
	defer cancel()
	cl, err := mongo.Connect(opts)
	if err != nil {
		return nil, fmt.Errorf("mongo connect: %w", err)
	}
	if err := cl.Ping(connectCtx, nil); err != nil {
		_ = cl.Disconnect(context.Background())
		return nil, fmt.Errorf("mongo ping %s: %w", c.ID, err)
	}
	pool[c.ID] = &poolEntry{client: cl, fp: c.fingerprint}
	return cl, nil
}

// CloseAll is used by tests.
func CloseAll() {
	poolMu.Lock()
	defer poolMu.Unlock()
	for id, e := range pool {
		_ = e.client.Disconnect(context.Background())
		delete(pool, id)
	}
}

func toJSON(v any) any {
	raw, err := bson.MarshalExtJSON(v, false, false)
	if err != nil {
		return fmt.Sprint(v)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return string(raw)
	}
	return out
}

func docsJSON(docs []bson.M) []any {
	out := make([]any, 0, len(docs))
	for _, d := range docs {
		out = append(out, toJSON(d))
	}
	return out
}

var writeOps = map[string]bool{
	"insertone": true, "insertmany": true, "updateone": true, "updatemany": true,
	"replaceone": true, "deleteone": true, "deletemany": true, "findoneandupdate": true,
	"findoneanddelete": true, "findoneandreplace": true, "createindex": true,
	"drop": true, "rename": true, "created": true,
}

func Register(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("mongo_query",
		mcp.WithDescription("Run a MongoDB operation. Read ops: find, findOne, aggregate, count, distinct, listCollections, listDatabases. op=command is limited to read-only commands while the instance is read-only. Write ops (insertOne, insertMany, updateOne, updateMany, deleteOne, deleteMany, replaceOne, findOneAndUpdate, createIndex, drop) and mutating commands require allowWrite: true. Aggregate stages $out and $merge also require allowWrite: true. Filters/pipelines are JSON, e.g. {\"status\":\"open\"}."),
		mcp.WithString("instance_id", mcp.Required(), mcp.Description("mongo id from list_instances(module=\"mongo\")")),
		mcp.WithString("op", mcp.Required(), mcp.Description("Operation: find | findOne | aggregate | count | distinct | listCollections | listDatabases | command | insertOne | insertMany | updateOne | updateMany | deleteOne | deleteMany | replaceOne | findOneAndUpdate | createIndex | drop")),
		mcp.WithString("collection", mcp.Description("Collection name (not needed for listCollections/listDatabases/command)")),
		mcp.WithObject("filter", mcp.Description("Query filter document (JSON)")),
		mcp.WithObject("update", mcp.Description("Update document for updateOne/updateMany/findOneAndUpdate")),
		mcp.WithArray("pipeline", mcp.Description("Aggregation pipeline (array of stage documents)")),
		mcp.WithObject("sort", mcp.Description("Sort document, e.g. {\"createdAt\":-1}")),
		mcp.WithObject("projection", mcp.Description("Projection document, e.g. {\"field\":1}")),
		mcp.WithObject("document", mcp.Description("Document for insertOne/replaceOne")),
		mcp.WithArray("documents", mcp.Description("Documents for insertMany")),
		mcp.WithString("field", mcp.Description("Field name for distinct")),
		mcp.WithString("database", mcp.Description("Override database")),
		mcp.WithObject("command", mcp.Description("Command document for op=command. While read-only, only allowlisted read commands are accepted.")),
		mcp.WithNumber("limit", mcp.Description("Result cap (default from instance config)")),
		mcp.WithNumber("skip", mcp.Description("Documents to skip")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		id := mcputil.ArgString(args, "instance_id")
		op := strings.ToLower(strings.TrimSpace(mcputil.ArgString(args, "op")))
		auditArgs := map[string]any{"instance_id": id, "op": op, "collection": mcputil.ArgString(args, "collection")}
		creds, err := resolve(id)
		if err != nil {
			return mcputil.TextErr("mongo_query", auditArgs, err), nil
		}
		isWrite := writeOps[op]
		if !isWrite && op != "find" && op != "findone" && op != "aggregate" && op != "count" &&
			op != "distinct" && op != "listcollections" && op != "listdatabases" && op != "command" {
			return mcputil.TextErr("mongo_query", auditArgs, fmt.Errorf("unsupported op %q", op)), nil
		}
		var prepared preparedCommand
		if op == "command" {
			var err error
			prepared, err = prepareCommand(mcputil.ArgMap(args, "command"), creds.AllowWrite)
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			isWrite = prepared.IsWrite
			auditArgs["command"] = prepared.Name
		}
		if op == "aggregate" {
			pipeline, err := pipelineArg(args)
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			if err := refuseWritePipeline(pipeline, creds.AllowWrite); err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			if writes, _ := pipelineWrites(pipeline); writes {
				isWrite = true
			}
		}
		if isWrite && !creds.AllowWrite {
			return mcputil.TextErr("mongo_query", auditArgs, fmt.Errorf("write op %q refused: instance is read-only (set allowWrite: true)", op)), nil
		}
		cl, err := clientFor(ctx, creds)
		if err != nil {
			return mcputil.TextErr("mongo_query", auditArgs, err), nil
		}
		dbName := creds.Database
		if v := mcputil.ArgString(args, "database"); v != "" {
			dbName = v
		}
		db := cl.Database(dbName)
		limit := mcputil.ArgInt(args, "limit", creds.MaxRows)
		if limit <= 0 {
			limit = creds.MaxRows
		}
		cctx, cancel := context.WithTimeout(ctx, creds.QueryTimeout)
		defer cancel()
		start := time.Now()
		coll := func() *mongo.Collection {
			return db.Collection(mcputil.ArgString(args, "collection"))
		}
		out := map[string]any{"instance_id": id, "op": op, "database": dbName}
		switch op {
		case "find":
			opts := options.Find().SetLimit(int64(limit))
			if sk := mcputil.ArgInt(args, "skip", -1); sk >= 0 {
				opts.SetSkip(int64(sk))
			}
			if srt := mcputil.ArgMap(args, "sort"); len(srt) > 0 {
				opts.SetSort(srt)
			}
			if prj := mcputil.ArgMap(args, "projection"); len(prj) > 0 {
				opts.SetProjection(prj)
			}
			cur, err := coll().Find(cctx, mcputil.ArgMap(args, "filter"), opts)
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			var docs []bson.M
			if err := cur.All(cctx, &docs); err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["documents"] = docsJSON(docs)
			out["count"] = len(docs)
			out["limit"] = limit
		case "findone":
			var doc bson.M
			opts := options.FindOne()
			if prj := mcputil.ArgMap(args, "projection"); len(prj) > 0 {
				opts.SetProjection(prj)
			}
			err := coll().FindOne(cctx, mcputil.ArgMap(args, "filter"), opts).Decode(&doc)
			if err == mongo.ErrNoDocuments {
				out["document"] = nil
				break
			}
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["document"] = toJSON(doc)
		case "aggregate":
			pipeline, err := pipelineArg(args)
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			cur, err := coll().Aggregate(cctx, pipeline, options.Aggregate().SetBatchSize(int32(min(limit, 1000))))
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			var docs []bson.M
			if err := cur.All(cctx, &docs); err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			truncated := len(docs) > limit
			if truncated {
				docs = docs[:limit]
			}
			out["documents"] = docsJSON(docs)
			out["count"] = len(docs)
			out["truncated"] = truncated
		case "count":
			n, err := coll().CountDocuments(cctx, mcputil.ArgMap(args, "filter"))
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["count"] = n
		case "distinct":
			field := mcputil.ArgString(args, "field")
			if field == "" {
				return mcputil.TextErr("mongo_query", auditArgs, fmt.Errorf("field is required for distinct")), nil
			}
			var vals []any
			if err := coll().Distinct(cctx, field, mcputil.ArgMap(args, "filter")).Decode(&vals); err != nil && err != mongo.ErrNoDocuments {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["values"] = vals
			out["count"] = len(vals)
		case "listcollections":
			colls, err := db.ListCollectionNames(cctx, mcputil.ArgMap(args, "filter"))
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["collections"] = colls
			out["count"] = len(colls)
		case "listdatabases":
			res, err := cl.ListDatabaseNames(cctx, bson.M{})
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["databases"] = res
			out["count"] = len(res)
		case "command":
			var res bson.M
			if err := db.RunCommand(cctx, prepared.Doc).Decode(&res); err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["result"] = toJSON(res)
		case "insertone":
			res, err := coll().InsertOne(cctx, mcputil.ArgMap(args, "document"))
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["inserted_id"] = toJSON(res.InsertedID)
		case "insertmany":
			raw, err := mcputil.ArgAnySlice(args, "documents")
			if err != nil || len(raw) == 0 {
				return mcputil.TextErr("mongo_query", auditArgs, fmt.Errorf("documents array is required")), nil
			}
			docs := make([]any, 0, len(raw))
			for _, d := range raw {
				docs = append(docs, d)
			}
			res, err := coll().InsertMany(cctx, docs)
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["inserted_ids"] = toJSON(res.InsertedIDs)
			out["inserted_count"] = len(res.InsertedIDs)
		case "updateone", "updatemany":
			upd := mcputil.ArgMap(args, "update")
			if len(upd) == 0 {
				return mcputil.TextErr("mongo_query", auditArgs, fmt.Errorf("update document is required")), nil
			}
			if !strings.HasPrefix(firstKey(upd), "$") {
				upd = map[string]any{"$set": upd}
			}
			var res *mongo.UpdateResult
			if op == "updateone" {
				res, err = coll().UpdateOne(cctx, mcputil.ArgMap(args, "filter"), upd)
			} else {
				res, err = coll().UpdateMany(cctx, mcputil.ArgMap(args, "filter"), upd)
			}
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["matched"] = res.MatchedCount
			out["modified"] = res.ModifiedCount
		case "replaceone":
			res, err := coll().ReplaceOne(cctx, mcputil.ArgMap(args, "filter"), mcputil.ArgMap(args, "document"))
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["matched"] = res.MatchedCount
			out["modified"] = res.ModifiedCount
		case "deleteone", "deletemany":
			filter := mcputil.ArgMap(args, "filter")
			if len(filter) == 0 {
				return mcputil.TextErr("mongo_query", auditArgs, fmt.Errorf("refusing delete without a filter")), nil
			}
			var res *mongo.DeleteResult
			if op == "deleteone" {
				res, err = coll().DeleteOne(cctx, filter)
			} else {
				res, err = coll().DeleteMany(cctx, filter)
			}
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["deleted"] = res.DeletedCount
		case "findoneandupdate":
			upd := mcputil.ArgMap(args, "update")
			if len(upd) == 0 {
				return mcputil.TextErr("mongo_query", auditArgs, fmt.Errorf("update document is required")), nil
			}
			if !strings.HasPrefix(firstKey(upd), "$") {
				upd = map[string]any{"$set": upd}
			}
			var doc bson.M
			err := coll().FindOneAndUpdate(cctx, mcputil.ArgMap(args, "filter"), upd,
				options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&doc)
			if err == mongo.ErrNoDocuments {
				out["document"] = nil
				break
			}
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["document"] = toJSON(doc)
		case "createindex":
			keys := mcputil.ArgMap(args, "document")
			if len(keys) == 0 {
				keys = mcputil.ArgMap(args, "filter")
			}
			if len(keys) == 0 {
				return mcputil.TextErr("mongo_query", auditArgs, fmt.Errorf("document (index keys) is required")), nil
			}
			name, err := coll().Indexes().CreateOne(cctx, mongo.IndexModel{Keys: keys})
			if err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["index"] = name
		case "drop":
			if err := coll().Drop(cctx); err != nil {
				return mcputil.TextErr("mongo_query", auditArgs, err), nil
			}
			out["dropped"] = mcputil.ArgString(args, "collection")
		}
		out["duration_ms"] = time.Since(start).Milliseconds()
		auditArgs["kind"] = map[bool]string{true: "write", false: "read"}[isWrite]
		return mcputil.TextOK("mongo_query", auditArgs, out), nil
	})
}

func firstKey(m map[string]any) string {
	for k := range m {
		return k
	}
	return ""
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// pipelineArg accepts an array of stage documents.
func pipelineArg(args map[string]any) ([]any, error) {
	raw, ok := args["pipeline"]
	if !ok || raw == nil {
		return nil, fmt.Errorf("pipeline array is required for aggregate")
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("pipeline must be an array")
	}
	return arr, nil
}
