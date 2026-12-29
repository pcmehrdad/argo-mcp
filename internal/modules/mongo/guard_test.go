package mongo

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestPrepareCommandRejectsWriteWhenReadOnly(t *testing.T) {
	_, err := prepareCommand(map[string]any{"dropDatabase": 1}, false)
	if err == nil {
		t.Fatal("dropDatabase must be refused when allowWrite is false")
	}
	_, err = prepareCommand(map[string]any{"insert": "users", "documents": []any{}}, false)
	if err == nil {
		t.Fatal("insert must be refused when allowWrite is false")
	}
}

func TestPrepareCommandAllowsRead(t *testing.T) {
	got, err := prepareCommand(map[string]any{"ping": 1}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.IsWrite || got.Name != "ping" {
		t.Fatalf("ping classified wrong: %+v", got)
	}
	if len(got.Doc) == 0 || got.Doc[0].Key != "ping" {
		t.Fatalf("command name must be first: %#v", got.Doc)
	}
}

func TestPrepareCommandPinsNameFirst(t *testing.T) {
	got, err := prepareCommand(map[string]any{
		"cursor": map[string]any{}, "aggregate": "users",
		"pipeline": []any{map[string]any{"$match": map[string]any{}}},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Doc[0].Key != "aggregate" {
		t.Fatalf("first key = %q, want aggregate", got.Doc[0].Key)
	}
	if got.IsWrite {
		t.Fatal("read aggregate must stay read-only")
	}
}

func TestPrepareCommandRejectsAggregateWriteStage(t *testing.T) {
	_, err := prepareCommand(map[string]any{
		"aggregate": "users",
		"pipeline":  []any{map[string]any{"$out": "copy"}},
		"cursor":    map[string]any{},
	}, false)
	if err == nil {
		t.Fatal("$out must be refused when allowWrite is false")
	}
}

func TestPrepareCommandAllowsWriteWhenEnabled(t *testing.T) {
	got, err := prepareCommand(map[string]any{"dropDatabase": 1}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !got.IsWrite {
		t.Fatal("dropDatabase must be classified as write")
	}
}

func TestPrepareCommandAllowsExplainOption(t *testing.T) {
	got, err := prepareCommand(map[string]any{
		"aggregate": "users",
		"pipeline":  []any{map[string]any{"$match": map[string]any{}}},
		"cursor":    map[string]any{},
		"explain":   true,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "aggregate" || got.IsWrite {
		t.Fatalf("explain option changed classification: %+v", got)
	}
}

func TestPrepareCommandAllowsUsersInfo(t *testing.T) {
	got, err := prepareCommand(map[string]any{"usersInfo": 1}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.IsWrite {
		t.Fatal("usersInfo must stay read-only")
	}
}

func TestPrepareCommandRejectsAmbiguousKeys(t *testing.T) {
	_, err := prepareCommand(map[string]any{"ping": 1, "dropDatabase": 1}, false)
	if err == nil {
		t.Fatal("two command names must be refused")
	}
}

func TestRefuseWritePipeline(t *testing.T) {
	read := []any{map[string]any{"$match": map[string]any{"ok": true}}}
	if err := refuseWritePipeline(read, false); err != nil {
		t.Fatal(err)
	}
	write := []any{map[string]any{"$merge": map[string]any{"into": "copy"}}}
	if err := refuseWritePipeline(write, false); err == nil {
		t.Fatal("$merge must be refused when allowWrite is false")
	}
	if err := refuseWritePipeline(write, true); err != nil {
		t.Fatal(err)
	}
	nested := []any{map[string]any{"$facet": map[string]any{
		"x": []any{map[string]any{"$out": "copy"}},
	}}}
	if err := refuseWritePipeline(nested, false); err == nil {
		t.Fatal("nested $out must be refused when allowWrite is false")
	}
}

func TestPrepareCommandRejectsCaseDuplicatePipeline(t *testing.T) {
	_, err := prepareCommand(map[string]any{
		"aggregate": "users",
		"pipeline":  []any{map[string]any{"$out": "copy"}},
		"Pipeline":  []any{},
		"cursor":    map[string]any{},
	}, false)
	if err == nil {
		t.Fatal("case-duplicate pipeline keys must be refused")
	}
}

func TestPrepareCommandAllowsFindAndModifyUpdate(t *testing.T) {
	got, err := prepareCommand(map[string]any{
		"findAndModify": "users",
		"query":         map[string]any{"_id": 1},
		"update":        map[string]any{"$set": map[string]any{"ok": true}},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "findAndModify" || !got.IsWrite {
		t.Fatalf("findAndModify classified wrong: %+v", got)
	}
	if got.Doc[0].Key != "findAndModify" {
		t.Fatalf("first key = %q, want findAndModify", got.Doc[0].Key)
	}
}

func TestPrepareCommandAllowsUnknownWriteWithOptions(t *testing.T) {
	got, err := prepareCommand(map[string]any{"killOp": 12, "comment": "stop"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "killOp" || !got.IsWrite {
		t.Fatalf("killOp classified wrong: %+v", got)
	}
	if _, err := prepareCommand(map[string]any{"killOp": 12, "comment": "stop"}, false); err == nil {
		t.Fatal("killOp must be refused when allowWrite is false")
	}
	got, err = prepareCommand(map[string]any{"profile": 1, "comment": "slow"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "profile" || !got.IsWrite {
		t.Fatalf("unlisted write command classified wrong: %+v", got)
	}
}

func TestOrderedCommandUsesBSOND(t *testing.T) {
	got, err := prepareCommand(map[string]any{"ping": 1}, false)
	if err != nil {
		t.Fatal(err)
	}
	var _ bson.D = got.Doc
}
