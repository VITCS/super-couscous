package api

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/github"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

// fakeGitHub mimics the GitHub REST endpoints the integration uses.
type fakeGitHub struct {
	t             *testing.T
	pub           *rsa.PublicKey
	mu            sync.Mutex
	files         []map[string]any
	contents      map[string]string
	checks        []map[string]any // PATCH bodies
	created       []map[string]any // POST check-runs bodies
	reviews       []map[string]any
	comments      []map[string]any
	threads       []*fakeThread
	replies       []map[string]any
	perms         map[string]string
	issueComments []string
	reactions     []string
}

type fakeThread struct {
	ID         string
	CommentID  int64
	Body       string
	Path       string
	Resolved   bool
	ResolvedBy string
}

func (f *fakeGitHub) verifyJWT(r *http.Request) bool {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	p := strings.Split(tok, ".")
	if len(p) != 3 {
		return false
	}
	sig, _ := base64.RawURLEncoding.DecodeString(p[2])
	sum := sha256.Sum256([]byte(p[0] + "." + p[1]))
	return rsa.VerifyPKCS1v15(f.pub, crypto.SHA256, sum[:], sig) == nil
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	w.Header().Set("Content-Type", "application/json")
	j := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	installTok := r.Header.Get("Authorization") == "token ghs_test"
	p := r.URL.Path
	switch {
	case strings.HasPrefix(p, "/app/"):
		if !f.verifyJWT(r) {
			w.WriteHeader(401)
			j(map[string]string{"message": "bad jwt"})
			return
		}
		switch {
		case r.Method == "POST" && p == "/app/installations/77/access_tokens":
			j(map[string]any{"token": "ghs_test", "expires_at": time.Now().Add(time.Hour)})
		case p == "/app/installations/77":
			j(map[string]any{"id": 77, "account": map[string]any{"login": "acme", "type": "Organization"}, "created_at": time.Now().Add(-time.Minute)})
		case p == "/app/installations/99":
			j(map[string]any{"id": 99, "account": map[string]any{"login": "old", "type": "User"}, "created_at": time.Now().Add(-3 * time.Hour)})
		default:
			w.WriteHeader(404)
			j(map[string]string{"message": "Not Found"})
		}
	case !installTok:
		w.WriteHeader(401)
		j(map[string]string{"message": "Bad credentials"})
	case p == "/installation/repositories":
		j(map[string]any{"repositories": []map[string]any{{"full_name": "acme/shop"}}})
	case r.Method == "GET" && p == "/repos/acme/shop/pulls/7":
		j(map[string]any{"number": 7, "title": "Add loader", "html_url": "https://github.com/acme/shop/pull/7", "state": "open",
			"user": map[string]any{"login": "dev1"}, "head": map[string]any{"sha": "abc123"}})
	case r.Method == "POST" && p == "/repos/acme/shop/issues/7/comments":
		f.issueComments = append(f.issueComments, body["body"].(string))
		j(map[string]any{"id": 1})
	case r.Method == "POST" && strings.HasPrefix(p, "/repos/acme/shop/issues/comments/") && strings.HasSuffix(p, "/reactions"):
		f.reactions = append(f.reactions, body["content"].(string))
		j(map[string]any{"id": 1})
	case p == "/repos/acme/shop/pulls/7/files":
		j(f.files)
	case strings.HasPrefix(p, "/repos/acme/shop/contents/"):
		if r.URL.Query().Get("ref") != "abc123" || !strings.Contains(r.Header.Get("Accept"), "raw") {
			w.WriteHeader(400)
			return
		}
		path, _ := url.PathUnescape(strings.TrimPrefix(p, "/repos/acme/shop/contents/"))
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(f.contents[path]))
	case r.Method == "POST" && p == "/repos/acme/shop/check-runs":
		f.created = append(f.created, body)
		j(map[string]any{"id": 555})
	case r.Method == "PATCH" && p == "/repos/acme/shop/check-runs/555":
		f.checks = append(f.checks, body)
		j(map[string]any{"id": 555})
	case r.Method == "GET" && p == "/repos/acme/shop/pulls/7/comments":
		j(f.comments)
	case r.Method == "POST" && p == "/repos/acme/shop/pulls/7/reviews":
		f.reviews = append(f.reviews, body)
		for _, c := range body["comments"].([]any) {
			m := c.(map[string]any)
			f.comments = append(f.comments, m)
			f.threads = append(f.threads, &fakeThread{ID: "T" + jsonNum(len(f.threads)+1), CommentID: int64(1000 + len(f.threads)), Body: m["body"].(string), Path: m["path"].(string)})
		}
		j(map[string]any{"id": 1})
	case r.Method == "POST" && p == "/graphql":
		q, _ := body["query"].(string)
		vars, _ := body["variables"].(map[string]any)
		if strings.Contains(q, "resolveReviewThread") {
			for _, t := range f.threads {
				if t.ID == vars["id"] {
					t.Resolved, t.ResolvedBy = true, "bugsentry-test[bot]"
				}
			}
			j(map[string]any{"data": map[string]any{"resolveReviewThread": map[string]any{"thread": map[string]any{"id": vars["id"]}}}})
			return
		}
		if f.perms == nil { // graphql "not available": exercise the REST fallback
			w.WriteHeader(404)
			j(map[string]string{"message": "Not Found"})
			return
		}
		nodes := []any{}
		for _, t := range f.threads {
			var rb any
			if t.ResolvedBy != "" {
				rb = map[string]any{"login": t.ResolvedBy}
			}
			nodes = append(nodes, map[string]any{"id": t.ID, "isResolved": t.Resolved, "resolvedBy": rb,
				"comments": map[string]any{"nodes": []any{map[string]any{"databaseId": t.CommentID, "body": t.Body, "author": map[string]any{"login": "bugsentry-test"}}}}})
		}
		j(map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequest": map[string]any{"reviewThreads": map[string]any{
			"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""}, "nodes": nodes}}}}})
	case strings.HasPrefix(p, "/repos/acme/shop/collaborators/"):
		user := strings.TrimSuffix(strings.TrimPrefix(p, "/repos/acme/shop/collaborators/"), "/permission")
		perm := f.perms[user]
		if perm == "" {
			perm = "read"
		}
		j(map[string]any{"permission": perm})
	case r.Method == "POST" && strings.HasPrefix(p, "/repos/acme/shop/pulls/7/comments/") && strings.HasSuffix(p, "/replies"):
		body["to"] = strings.TrimSuffix(strings.TrimPrefix(p, "/repos/acme/shop/pulls/7/comments/"), "/replies")
		f.replies = append(f.replies, body)
		j(map[string]any{"id": 1})
	case r.Method == "GET" && strings.HasPrefix(p, "/repos/acme/shop/pulls/comments/"):
		id := strings.TrimPrefix(p, "/repos/acme/shop/pulls/comments/")
		for _, t := range f.threads {
			if jsonNum(t.CommentID) == id {
				j(map[string]any{"id": t.CommentID, "body": t.Body})
				return
			}
		}
		w.WriteHeader(404)
		j(map[string]string{"message": "Not Found"})
	default:
		w.WriteHeader(404)
		j(map[string]string{"message": "Not Found: " + r.Method + " " + p})
	}
}

