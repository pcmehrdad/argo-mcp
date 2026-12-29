package mongo

import (
	"fmt"
	"sort"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// readOnlyCommands are MongoDB command names that do not mutate data.
// Names are compared case-insensitively. aggregate is allowed only when its
// pipeline has no $out or $merge stage.
var readOnlyCommands = map[string]bool{
	"aggregate": true, "buildinfo": true, "collstats": true, "connectionstatus": true,
	"count": true, "currentop": true, "datasize": true, "dbhash": true, "dbstats": true,
	"distinct": true, "explain": true, "features": true, "find": true, "getcmdlineopts": true,
	"getlog": true, "getparameter": true, "hello": true, "hostinfo": true, "ismaster": true,
	"listcollections": true, "listcommands": true, "listdatabases": true, "listindexes": true,
	"ping": true, "replsetgetstatus": true, "rolesinfo": true, "serverstatus": true,
	"usersinfo": true, "validate": true, "whatsmyuri": true, "connpoolstats": true,
}

// writeCommands are known mutating or administrative command names. Used to
// identify the command key when a document also carries option keys.
var writeCommands = map[string]bool{
	"applyops": true, "clone": true, "clonenamedcollection": true, "collmod": true,
	"compact": true, "convertocapped": true, "create": true, "createindexes": true,
	"createuser": true, "delete": true, "drop": true, "dropdatabase": true,
	"dropindexes": true, "dropuser": true, "findandmodify": true, "fsync": true,
	"grantrolestouser": true, "insert": true, "killcursors": true, "mapreduce": true,
	"renamecollection": true, "repairdatabase": true, "replsetreconfig": true,
	"revokerolesfromuser": true, "setparameter": true, "shutdown": true, "update": true,
	"killop": true, "updateuser": true, "createrole": true, "updaterole": true,
	"droprole": true, "dropallrolesfromdatabase": true, "dropallusersfromdatabase": true,
	"grantrolestorole": true, "revokerolesfromrole": true, "grantprivilegestorole": true,
	"revokeprivilegesfromrole": true, "reindex": true,
}

// commandOptionAliases are command names that are also option fields of other
// commands. They count as the command only when no other command key is present.
var commandOptionAliases = map[string]bool{
	"explain": true, "update": true,
}

// commandOptions are common option and session keys. When allowWrite is true and
// no known command name is present, the remaining unique key is the command.
var commandOptions = map[string]bool{
	"filter": true, "query": true, "pipeline": true, "cursor": true, "projection": true,
	"sort": true, "limit": true, "skip": true, "batchsize": true, "singlebatch": true,
	"collation": true, "hint": true, "comment": true, "maxtimems": true, "max": true,
	"min": true, "returnkey": true, "showrecordid": true, "tailable": true,
	"awaitdata": true, "nocursortimeout": true, "allowpartialresults": true,
	"readconcern": true, "writeconcern": true, "ordered": true,
	"bypassdocumentvalidation": true, "let": true, "documents": true, "updates": true,
	"deletes": true, "u": true, "q": true, "multi": true, "upsert": true,
	"arrayfilters": true, "new": true, "remove": true, "fields": true,
	"allowdiskuse": true, "verbosity": true, "nameonly": true,
	"authorizeddatabases": true, "authorizedcollections": true, "scale": true,
	"lsid": true, "$db": true, "$clustertime": true, "$readpreference": true,
	"txnnumber": true, "autocommit": true, "stmtid": true, "starttransaction": true,
	"pwd": true, "customdata": true, "roles": true, "privileges": true,
	"authenticationrestrictions": true, "mechanisms": true, "digestpassword": true,
	"opid": true, "collection": true, "indexes": true, "index": true, "key": true,
	"to": true, "droptarget": true, "size": true, "validator": true,
}

type preparedCommand struct {
	Doc     bson.D
	Name    string
	IsWrite bool
}

// prepareCommand turns a caller map into an ordered command with the command
// name first. MongoDB treats the first key as the command, and Go map order is
// randomized, so the checked name must be pinned to the front.
func prepareCommand(cmd map[string]any, allowWrite bool) (preparedCommand, error) {
	if len(cmd) == 0 {
		return preparedCommand{}, fmt.Errorf("command document is required")
	}
	nameKey, err := commandKey(cmd, allowWrite)
	if err != nil {
		return preparedCommand{}, err
	}
	name := strings.ToLower(nameKey)
	isWrite := !readOnlyCommands[name]
	if name == "aggregate" {
		for _, pipeline := range commandFields(cmd, "pipeline") {
			writes, err := pipelineWrites(pipeline)
			if err != nil {
				return preparedCommand{}, err
			}
			if writes {
				isWrite = true
			}
		}
	}
	if isWrite && !allowWrite {
		return preparedCommand{}, fmt.Errorf("command %q refused: instance is read-only (set allowWrite: true)", nameKey)
	}
	doc := bson.D{{Key: nameKey, Value: cmd[nameKey]}}
	rest := make([]string, 0, len(cmd)-1)
	for k := range cmd {
		if k != nameKey {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		doc = append(doc, bson.E{Key: k, Value: cmd[k]})
	}
	return preparedCommand{Doc: doc, Name: nameKey, IsWrite: isWrite}, nil
}

func commandKey(cmd map[string]any, allowWrite bool) (string, error) {
	if err := rejectCaseDuplicateKeys(cmd); err != nil {
		return "", err
	}
	var known []string
	for k := range cmd {
		lk := strings.ToLower(k)
		if readOnlyCommands[lk] || writeCommands[lk] {
			known = append(known, k)
		}
	}
	// explain and update are also option fields. When another command key is
	// present, the option is not the command name.
	if len(known) > 1 {
		filtered := make([]string, 0, len(known))
		for _, k := range known {
			if !commandOptionAliases[strings.ToLower(k)] {
				filtered = append(filtered, k)
			}
		}
		if len(filtered) > 0 {
			known = filtered
		}
	}
	switch len(known) {
	case 1:
		return known[0], nil
	case 0:
		if len(cmd) == 1 {
			for k := range cmd {
				return k, nil
			}
		}
		if allowWrite {
			if key, ok := uniqueNonOptionKey(cmd); ok {
				return key, nil
			}
		}
		return "", fmt.Errorf("command document must name exactly one command")
	default:
		return "", fmt.Errorf("command document must name exactly one command")
	}
}

func rejectCaseDuplicateKeys(cmd map[string]any) error {
	seen := make(map[string]string, len(cmd))
	for k := range cmd {
		lk := strings.ToLower(k)
		if prev, ok := seen[lk]; ok && prev != k {
			return fmt.Errorf("command document has keys that differ only by case")
		}
		seen[lk] = k
	}
	return nil
}

func uniqueNonOptionKey(cmd map[string]any) (string, bool) {
	var found string
	n := 0
	for k := range cmd {
		if commandOptions[strings.ToLower(k)] {
			continue
		}
		found = k
		n++
	}
	return found, n == 1
}

func commandFields(cmd map[string]any, name string) []any {
	var out []any
	for k, v := range cmd {
		if strings.EqualFold(k, name) {
			out = append(out, v)
		}
	}
	return out
}

// refuseWritePipeline rejects $out and $merge when the instance is read-only.
func refuseWritePipeline(pipeline []any, allowWrite bool) error {
	if allowWrite {
		return nil
	}
	writes, err := pipelineWrites(pipeline)
	if err != nil {
		return err
	}
	if writes {
		return fmt.Errorf("aggregate stage $out or $merge refused: instance is read-only (set allowWrite: true)")
	}
	return nil
}

func pipelineWrites(raw any) (bool, error) {
	if raw == nil {
		return false, nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return false, fmt.Errorf("pipeline must be an array")
	}
	return stagesWrite(arr), nil
}

func stagesWrite(stages []any) bool {
	for _, stage := range stages {
		if stageWrites(stage) {
			return true
		}
	}
	return false
}

func stageWrites(stage any) bool {
	m, ok := stage.(map[string]any)
	if !ok {
		return false
	}
	for k, v := range m {
		switch strings.ToLower(k) {
		case "$out", "$merge":
			return true
		case "$lookup", "$unionwith", "$facet", "$graphlookup":
			if nestedWrites(v) {
				return true
			}
		}
	}
	return false
}

func nestedWrites(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		if stageWrites(t) {
			return true
		}
		for _, child := range t {
			if nestedWrites(child) {
				return true
			}
		}
	case []any:
		for _, child := range t {
			if nestedWrites(child) {
				return true
			}
		}
	}
	return false
}
