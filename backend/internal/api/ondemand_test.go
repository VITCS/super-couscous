package api

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/VITCS/super-couscous/backend/internal/github"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

func TestGitHubOnDemandReview(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	fg := &fakeGitHub{t: t, pub: &key.PublicKey, contents: map[string]string{"app.py": "import yaml\ndef load(d):\n    return yaml.load(d)\n"}}
	fg.files = []map[string]any{{"filename": "app.py", "status": "added", "patch": "@@ -0,0 +1,3 @@\n+import yaml\n+def load(d):\n+    return yaml.load(d)"}}
	ghSrv := httptest.NewServer(fg)
	defer ghSrv.Close()

	st, _ := store.Open(t.TempDir())
	mb := &mailbox{}
	const secret = "gh-webhook-secret"
	app := New(st, []byte("test-secret-test-secret-test-secret"), nil).WithMail(mb).WithAppURL("http://app.test").WithGitHub(GitHubConfig{
		App: github.NewApp(4242, key, ghSrv.URL), WebhookSecret: secret, AppSlug: "bugsentry-test",
	})
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()

	owner := newClient(t, srv.URL)
	owner.must(201, "POST", "/api/auth/signup", map[string]string{"email": "od@bugsentry.test", "password": "password-123", "name": "Olu", "org": "Acme"})
	verifyEmail(t, owner, mb, "od@bugsentry.test")
	inst, _ := owner.must(200, "POST", "/api/integrations/github/install", nil)
	u, _ := url.Parse(inst["url"].(string))
	owner.must(200, "POST", "/api/integrations/github/link", map[string]any{"installationId": 77, "state": u.Query().Get("state")})

	hook := func(event string, payload map[string]any) string {
		payload["installation"] = map[string]any{"id": 77}
		payload["repository"] = map[string]any{"full_name": "acme/shop"}
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", srv.URL+"/api/webhooks/github", bytes.NewReader(b))
		req.Header.Set("X-GitHub-Event", event)
		req.Header.Set("X-Hub-Signature-256", github.Sign(secret, b))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]string
		_ = json.NewDecoder(res.Body).Decode(&out)
		app.bg.Wait()
		return out["result"]
	}
	pr := func() map[string]any {
		return map[string]any{"action": "opened", "pull_request": map[string]any{"number": 7, "title": "Add loader", "state": "open",
			"html_url": "https://github.com/acme/shop/pull/7", "user": map[string]any{"login": "dev1"}, "head": map[string]any{"sha": "abc123"}}}
	}
	comment := func(body, login, assoc string) map[string]any {
		return map[string]any{"action": "created", "issue": map[string]any{"number": 7, "pull_request": map[string]any{"url": "x"}},
			"comment": map[string]any{"id": 31, "body": body, "author_association": assoc, "user": map[string]any{"login": login, "type": "User"}}}
	}
	lastScan := func() store.PRScan {
		var s store.PRScan
		st.Read(func(db *store.DB) { s = *db.PRScans[len(db.PRScans)-1] })
		return s
	}

	// review settings: managers only, auto by default
	if r, _ := owner.must(200, "GET", "/api/integrations/review-settings", nil); r["mode"] != "auto" || r["canManage"] != true {
		t.Fatalf("default settings: %v", r)
	}
	owner.must(400, "PUT", "/api/integrations/review-settings", map[string]string{"mode": "sometimes"})
	owner.must(200, "PUT", "/api/integrations/review-settings", map[string]string{"mode": "on_demand"})

	// on demand: opening a PR doesn't review it
	if res := hook("pull_request", pr()); !strings.HasPrefix(res, "on-demand mode") || len(fg.created) != 0 {
		t.Fatalf("on-demand PR open should wait: %q, %d checks", res, len(fg.created))
	}
	// an ordinary comment does nothing
	if res := hook("issue_comment", comment("looks good", "dev1", "MEMBER")); res != "no command" {
		t.Fatalf("plain comment: %q", res)
	}
	// someone without write access is refused
	hook("issue_comment", comment("/bugsentry review", "drive-by", "NONE"))
	if len(fg.created) != 0 || len(fg.issueComments) != 1 || fg.issueComments[0] != reviewDeniedMsg {
		t.Fatalf("outsider request should be refused: checks=%d comments=%v", len(fg.created), fg.issueComments)
	}
	// a member asks: acknowledged with 👀, then a full review
	if res := hook("issue_comment", comment("Ready for a look.\n/bugsentry review", "maya", "MEMBER")); res != "review requested" {
		t.Fatalf("member request: %q", res)
	}
	if len(fg.reactions) != 1 || fg.reactions[0] != "eyes" || len(fg.created) != 1 || len(fg.reviews) != 1 {
		t.Fatalf("member request should review: reactions=%v checks=%d reviews=%d", fg.reactions, len(fg.created), len(fg.reviews))
	}
	if s := lastScan(); s.Trigger != "command" || s.RequestedBy != "maya" || s.Status != "completed" || s.HeadSHA != "abc123" || s.Title != "Add loader" {
		t.Fatalf("command scan: %+v", s)
	}
	// "Re-run" on BugSentry's check reviews again; another app's check is ignored
	if res := hook("check_run", map[string]any{"action": "rerequested", "sender": map[string]any{"login": "maya"},
		"check_run": map[string]any{"head_sha": "abc123", "app": map[string]any{"id": 4242}, "pull_requests": []any{map[string]any{"number": 7}}}}); res != "re-review started" {
		t.Fatalf("rerun: %q", res)
	}
	if s := lastScan(); s.Trigger != "rerun" || len(fg.created) != 2 {
		t.Fatalf("rerun scan: %+v checks=%d", s, len(fg.created))
	}
	if res := hook("check_suite", map[string]any{"action": "rerequested", "check_suite": map[string]any{"app": map[string]any{"id": 1}, "pull_requests": []any{map[string]any{"number": 7}}}}); res != "not our check" {
		t.Fatalf("other app's suite: %q", res)
	}

	// back to automatic: opening a PR reviews it again
	owner.must(200, "PUT", "/api/integrations/review-settings", map[string]string{"mode": "auto"})
	if res := hook("pull_request", pr()); !strings.HasPrefix(res, "scan started") {
		t.Fatalf("auto mode: %q", res)
	}
	if s := lastScan(); s.Trigger != "auto" || len(fg.created) != 3 {
		t.Fatalf("auto scan: %+v", s)
	}
	// /bugsentry review still works in auto mode (forces a fresh review)
	hook("issue_comment", comment("/bugsentry review", "maya", "COLLABORATOR"))
	if len(fg.created) != 4 {
		t.Fatalf("explicit request in auto mode should review, checks=%d", len(fg.created))
	}
}
