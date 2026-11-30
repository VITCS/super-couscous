package dodo

import (
	"encoding/base64"
	"errors"
	"strconv"
	"testing"
	"time"
)

func TestVerifyWebhook(t *testing.T) {
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("super-secret-key-material-123456"))
	body := []byte(`{"type":"subscription.active","data":{}}`)
	now := time.Unix(1_800_000_000, 0)
	ts := strconv.FormatInt(now.Unix(), 10)
	sig := Sign(secret, "msg_1", ts, body)

	if err := VerifyWebhook(secret, "msg_1", ts, sig, body, now); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	// multiple signatures, one valid (key rotation)
	if err := VerifyWebhook(secret, "msg_1", ts, "v1,AAAA "+sig, body, now); err != nil {
		t.Fatalf("rotated signature list rejected: %v", err)
	}
	cases := map[string]func() error{
		"tampered body": func() error { return VerifyWebhook(secret, "msg_1", ts, sig, []byte(`{"type":"x"}`), now) },
		"other id":      func() error { return VerifyWebhook(secret, "msg_2", ts, sig, body, now) },
		"stale":         func() error { return VerifyWebhook(secret, "msg_1", ts, sig, body, now.Add(6*time.Minute)) },
		"missing":       func() error { return VerifyWebhook(secret, "msg_1", ts, "", body, now) },
		"wrong version": func() error { return VerifyWebhook(secret, "msg_1", ts, "v2"+sig[2:], body, now) },
	}
	for name, fn := range cases {
		if err := fn(); !errors.Is(err, ErrBadSignature) {
			t.Errorf("%s: want ErrBadSignature, got %v", name, err)
		}
	}
}
