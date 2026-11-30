package github

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestJWT(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	app := NewApp(12345, key, "")
	tok, err := app.JWT(time.Unix(1_800_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt parts: %d", len(parts))
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatalf("signature: %v", err)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var c map[string]any
	_ = json.Unmarshal(raw, &c)
	if c["iss"] != "12345" || int64(c["iat"].(float64)) != 1_800_000_000-60 || int64(c["exp"].(float64)) != 1_800_000_000+540 {
		t.Fatalf("claims: %v", c)
	}
}

func TestVerifySignature(t *testing.T) {
	body := []byte(`{"action":"opened"}`)
	sig := Sign("s3cret", body)
	if VerifySignature("s3cret", body, sig) != nil {
		t.Fatal("valid signature rejected")
	}
	for name, err := range map[string]error{
		"tampered":   VerifySignature("s3cret", []byte(`{"action":"closed"}`), sig),
		"wrong key":  VerifySignature("other", body, sig),
		"no prefix":  VerifySignature("s3cret", body, strings.TrimPrefix(sig, "sha256=")),
		"no secret":  VerifySignature("", body, sig),
		"sha1 style": VerifySignature("s3cret", body, "sha1=abc"),
	} {
		if err == nil {
			t.Errorf("%s: should be rejected", name)
		}
	}
}

func TestAddedLines(t *testing.T) {
	patch := "@@ -1,4 +1,5 @@\n import os\n-x = 1\n+x = 2\n+y = eval(z)\n keep\n@@ -20,2 +21,3 @@ def f():\n     a\n+    b\n \\ No newline at end of file"
	got := AddedLines(patch)
	for _, l := range []int{2, 3, 22} {
		if !got[l] {
			t.Errorf("line %d should be added: %v", l, got)
		}
	}
	if got[1] || got[4] || got[21] || len(got) != 3 {
		t.Errorf("unexpected added lines: %v", got)
	}
}
