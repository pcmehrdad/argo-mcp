package s3

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadAll(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("ok.yaml", "id: m1\nbaseUrl: http://192.0.2.1:9000/\naccessKey: ak\nsecretKey: sk\nregion: us-east-1\n")
	write("bad.yaml", "id: m2\nbaseUrl: http://x\n")
	write("off.yaml", "id: m3\nenabled: false\nbaseUrl: http://x\naccessKey: a\nsecretKey: s\n")
	all, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("want 1, got %d: %+v", len(all), all)
	}
	c := all[0]
	if c.BaseURL != "http://192.0.2.1:9000" || c.Region != "us-east-1" || !c.PathStyle || c.AllowWrite {
		t.Fatalf("defaults wrong: %+v", c)
	}
}

func TestParseBuckets(t *testing.T) {
	raw := []byte(`<?xml version="1.0"?>
<ListAllMyBucketsResult>
  <Owner><ID>abc</ID><DisplayName>minio</DisplayName></Owner>
  <Buckets>
    <Bucket><Name>public</Name><CreationDate>2024-01-02T03:04:05.000Z</CreationDate></Bucket>
    <Bucket><Name>private-data</Name><CreationDate>2024-02-03T00:00:00.000Z</CreationDate></Bucket>
  </Buckets>
</ListAllMyBucketsResult>`)
	buckets, owner, err := parseBuckets(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(buckets) != 2 || buckets[0]["name"] != "public" || owner["id"] != "abc" {
		t.Fatalf("parsed %+v owner %+v", buckets, owner)
	}
}

func TestParseListBucket(t *testing.T) {
	raw := []byte(`<?xml version="1.0"?><ListBucketResult><Name>public</Name><KeyCount>1</KeyCount><MaxKeys>3</MaxKeys><IsTruncated>true</IsTruncated><Contents><Key>a.txt</Key><Size>12</Size><StorageClass>STANDARD</StorageClass></Contents></ListBucketResult>`)
	got, ok := parseListBucket(raw)
	if !ok || got["bucket"] != "public" || got["truncated"] != true {
		t.Fatalf("parse: %+v ok=%v", got, ok)
	}
	objs := got["objects"].([]map[string]any)
	if len(objs) != 1 || objs[0]["key"] != "a.txt" || objs[0]["size"] != int64(12) {
		t.Fatalf("objects: %+v", objs)
	}
}

func TestWriteGuard(t *testing.T) {
	c := Credentials{AllowWrite: false, BaseURL: "http://127.0.0.1:1", AccessKey: "a", SecretKey: "s", Timeout: 1}
	_, err := do(context.Background(), c, "DELETE", "/public", nil, nil, "")
	if err == nil {
		t.Fatal("DELETE must be refused when read-only")
	}
}

func TestListPublicOmitsSecrets(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "s3")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "id: m1\nbaseUrl: http://192.0.2.1:9000\naccessKey: AKIASECRET\nsecretKey: SUPERSECRET\n"
	if err := os.WriteFile(filepath.Join(dir, "ok.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	Init(root)
	pub, err := ListPublic()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(pub)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SUPERSECRET") || strings.Contains(string(raw), "AKIASECRET") {
		t.Fatalf("secret leaked in list_instances payload: %s", raw)
	}
}

func TestSignedGetRoundTrip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 ") {
			t.Errorf("missing SigV4 header: %q", auth)
		}
		if strings.Contains(auth, "SUPERSECRET") {
			t.Errorf("secret appeared in Authorization: %q", auth)
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<ListAllMyBucketsResult><Owner><ID>abc</ID></Owner><Buckets><Bucket><Name>public</Name></Bucket></Buckets></ListAllMyBucketsResult>`))
	}))
	defer srv.Close()
	c := Credentials{BaseURL: srv.URL, AccessKey: "ak", SecretKey: "SUPERSECRET", Region: "us-east-1", PathStyle: true, Timeout: 5 * time.Second}
	res, err := do(context.Background(), c, http.MethodGet, "/", nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	buckets, owner, err := parseBuckets(res.Body)
	if err != nil || len(buckets) != 1 || buckets[0]["name"] != "public" || owner["id"] != "abc" {
		t.Fatalf("round trip: buckets=%+v owner=%+v err=%v", buckets, owner, err)
	}
}
