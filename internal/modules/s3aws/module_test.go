package s3aws

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRequestURLVirtualHost(t *testing.T) {
	c := Credentials{BaseURL: "https://s3.eu-west-1.amazonaws.com", Region: "eu-west-1"}
	got, err := requestURL(c, "/my-bucket/logs/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://my-bucket.s3.eu-west-1.amazonaws.com/logs/a.txt" {
		t.Fatalf("virtual host = %q", got)
	}
	got, err = requestURL(c, "/")
	if err != nil || got != "https://s3.eu-west-1.amazonaws.com/" {
		t.Fatalf("list buckets url = %q %v", got, err)
	}
	got, err = requestURL(c, "/my.bucket/key")
	if err != nil || got != "https://s3.eu-west-1.amazonaws.com/my.bucket/key" {
		t.Fatalf("dotted bucket must stay path-style, got %q", got)
	}
}

func TestLoadAllDefaultsEndpoint(t *testing.T) {
	dir := t.TempDir()
	body := "id: aws1\nregion: eu-central-1\naccessKey: AKIA\nsecretKey: secret\nsessionToken: tok\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("got %d", len(all))
	}
	c := all[0]
	if c.BaseURL != "https://s3.eu-central-1.amazonaws.com" || c.Token != "tok" || c.PathStyle || c.AllowWrite {
		t.Fatalf("defaults: %+v", c)
	}
}

func TestWriteGuard(t *testing.T) {
	c := Credentials{BaseURL: "https://s3.us-east-1.amazonaws.com", Region: "us-east-1", AccessKey: "a", SecretKey: "s", Timeout: 1}
	_, err := do(context.Background(), c, "PUT", "/bucket/key", nil, []byte("x"), "text/plain")
	if err == nil {
		t.Fatal("PUT must be refused when read-only")
	}
}

func TestListPublicOmitsSecrets(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "s3-aws")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "id: aws1\nregion: eu-west-1\naccessKey: AKIASECRET\nsecretKey: SUPERSECRET\nsessionToken: TOKENSECRET\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(body), 0o600); err != nil {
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
	text := string(raw)
	for _, secret := range []string{"SUPERSECRET", "AKIASECRET", "TOKENSECRET"} {
		if strings.Contains(text, secret) {
			t.Fatalf("secret %q leaked in list_instances payload: %s", secret, raw)
		}
	}
}