func TestGitHubPullRequestReview(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	fg := &fakeGitHub{t: t, pub: &key.PublicKey, contents: map[string]string{
		"app.py":            "import yaml\nimport os\ndef load(d):\n    return yaml.load(d)\ndef run(p):\n    os.system(\"rm \" + p)\n\n",
		"svc/db.go":         "package svc\n\nfunc get(db *sql.DB, id string) { db.Query(fmt.Sprintf(\"SELECT %s\", id)) }\n",
		"tests/test_h.py":   "import hashlib\nx = hashlib.md5(b)\n",
		"package.json":      "{\n  \"dependencies\": {\n    \"event-stream\": \"3.3.6\"\n  }\n}\n",
		"node_modules/x.js": "eval(x)\n",
	}}
	fg.files = []map[string]any{
		{"filename": "app.py", "status": "modified", "patch": "@@ -1,4 +1,7 @@\n import yaml\n import os\n+def load(d):\n+    return yaml.load(d)\n def run(p):\n     os.system(\"rm \" + p)\n+"},
		{"filename": "svc/db.go", "status": "added", "patch": "@@ -0,0 +1,3 @@\n+package svc\n+\n+func get(db *sql.DB, id string) { db.Query(fmt.Sprintf(\"SELECT %s\", id)) }"},
		{"filename": "tests/test_h.py", "status": "added", "patch": "@@ -0,0 +1,2 @@\n+import hashlib\n+x = hashlib.md5(b)"},
		{"filename": "package.json", "status": "modified", "patch": "@@ -1,4 +1,5 @@\n {\n   \"dependencies\": {\n+    \"event-stream\": \"3.3.6\"\n   }\n }"},
		{"filename": "old.py", "status": "removed", "patch": "@@ -1 +0,0 @@\n-eval(x)"},
		{"filename": "node_modules/x.js", "status": "added", "patch": "@@ -0,0 +1 @@\n+eval(x)"},
	}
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
	me, _ := owner.must(201, "POST", "/api/auth/signup", map[string]string{"email": "gh@bugsentry.test", "password": "password-123", "name": "Gina", "org": "Acme"})
	orgID := me["user"].(map[string]any)["orgId"].(string)
	verifyEmail(t, owner, mb, "gh@bugsentry.test")
	_ = st.Write(func(db *store.DB) error {
		db.Memories = append(db.Memories, &store.Memory{ID: "mem_tests", OrgID: orgID, RuleID: "python.weak-hash-md5", PathGlob: "tests/**", Reason: "test helpers", CreatedAt: time.Now()})
		return nil
	})

	hook := func(event string, payload any, sig string) (int, map[string]any) {
		b, _ := json.Marshal(payload)
		if sig == "" {
			sig = github.Sign(secret, b)
		}
		req, _ := http.NewRequest("POST", srv.URL+"/api/webhooks/github", bytes.NewReader(b))
		req.Header.Set("X-GitHub-Event", event)
		req.Header.Set("X-Hub-Signature-256", sig)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	pr := map[string]any{"action": "opened", "installation": map[string]any{"id": 77}, "repository": map[string]any{"full_name": "acme/shop"},
		"pull_request": map[string]any{"number": 7, "title": "Add loader", "html_url": "https://github.com/acme/shop/pull/7", "state": "open",
			"user": map[string]any{"login": "dev1"}, "head": map[string]any{"sha": "abc123"}}}

	// 1. webhook security and unlinked installs
	if code, _ := hook("pull_request", pr, "sha256=deadbeef"); code != 401 {
		t.Fatalf("bad signature should be 401, got %d", code)
	}
	if _, out := hook("pull_request", pr, ""); out["result"] != "installation not linked to a BugSentry team" {
		t.Fatalf("unlinked: %v", out)
	}

	// 2. install flow: install URL carries a signed state; link verifies it with GitHub
	inst, _ := owner.must(200, "POST", "/api/integrations/github/install", nil)
	u, _ := url.Parse(inst["url"].(string))
	state := u.Query().Get("state")
	if !strings.HasPrefix(inst["url"].(string), "https://github.com/apps/bugsentry-test/installations/new?state=") || state == "" {
		t.Fatalf("install url: %v", inst)
	}
	other := newClient(t, srv.URL)
	other.must(201, "POST", "/api/auth/signup", map[string]string{"email": "eve@bugsentry.test", "password": "password-123", "name": "Eve"})
	verifyEmail(t, other, mb, "eve@bugsentry.test")
	other.must(400, "POST", "/api/integrations/github/link", map[string]any{"installationId": 77, "state": state}) // state is for Acme
	owner.must(409, "POST", "/api/integrations/github/link", map[string]any{"installationId": 99, "state": state}) // old installation
	owner.must(400, "POST", "/api/integrations/github/link", map[string]any{"installationId": 12, "state": state}) // unknown to GitHub
	linked, _ := owner.must(200, "POST", "/api/integrations/github/link", map[string]any{"installationId": 77, "state": state})
	if linked["account"] != "acme" {
		t.Fatalf("link: %v", linked)
	}
	otherInst, _ := other.must(200, "POST", "/api/integrations/github/install", nil)
	ou, _ := url.Parse(otherInst["url"].(string))
	other.must(409, "POST", "/api/integrations/github/link", map[string]any{"installationId": 77, "state": ou.Query().Get("state")})

	// 3. PR opened -> scan
	if code, out := hook("pull_request", pr, ""); code != 202 || !strings.HasPrefix(out["result"].(string), "scan started") {
		t.Fatalf("pr webhook: %d %v", code, out)
	}
	app.bg.Wait()

	fg.mu.Lock()
	if len(fg.created) != 1 || fg.created[0]["head_sha"] != "abc123" || fg.created[0]["name"] != "BugSentry" {
		t.Fatalf("check run create: %v", fg.created)
	}
	final := fg.checks[len(fg.checks)-1]
	if final["conclusion"] != "failure" || final["status"] != "completed" {
		t.Fatalf("check conclusion: %v", final)
	}
	anns := map[string]string{}
	for _, c := range fg.checks {
		for _, a := range c["output"].(map[string]any)["annotations"].([]any) {
			m := a.(map[string]any)
			anns[m["path"].(string)+":"+strings.TrimSuffix(strings.TrimSuffix(jsonNum(m["start_line"]), ".0"), "")] = m["annotation_level"].(string)
		}
	}
	want := map[string]string{"app.py:4": "warning", "svc/db.go:3": "failure", "package.json:3": "failure"}
	for k, v := range want {
		if anns[k] != v {
			t.Errorf("annotation %s: want %s, got %q (all: %v)", k, v, anns[k], anns)
		}
	}
	if _, ok := anns["app.py:6"]; ok {
		t.Error("unchanged line app.py:6 must not be reported")
	}
	for k := range anns {
		if strings.HasPrefix(k, "tests/") || strings.HasPrefix(k, "node_modules/") || strings.HasPrefix(k, "old.py") {
			t.Errorf("should be excluded: %s", k)
		}
	}
	if len(fg.reviews) != 1 || fg.reviews[0]["commit_id"] != "abc123" || fg.reviews[0]["event"] != "COMMENT" {
		t.Fatalf("review: %v", fg.reviews)
	}
	cs := fg.reviews[0]["comments"].([]any)
	if len(cs) != 3 {
		t.Fatalf("want 3 inline comments, got %d", len(cs))
	}
	foundSuggestion := false
	for _, c := range cs {
		m := c.(map[string]any)
		if m["path"] == "app.py" && jsonNum(m["line"]) == "4" && strings.Contains(m["body"].(string), "```suggestion\n    return yaml.safe_load(d)\n```") {
			foundSuggestion = true
		}
		if m["side"] != "RIGHT" || !strings.Contains(m["body"].(string), "<!-- bugsentry:") {
			t.Errorf("comment shape: %v", m)
		}
	}
	if !foundSuggestion {
		t.Errorf("app.py:4 should carry a suggested change: %v", cs)
	}
	fg.mu.Unlock()

	// 4. new push (synchronize): no duplicate comments, check runs again
	pr["action"] = "synchronize"
	hook("pull_request", pr, "")
	app.bg.Wait()
	fg.mu.Lock()
	if len(fg.reviews) != 1 || len(fg.created) != 2 {
		t.Fatalf("synchronize should re-check without duplicate comments: reviews=%d checks=%d", len(fg.reviews), len(fg.created))
	}
	fg.mu.Unlock()

	// 5. BugSentry side: status page, usage, memory hits
	status, _ := owner.must(200, "GET", "/api/integrations/github", nil)
	scans := status["prScans"].([]any)
	first := scans[len(scans)-1].(map[string]any)
	if len(scans) != 2 || first["status"] != "completed" || first["conclusion"] != "failure" || num(first["blocking"]) != 2 || num(first["comments"]) != 3 || len(first["items"].([]any)) != 3 {
		t.Fatalf("pr scans: %v", scans)
	}
	insts := status["installations"].([]any)
	if len(insts) != 1 || insts[0].(map[string]any)["repos"].([]any)[0] != "acme/shop" {
		t.Fatalf("installations: %v", insts)
	}
	st.Read(func(db *store.DB) {
		n := 0
		for _, e := range db.Usage {
			if e.Trigger == "github_pr" {
				n++
			}
		}
		if n != 2 {
			t.Errorf("want 2 github_pr usage events, got %d", n)
		}
		for _, m := range db.Memories {
			if m.ID == "mem_tests" && m.Hits != 2 {
				t.Errorf("memory hits: %d", m.Hits)
			}
		}
	})

	// 6. repository events and unlinking
	hook("installation_repositories", map[string]any{"action": "added", "installation": map[string]any{"id": 77}, "repositories_added": []any{map[string]any{"full_name": "acme/api"}}}, "")
	status, _ = owner.must(200, "GET", "/api/integrations/github", nil)
	if len(status["installations"].([]any)[0].(map[string]any)["repos"].([]any)) != 2 {
		t.Fatal("repo added event not applied")
	}
	owner.must(204, "DELETE", "/api/integrations/github/installations/77", nil)
	if _, out := hook("pull_request", pr, ""); out["result"] != "installation not linked to a BugSentry team" {
		t.Fatalf("after unlink: %v", out)
	}
}

func jsonNum(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
