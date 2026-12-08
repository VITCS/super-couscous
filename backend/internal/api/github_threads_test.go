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
	"github.com/VITCS/super-couscous/backend/internal/scm"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

// TestGitHubThreadLifecycle: fixed issues get resolved; people's dismissals
// (resolving a thread or /bugsentry commands) flow back into triage.
func TestGitHubThreadLifecycle(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	fg := &fakeGitHub{t: t, pub: &key.PublicKey, perms: map[string]string{"maint": "write"}, contents: map[string]string{
		"app.py":       "import yaml\nimport os\ndef load(d):\n    return yaml.load(d)\n",
		"svc/db.go":    "package svc\n\nfunc get(db *sql.DB, id string) { db.Query(fmt.Sprintf(\"SELECT %s\", id)) }\n",
		"package.json": "{\n  \"dependencies\": {\n    \"event-stream\": \"3.3.6\"\n  }\n}\n",
	}}
	fg.files = []map[string]any{
		{"filename": "app.py", "status": "modified", "patch": "@@ -1,2 +1,4 @@\n import yaml\n import os\n+def load(d):\n+    return yaml.load(d)"},
		{"filename": "svc/db.go", "status": "added", "patch": "@@ -0,0 +1,3 @@\n+package svc\n+\n+func get(db *sql.DB, id string) { db.Query(fmt.Sprintf(\"SELECT %s\", id)) }"},
		{"filename": "package.json", "status": "modified", "patch": "@@ -1,4 +1,5 @@\n {\n   \"dependencies\": {\n+    \"event-stream\": \"3.3.6\"\n   }\n }"},
	}
	ghSrv := httptest.NewServer(fg)
	defer ghSrv.Close()
	st, _ := store.Open(t.TempDir())
	mb := &mailbox{}
	const secret = "gh-webhook-secret"
	app := New(st, []byte("test-secret-test-secret-test-secret"), nil).WithMail(mb).WithGitHub(GitHubConfig{
		App: github.NewApp(4242, key, ghSrv.URL), WebhookSecret: secret, AppSlug: "bugsentry-test"})
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()

	owner := newClient(t, srv.URL)
	me, _ := owner.must(201, "POST", "/api/auth/signup", map[string]string{"email": "lc@bugsentry.test", "password": "password-123", "name": "Lee", "org": "Acme"})
	orgID := me["user"].(map[string]any)["orgId"].(string)
	verifyEmail(t, owner, mb, "lc@bugsentry.test")
	inst, _ := owner.must(200, "POST", "/api/integrations/github/install", nil)
	u, _ := url.Parse(inst["url"].(string))
	owner.must(200, "POST", "/api/integrations/github/link", map[string]any{"installationId": 77, "state": u.Query().Get("state")})

	hook := func(event string, payload map[string]any) map[string]any {
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", srv.URL+"/api/webhooks/github", bytes.NewReader(b))
		req.Header.Set("X-GitHub-Event", event)
		req.Header.Set("X-Hub-Signature-256", github.Sign(secret, b))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		app.bg.Wait()
		return out
	}
	prBase := func(action string) map[string]any {
		return map[string]any{"action": action, "installation": map[string]any{"id": 77}, "repository": map[string]any{"full_name": "acme/shop"},
			"pull_request": map[string]any{"number": 7, "title": "x", "html_url": "https://github.com/acme/shop/pull/7", "state": "open",
				"user": map[string]any{"login": "dev1"}, "head": map[string]any{"sha": "abc123"}}}
	}
	threadFor := func(path string) *fakeThread {
		for _, th := range fg.threads {
			if th.Path == path {
				return th
			}
		}
		t.Fatalf("no thread for %s", path)
		return nil
	}
	lastScan := func() store.PRScan {
		var s store.PRScan
		st.Read(func(db *store.DB) { s = *db.PRScans[len(db.PRScans)-1] })
		return s
	}

	// 1. first scan: 3 threads
	hook("pull_request", prBase("opened"))
	if len(fg.threads) != 3 {
		t.Fatalf("want 3 threads, got %d", len(fg.threads))
	}
	pkgFP := scm.FingerprintOf(threadFor("package.json").Body)
	dbFP := scm.FingerprintOf(threadFor("svc/db.go").Body)

	// 2. the YAML bug is fixed -> BugSentry replies and resolves that thread
	fg.mu.Lock()
	fg.contents["app.py"] = "import yaml\nimport os\ndef load(d):\n    return yaml.safe_load(d)\n"
	fg.files[0]["patch"] = "@@ -1,2 +1,4 @@\n import yaml\n import os\n+def load(d):\n+    return yaml.safe_load(d)"
	fg.mu.Unlock()
	hook("pull_request", prBase("synchronize"))
	if th := threadFor("app.py"); !th.Resolved || th.ResolvedBy != "bugsentry-test[bot]" {
		t.Fatalf("fixed thread should be resolved by the bot: %+v", th)
	}
	if !strings.Contains(fg.replies[len(fg.replies)-1]["body"].(string), "Fixed in abc123") {
		t.Fatalf("missing fixed reply: %v", fg.replies)
	}
	if s := lastScan(); s.Resolved != 1 || len(fg.threads) != 3 {
		t.Fatalf("resolved=%d threads=%d", s.Resolved, len(fg.threads))
	}

	// 3. a maintainer resolves the Go thread on GitHub (dismissal) -> suppression at the next scan;
	//    an outsider resolving the malware thread is not trusted and BugSentry doesn't re-post it
	fg.mu.Lock()
	threadFor("svc/db.go").Resolved, threadFor("svc/db.go").ResolvedBy = true, "maint"
	threadFor("package.json").Resolved, threadFor("package.json").ResolvedBy = true, "outsider"
	fg.mu.Unlock()
	hook("pull_request", prBase("synchronize"))
	s := lastScan()
	if s.Dismissed != 1 || len(s.Items) != 1 || s.Items[0].Path != "package.json" || len(fg.threads) != 3 {
		t.Fatalf("after dismissal: dismissed=%d items=%v threads=%d", s.Dismissed, s.Items, len(fg.threads))
	}
	_, list := owner.must(200, "GET", "/api/suppressions", nil)
	if len(list) != 1 || list[0].(map[string]any)["by"] != "maint" || list[0].(map[string]any)["fingerprint"] != dbFP {
		t.Fatalf("suppressions: %v", list)
	}

	// 4. reply commands: outsiders are refused, members can ignore
	comment := func(assoc, login, body string, inReplyTo int64) map[string]any {
		p := prBase("created")
		p["comment"] = map[string]any{"id": 5000, "body": body, "in_reply_to_id": inReplyTo, "author_association": assoc, "html_url": "https://github.com/x", "user": map[string]any{"login": login, "type": "User"}}
		return hook("pull_request_review_comment", p)
	}
	pkg := threadFor("package.json")
	comment("NONE", "outsider", "/bugsentry ignore lol", pkg.CommentID)
	if !strings.Contains(fg.replies[len(fg.replies)-1]["body"].(string), "Only repository members") {
		t.Fatal("outsider command should be refused")
	}
	if out := comment("MEMBER", "maint", "/bugsentry ignore vendored test fixture", pkg.CommentID); out["result"] != "command ignore" {
		t.Fatalf("member command: %v", out)
	}
	if !strings.Contains(fg.replies[len(fg.replies)-1]["body"].(string), "Marked as **false positive**") {
		t.Fatalf("ignore reply: %v", fg.replies[len(fg.replies)-1])
	}
	_, list = owner.must(200, "GET", "/api/suppressions", nil)
	if len(list) != 2 {
		t.Fatalf("want 2 suppressions, got %v", list)
	}

	// 5. project scans respect dismissals from code review
	proj, _ := owner.must(201, "POST", "/api/projects", map[string]any{"name": "shop", "files": []map[string]string{{"path": "package.json", "content": fg.contents["package.json"]}}})
	owner.must(200, "POST", "/api/projects/"+proj["id"].(string)+"/scan", nil)
	fl, _ := owner.must(200, "GET", "/api/findings?status=ignored", nil)
	found := false
	for _, f := range fl["findings"].([]any) {
		m := f.(map[string]any)
		if m["fingerprint"] == pkgFP && strings.Contains(m["triageReason"].(string), "Dismissed on GitHub by maint: vendored test fixture") {
			found = true
		}
	}
	if !found {
		t.Fatalf("project finding should be ignored by the GitHub dismissal: %v", fl["findings"])
	}

	// 6. unresolving on GitHub reopens; bot-originated thread events are ignored
	thread := func(action, sender, senderType, body string) map[string]any {
		p := prBase(action)
		p["sender"] = map[string]any{"login": sender, "type": senderType}
		p["thread"] = map[string]any{"node_id": "T2", "comments": []any{map[string]any{"id": 1, "body": body}}}
		return hook("pull_request_review_thread", p)
	}
	if out := thread("resolved", "bugsentry-test[bot]", "Bot", threadFor("svc/db.go").Body); out["result"] != "ignored thread event" {
		t.Fatalf("bot thread event: %v", out)
	}
	if out := thread("unresolved", "outsider", "User", threadFor("svc/db.go").Body); out["result"] != "sender lacks write access" {
		t.Fatalf("outsider unresolve: %v", out)
	}
	if out := thread("unresolved", "maint", "User", threadFor("svc/db.go").Body); out["result"] != "triage updated (unresolved)" {
		t.Fatalf("maintainer unresolve: %v", out)
	}
	_, list = owner.must(200, "GET", "/api/suppressions", nil)
	if len(list) != 1 {
		t.Fatalf("unresolve should remove the suppression: %v", list)
	}
	_ = orgID
}
