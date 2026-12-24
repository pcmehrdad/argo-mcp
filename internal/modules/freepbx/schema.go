package freepbx

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

const typeRef = `fragment T on __Type { kind name ofType { kind name ofType { kind name ofType { kind name ofType { kind name } } } } }`

const rootQuery = `query { __schema {
  queryType { fields { name description args { name type { ...T } } type { ...T } } }
  mutationType { fields { name description args { name type { ...T } } type { ...T } } }
} } ` + typeRef

const typeQuery = `query($n: String!) { __type(name: $n) {
  name kind description
  fields { name description args { name type { ...T } } type { ...T } }
  inputFields { name description type { ...T } }
  enumValues { name description }
} } ` + typeRef

func typeString(v any) string {
	m, ok := v.(map[string]any)
	if !ok || m == nil {
		return "?"
	}
	switch m["kind"] {
	case "NON_NULL":
		return typeString(m["ofType"]) + "!"
	case "LIST":
		return "[" + typeString(m["ofType"]) + "]"
	}
	name, _ := m["name"].(string)
	return name
}

func signature(f map[string]any) string {
	var args []string
	if list, ok := f["args"].([]any); ok {
		for _, a := range list {
			am, _ := a.(map[string]any)
			args = append(args, fmt.Sprintf("%v: %s", am["name"], typeString(am["type"])))
		}
	}
	sig := fmt.Sprint(f["name"])
	if len(args) > 0 {
		sig += "(" + strings.Join(args, ", ") + ")"
	}
	return sig + ": " + typeString(f["type"])
}

func gqlData(env map[string]any) (map[string]any, error) {
	if errs, ok := env["errors"].([]any); ok && len(errs) > 0 {
		return nil, fmt.Errorf("GraphQL errors: %v", errs)
	}
	data, _ := env["data"].(map[string]any)
	if data == nil {
		return nil, fmt.Errorf("GraphQL returned no data")
	}
	return data, nil
}

// rootFields lists query/mutation signatures, optionally filtered by a case-insensitive substring.
func rootFields(ctx context.Context, cl *client, filter string) (map[string]any, error) {
	env, _, err := cl.graphql(ctx, rootQuery, nil)
	if err != nil {
		return nil, err
	}
	data, err := gqlData(env)
	if err != nil {
		return nil, err
	}
	schema, _ := data["__schema"].(map[string]any)
	filter = strings.ToLower(strings.TrimSpace(filter))
	collect := func(key string) []any {
		root, _ := schema[key].(map[string]any)
		fields, _ := root["fields"].([]any)
		out := []any{}
		for _, f := range fields {
			fm, _ := f.(map[string]any)
			name := fmt.Sprint(fm["name"])
			if filter != "" && !strings.Contains(strings.ToLower(name), filter) {
				continue
			}
			if filter != "" {
				desc, _ := fm["description"].(string)
				out = append(out, map[string]any{"signature": signature(fm), "description": desc})
			} else {
				out = append(out, signature(fm))
			}
		}
		return out
	}
	return map[string]any{"queries": collect("queryType"), "mutations": collect("mutationType")}, nil
}

// describeType returns fields / input fields / enum values of one named type.
func describeType(ctx context.Context, cl *client, name string) (map[string]any, error) {
	env, _, err := cl.graphql(ctx, typeQuery, map[string]any{"n": name})
	if err != nil {
		return nil, err
	}
	data, err := gqlData(env)
	if err != nil {
		return nil, err
	}
	t, _ := data["__type"].(map[string]any)
	if t == nil {
		return nil, fmt.Errorf("type %q not found", name)
	}
	out := map[string]any{"name": t["name"], "kind": t["kind"]}
	if d, _ := t["description"].(string); d != "" {
		out["description"] = d
	}
	if fs, ok := t["fields"].([]any); ok && len(fs) > 0 {
		var sigs []string
		for _, f := range fs {
			sigs = append(sigs, signature(f.(map[string]any)))
		}
		out["fields"] = sigs
	}
	if fs, ok := t["inputFields"].([]any); ok && len(fs) > 0 {
		var sigs []string
		for _, f := range fs {
			fm := f.(map[string]any)
			sigs = append(sigs, fmt.Sprintf("%v: %s", fm["name"], typeString(fm["type"])))
		}
		out["inputFields"] = sigs
	}
	if es, ok := t["enumValues"].([]any); ok && len(es) > 0 {
		var vals []string
		for _, e := range es {
			vals = append(vals, fmt.Sprint(e.(map[string]any)["name"]))
		}
		sort.Strings(vals)
		out["enumValues"] = vals
	}
	return out, nil
}
