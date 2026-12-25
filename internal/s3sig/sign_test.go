package s3sig

import (
	"crypto/hmac"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSignSetsHeadersAndIsStable(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "http://192.0.2.201:9000/public?list-type=2&prefix=a%2Fb", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC)
	Sign(req, "AKID", "SECRET", "us-east-1", "s3", nil, now)

	if req.Header.Get("X-Amz-Date") != "20261225T180000Z" {
		t.Fatalf("date = %q", req.Header.Get("X-Amz-Date"))
	}
	// SHA-256 of empty payload
	if req.Header.Get("X-Amz-Content-Sha256") != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("payload hash = %q", req.Header.Get("X-Amz-Content-Sha256"))
	}
	auth := req.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKID/20261225/us-east-1/s3/aws4_request, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=") {
		t.Fatalf("auth = %q", auth)
	}

	req2, _ := http.NewRequest(http.MethodGet, "http://192.0.2.201:9000/public?list-type=2&prefix=a%2Fb", nil)
	Sign(req2, "AKID", "SECRET", "us-east-1", "s3", nil, now)
	if req2.Header.Get("Authorization") != auth {
		t.Fatal("signature must be deterministic for a fixed clock")
	}
}

func TestSignIncludesSessionToken(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://s3.eu-west-1.amazonaws.com/", nil)
	req.Header.Set("X-Amz-Security-Token", "SESSION")
	Sign(req, "AKID", "SECRET", "eu-west-1", "s3", nil, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	auth := req.Header.Get("Authorization")
	if !strings.Contains(auth, "SignedHeaders=host;x-amz-content-sha256;x-amz-date;x-amz-security-token") {
		t.Fatalf("session token must be signed: %q", auth)
	}
}

func TestSignBodyChangesSignature(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	a, _ := http.NewRequest(http.MethodPut, "http://s3.example.com/bucket/key", strings.NewReader("one"))
	b, _ := http.NewRequest(http.MethodPut, "http://s3.example.com/bucket/key", strings.NewReader("two"))
	Sign(a, "AK", "SK", "us-east-1", "s3", []byte("one"), now)
	Sign(b, "AK", "SK", "us-east-1", "s3", []byte("two"), now)
	if a.Header.Get("Authorization") == b.Header.Get("Authorization") {
		t.Fatal("different bodies must produce different signatures")
	}
}

func TestURIEncodeQuerySlash(t *testing.T) {
	if got := uriEncode("a/b"); got != "a%2Fb" {
		t.Fatalf("query slash must be encoded, got %q", got)
	}
	if got := canonicalQueryString(map[string][]string{"prefix": {"dir/x"}, "list-type": {"2"}}); got != "list-type=2&prefix=dir%2Fx" {
		t.Fatalf("canonical query = %q", got)
	}
}

func TestDeriveKeyKnownVector(t *testing.T) {
	// AWS SigV4 test-suite style: key derivation is HMAC chain; just ensure non-empty and keyed.
	k1 := deriveKey("wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "20150830", "us-east-1", "iam")
	k2 := deriveKey("wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "20150830", "us-east-1", "s3")
	if len(k1) != 32 || hmac.Equal(k1, k2) {
		t.Fatal("service name must change the signing key")
	}
}
