package api

import (
	"net/http/httptest"
	"testing"

	"github.com/VITCS/super-couscous/backend/internal/store"
)

func TestEmailVerificationAndPasswordReset(t *testing.T) {
	st, _ := store.Open(t.TempDir())
	mb := &mailbox{}
	srv := httptest.NewServer(New(st, []byte("test-secret-test-secret-test-secret"), nil).WithAppURL("http://app.test").WithMail(mb).Handler())
	defer srv.Close()

	// --- verification
	u := newClient(t, srv.URL)
	res, _ := u.must(201, "POST", "/api/auth/signup", map[string]string{"email": "vera@bugsentry.test", "password": "first-pass-1", "name": "Vera"})
	if res["user"].(map[string]any)["emailVerified"] != false || mb.count("vera@bugsentry.test", "Verify your email") != 1 {
		t.Fatalf("signup should send a verification email and start unverified: %v", res)
	}
	// unverified: normal use works, sensitive actions don't
	u.must(201, "POST", "/api/projects/sample", nil)
	code, body, _ := u.do("POST", "/api/me/api-token", nil)
	if code != 403 || body["code"] != "email_unverified" {
		t.Fatalf("api token should need verification: %d %v", code, body)
	}
	u.must(403, "POST", "/api/billing/change", map[string]any{"plan": "team", "seats": 1})
	u.must(429, "POST", "/api/auth/resend-verification", nil) // cooldown right after signup

	anon := newClient(t, srv.URL)
	anon.must(400, "POST", "/api/auth/verify-email", map[string]string{"token": "bogus"})
	tok := mb.token(t, "vera@bugsentry.test", "/verify-email?token=")
	anon.must(200, "POST", "/api/auth/verify-email", map[string]string{"token": tok}) // works without being signed in
	anon.must(400, "POST", "/api/auth/verify-email", map[string]string{"token": tok}) // single use
	me, _ := u.must(200, "GET", "/api/me", nil)
	if me["emailVerified"] != true {
		t.Fatal("user should be verified")
	}
	u.must(200, "POST", "/api/me/api-token", nil)
	if r, _ := u.must(200, "POST", "/api/auth/resend-verification", nil); r["alreadyVerified"] != true {
		t.Fatalf("resend after verifying: %v", r)
	}

	// --- forgot password: same answer for unknown emails, and no email sent
	unknown, _ := anon.must(200, "POST", "/api/auth/forgot-password", map[string]string{"email": "nobody@bugsentry.test"})
	known, _ := anon.must(200, "POST", "/api/auth/forgot-password", map[string]string{"email": "VERA@bugsentry.test"})
	if unknown["message"] != known["message"] || mb.count("nobody@bugsentry.test", "Reset") != 0 || mb.count("vera@bugsentry.test", "Reset your") != 1 {
		t.Fatalf("forgot-password must not reveal accounts: %v vs %v", unknown, known)
	}
	anon.must(200, "POST", "/api/auth/forgot-password", map[string]string{"email": "vera@bugsentry.test"}) // rate limited silently
	if mb.count("vera@bugsentry.test", "Reset your") != 1 {
		t.Fatal("a second reset email within a minute should be suppressed")
	}

	// --- reset password
	reset := mb.token(t, "vera@bugsentry.test", "/reset-password?token=")
	anon.must(400, "POST", "/api/auth/reset-password", map[string]string{"token": reset, "password": "short"})
	anon.must(400, "POST", "/api/auth/reset-password", map[string]string{"token": "bogus", "password": "new-pass-123"})
	other := newClient(t, srv.URL) // a second, already signed-in session
	other.must(200, "POST", "/api/auth/login", map[string]string{"email": "vera@bugsentry.test", "password": "first-pass-1"})
	other.must(200, "GET", "/api/me", nil)

	fresh := newClient(t, srv.URL)
	fresh.must(200, "POST", "/api/auth/reset-password", map[string]string{"token": reset, "password": "new-pass-123"})
	fresh.must(200, "GET", "/api/me", nil)                                                                           // signed in by the reset
	anon.must(400, "POST", "/api/auth/reset-password", map[string]string{"token": reset, "password": "x-pass-1234"}) // single use

	other.must(401, "GET", "/api/me", nil) // old sessions revoked
	u.must(401, "GET", "/api/me", nil)
	anon.must(401, "POST", "/api/auth/login", map[string]string{"email": "vera@bugsentry.test", "password": "first-pass-1"})
	anon.must(200, "POST", "/api/auth/login", map[string]string{"email": "vera@bugsentry.test", "password": "new-pass-123"})
	if mb.count("vera@bugsentry.test", "password was changed") != 1 {
		t.Fatal("a password-changed notice should be emailed")
	}

	// --- reset also verifies an unverified inbox
	w := newClient(t, srv.URL)
	w.must(201, "POST", "/api/auth/signup", map[string]string{"email": "walt@bugsentry.test", "password": "walt-pass-1", "name": "Walt"})
	anon.must(200, "POST", "/api/auth/forgot-password", map[string]string{"email": "walt@bugsentry.test"})
	r2, _ := anon.must(200, "POST", "/api/auth/reset-password", map[string]string{"token": mb.token(t, "walt@bugsentry.test", "/reset-password?token="), "password": "walt-pass-2"})
	if r2["user"].(map[string]any)["emailVerified"] != true {
		t.Fatal("reset should mark the email verified")
	}
}
