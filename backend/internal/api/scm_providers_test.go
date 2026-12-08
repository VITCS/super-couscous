package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/VITCS/super-couscous/backend/internal/bitbucket"
	"github.com/VITCS/super-couscous/backend/internal/scm"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

var prContents = map[string]string{
	"app.py":       "import yaml\nimport os\ndef load(d):\n    return yaml.load(d)\n",
	"svc/db.go":    "package svc\n\nfunc get(db *sql.DB, id string) { db.Query(fmt.Sprintf(\"SELECT %s\", id)) }\n",
	"package.json": "{\n  \"dependencies\": {\n    \"event-stream\": \"3.3.6\"\n  }\n}\n",
}

const prDiff = "diff --git a/app.py b/app.py\n--- a/app.py\n+++ b/app.py\n@@ -1,2 +1,4 @@\n import yaml\n import os\n+def load(d):\n+    return yaml.load(d)\n" +
	"diff --git a/svc/db.go b/svc/db.go\nnew file mode 100644\n--- /dev/null\n+++ b/svc/db.go\n@@ -0,0 +1,3 @@\n+package svc\n+\n+func get(db *sql.DB, id string) { db.Query(fmt.Sprintf(\"SELECT %s\", id)) }\n" +
	"diff --git a/package.json b/package.json\n--- a/package.json\n+++ b/package.json\n@@ -1,4 +1,5 @@\n {\n   \"dependencies\": {\n+    \"event-stream\": \"3.3.6\"\n   }\n }\n"

// ======================= fake GitLab =======================

type glNote struct {
	ID         int64          `json:"id"`
	Body       string         `json:"body"`
	Author     map[string]any `json:"author"`
	Resolvable bool           `json:"resolvable"`
	Resolved   bool           `json:"resolved"`
	ResolvedBy map[string]any `json:"resolved_by"`
}
type glDiscussion struct {
	ID       string    `json:"id"`
	Notes    []*glNote `json:"notes"`
	Position map[string]any
}

type fakeGitLab struct {
	mu          sync.Mutex
	contents    map[string]string
	hookToken   string
	hookDeleted bool
	statuses    []string
	disc        []*glDiscussion
	notes       []string
	lastToken   string
}

func (f *fakeGitLab) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastToken = r.Header.Get("PRIVATE-TOKEN")
	if f.lastToken != "glpat-secret" {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"message":"401 Unauthorized"}`))
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	p := r.URL.EscapedPath()
	j := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
	bot := map[string]any{"id": 900, "username": "bugsentry-bot"}
	mr := "/api/v4/projects/42/merge_requests/3"
	switch {
	case p == "/api/v4/projects/acme%2Fshop":
		j(map[string]any{"id": 42, "path_with_namespace": "acme/shop", "web_url": "https://gitlab.example/acme/shop", "visibility": "private"})
	case p == "/api/v4/user":
		j(bot)
	case r.Method == "POST" && p == "/api/v4/projects/42/hooks":
		f.hookToken = body["token"].(string)
		j(map[string]any{"id": 5})
	case r.Method == "DELETE" && p == "/api/v4/projects/42/hooks/5":
		f.hookDeleted = true
		w.WriteHeader(204)
	case p == mr:
		j(map[string]any{"iid": 3, "title": "MR", "sha": "def456", "state": "opened", "diff_refs": map[string]any{"base_sha": "b1", "head_sha": "def456", "start_sha": "s1"}})
	case p == mr+"/diffs":
		var out []any
		for _, fc := range scm.SplitUnifiedDiff(prDiff) {
			out = append(out, map[string]any{"old_path": fc.Path, "new_path": fc.Path, "diff": fc.Patch, "deleted_file": false})
		}
		j(out)
	case strings.HasPrefix(p, "/api/v4/projects/42/repository/files/"):
		path, _ := url.PathUnescape(strings.TrimSuffix(strings.TrimPrefix(p, "/api/v4/projects/42/repository/files/"), "/raw"))
		_, _ = w.Write([]byte(f.contents[path]))
	case r.Method == "POST" && p == "/api/v4/projects/42/statuses/def456":
		f.statuses = append(f.statuses, body["state"].(string))
		j(map[string]any{})
	case r.Method == "GET" && p == mr+"/discussions":
		j(f.disc)
	case r.Method == "POST" && p == mr+"/discussions":
		d := &glDiscussion{ID: fmt.Sprintf("d%d", len(f.disc)+1), Position: body["position"].(map[string]any),
			Notes: []*glNote{{ID: int64(100 + len(f.disc)), Body: body["body"].(string), Author: bot, Resolvable: true}}}
		f.disc = append(f.disc, d)
		j(d)
	case r.Method == "POST" && p == mr+"/notes":
		f.notes = append(f.notes, body["body"].(string))
		j(map[string]any{})
	case strings.HasPrefix(p, mr+"/discussions/"):
		rest := strings.TrimPrefix(p, mr+"/discussions/")
		id, sub, _ := strings.Cut(rest, "/")
		var d *glDiscussion
		for _, x := range f.disc {
			if x.ID == id {
				d = x
			}
		}
		if d == nil {
			w.WriteHeader(404)
			return
		}
		switch {
		case r.Method == "GET":
			j(d)
		case r.Method == "POST" && sub == "notes":
			d.Notes = append(d.Notes, &glNote{ID: 999, Body: body["body"].(string), Author: bot})
			j(map[string]any{})
		case r.Method == "PUT":
			d.Notes[0].Resolved = r.URL.Query().Get("resolved") == "true"
			d.Notes[0].ResolvedBy = bot
			j(d)
		}
	case strings.HasPrefix(p, "/api/v4/projects/42/members/all/"):
		switch strings.TrimPrefix(p, "/api/v4/projects/42/members/all/") {
		case "901":
			j(map[string]any{"access_level": 30})
		case "902":
			j(map[string]any{"access_level": 10})
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"message":"404 Not found"}`))
		}
	default:
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"message":"404 ` + r.Method + " " + p + `"}`))
	}
}

func newSCMApp(t *testing.T, bitbucketAPI string) (*API, *httptest.Server, *store.Store, *client) {
	return newSCMAppWith(t, SCMConfig{PublicAPIURL: "https://hooks.bugsentry.test", AllowPrivate: true, BitbucketAPI: bitbucketAPI})
}

func newSCMAppWith(t *testing.T, cfg SCMConfig) (*API, *httptest.Server, *store.Store, *client) {
	st, _ := store.Open(t.TempDir())
	mb := &mailbox{}
	app := New(st, []byte("test-secret-test-secret-test-secret"), nil).WithMail(mb).WithAppURL("http://app.test").WithSCM(cfg)
	srv := httptest.NewServer(app.Handler())
	owner := newClient(t, srv.URL)
	owner.must(201, "POST", "/api/auth/signup", map[string]string{"email": "scm@bugsentry.test", "password": "password-123", "name": "Sam", "org": "Acme"})
	verifyEmail(t, owner, mb, "scm@bugsentry.test")
	return app, srv, st, owner
}

func TestGitLabMergeRequestReview(t *testing.T) {
	fg := &fakeGitLab{contents: map[string]string{}}
	for k, v := range prContents {
		fg.contents[k] = v
	}
	gl := httptest.NewServer(fg)
	defer gl.Close()
	app, srv, st, owner := newSCMApp(t, "")
	defer srv.Close()

	owner.must(400, "POST", "/api/integrations/scm", map[string]any{"provider": "gitlab", "baseUrl": gl.URL, "repo": "acme/shop", "token": "wrong"})
	conn, _ := owner.must(201, "POST", "/api/integrations/scm", map[string]any{"provider": "gitlab", "baseUrl": gl.URL, "repo": "acme/shop", "token": "glpat-secret"})
	connID := conn["id"].(string)
	if conn["hookManaged"] != true || conn["webhookSecret"] != nil || fg.hookToken == "" {
		t.Fatalf("hook should be created automatically: %v", conn)
	}
	owner.must(409, "POST", "/api/integrations/scm", map[string]any{"provider": "gitlab", "baseUrl": gl.URL, "repo": "acme/shop", "token": "glpat-secret"})
	st.Read(func(db *store.DB) {
		c := db.SCMConnections[0]
		if c.TokenEnc == "" || strings.Contains(c.TokenEnc, "glpat") || c.BotID != "900" || !c.Private {
			t.Errorf("connection not stored safely: %+v", c)
		}
	})

	send := func(token string, payload map[string]any) (int, map[string]any) {
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", srv.URL+"/api/webhooks/gitlab/"+connID, bytes.NewReader(b))
		req.Header.Set("X-Gitlab-Token", token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		app.bg.Wait()
		return res.StatusCode, out
	}
	mrEvent := func(action, oldrev string) map[string]any {
		return map[string]any{"object_kind": "merge_request", "user": map[string]any{"id": 901, "username": "dev"},
			"object_attributes": map[string]any{"iid": 3, "action": action, "state": "opened", "title": "MR", "url": "https://gitlab.example/acme/shop/-/merge_requests/3", "oldrev": oldrev, "last_commit": map[string]any{"id": "def456"}}}
	}
	if code, _ := send("nope", mrEvent("open", "")); code != 401 {
		t.Fatalf("bad token should be 401, got %d", code)
	}
	if _, out := send(fg.hookToken, mrEvent("update", "")); out["result"] != "ignored" {
		t.Fatalf("update without new commits should be ignored: %v", out)
	}

	// 1. MR opened
	send(fg.hookToken, mrEvent("open", ""))
	if strings.Join(fg.statuses, ",") != "running,failed" || len(fg.disc) != 3 || len(fg.notes) != 1 {
		t.Fatalf("statuses=%v discussions=%d notes=%d", fg.statuses, len(fg.disc), len(fg.notes))
	}
	var yamlD, dbD, pkgD *glDiscussion
	for _, d := range fg.disc {
		switch d.Position["new_path"] {
		case "app.py":
			yamlD = d
		case "svc/db.go":
			dbD = d
		case "package.json":
			pkgD = d
		}
	}
	if yamlD.Position["new_line"].(float64) != 4 || yamlD.Position["head_sha"] != "def456" || !strings.Contains(yamlD.Notes[0].Body, "```suggestion:-0+0\n    return yaml.safe_load(d)\n```") {
		t.Fatalf("yaml discussion: %+v %s", yamlD.Position, yamlD.Notes[0].Body)
	}

	// 2. fix YAML, developer resolves the Go thread, guest resolves malware thread (untrusted)
	fg.mu.Lock()
	fg.contents["app.py"] = strings.Replace(fg.contents["app.py"], "yaml.load", "yaml.safe_load", 1)
	dbD.Notes[0].Resolved, dbD.Notes[0].ResolvedBy = true, map[string]any{"id": 901, "username": "dev"}
	pkgD.Notes[0].Resolved, pkgD.Notes[0].ResolvedBy = true, map[string]any{"id": 902, "username": "guest"}
	fg.mu.Unlock()
	send(fg.hookToken, mrEvent("update", "old000"))
	if !yamlD.Notes[0].Resolved || !strings.Contains(yamlD.Notes[len(yamlD.Notes)-1].Body, "Fixed in def456") {
		t.Fatalf("fixed thread should be resolved by the bot with a reply: %+v", yamlD.Notes)
	}
	var s store.PRScan
	st.Read(func(db *store.DB) { s = *db.PRScans[len(db.PRScans)-1] })
	if s.Provider != "gitlab" || s.Dismissed != 1 || s.Resolved != 1 || len(s.Items) != 1 || len(fg.disc) != 3 {
		t.Fatalf("scan: %+v discussions=%d", s, len(fg.disc))
	}
	_, sups := owner.must(200, "GET", "/api/suppressions", nil)
	if len(sups) != 1 || sups[0].(map[string]any)["source"] != "gitlab" || sups[0].(map[string]any)["by"] != "dev" {
		t.Fatalf("suppressions: %v", sups)
	}

	// 3. note commands: guest refused, developer ignores
	note := func(uid int, user, text, disc string) {
		send(fg.hookToken, map[string]any{"object_kind": "note", "user": map[string]any{"id": uid, "username": user},
			"merge_request":     map[string]any{"iid": 3},
			"object_attributes": map[string]any{"note": text, "noteable_type": "MergeRequest", "discussion_id": disc, "url": "https://gitlab.example/n"}})
	}
	note(902, "guest", "/bugsentry ignore", pkgD.ID)
	if !strings.Contains(pkgD.Notes[len(pkgD.Notes)-1].Body, "Developer access") {
		t.Fatalf("guest should be refused: %v", pkgD.Notes[len(pkgD.Notes)-1].Body)
	}
	note(901, "dev", "/bugsentry ignore-file fixture data", pkgD.ID)
	if !strings.Contains(pkgD.Notes[len(pkgD.Notes)-1].Body, "team memory") || !pkgD.Notes[0].Resolved {
		t.Fatalf("ignore-file reply/resolve: %+v", pkgD.Notes)
	}
	_, memList := owner.must(200, "GET", "/api/memories", nil)
	if len(memList) != 1 || memList[0].(map[string]any)["pathGlob"] != "package.json" {
		t.Fatalf("memory from ignore-file: %v", memList)
	}

	// 4. disconnect removes the webhook
	owner.must(204, "DELETE", "/api/integrations/scm/"+connID, nil)
	if !fg.hookDeleted {
		t.Fatal("hook should be deleted on disconnect")
	}
	if code, _ := send(fg.hookToken, mrEvent("open", "")); code != 404 {
		t.Fatalf("deleted connection should 404, got %d", code)
	}
}

// ======================= fake Bitbucket =======================

type bbComment struct {
	ID         int64          `json:"id"`
	Content    map[string]any `json:"content"`
	User       map[string]any `json:"user"`
	Inline     map[string]any `json:"inline,omitempty"`
	Parent     map[string]any `json:"parent,omitempty"`
	Resolution map[string]any `json:"resolution,omitempty"`
}

type fakeBitbucket struct {
	mu         sync.Mutex
	contents   map[string]string
	hookSecret string
	statuses   []string
	comments   []*bbComment
	private    bool
}

func (f *fakeBitbucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer bb-token" {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"error":{"message":"Unauthorized"}}`))
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	j := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
	bot := map[string]any{"uuid": "{bot}", "display_name": "BugSentry"}
	base := "/repositories/acme/shop"
	pr := base + "/pullrequests/9"
	p := r.URL.Path
	switch {
	case p == base:
		j(map[string]any{"uuid": "{repo}", "full_name": "acme/shop", "is_private": f.private, "links": map[string]any{"html": map[string]any{"href": "https://bitbucket.org/acme/shop"}}})
	case p == "/user":
		w.WriteHeader(403) // repository access tokens can't call /user; the bot is learned from its first comment
		_, _ = w.Write([]byte(`{"error":{"message":"forbidden"}}`))
	case r.Method == "POST" && p == base+"/hooks":
		f.hookSecret = body["secret"].(string)
		j(map[string]any{"uuid": "{hook}"})
	case p == pr+"/diff":
		_, _ = w.Write([]byte(prDiff))
	case strings.HasPrefix(p, base+"/src/abc999/"):
		_, _ = w.Write([]byte(f.contents[strings.TrimPrefix(p, base+"/src/abc999/")]))
	case r.Method == "POST" && p == base+"/commit/abc999/statuses/build":
		f.statuses = append(f.statuses, body["state"].(string))
		j(map[string]any{})
	case r.Method == "GET" && p == pr+"/comments":
		j(map[string]any{"values": f.comments})
	case r.Method == "POST" && p == pr+"/comments":
		c := &bbComment{ID: int64(500 + len(f.comments)), Content: body["content"].(map[string]any), User: bot}
		if in, ok := body["inline"].(map[string]any); ok {
			c.Inline = in
		}
		if par, ok := body["parent"].(map[string]any); ok {
			c.Parent = par
		}
		f.comments = append(f.comments, c)
		j(c)
	case strings.HasPrefix(p, pr+"/comments/"):
		rest := strings.TrimPrefix(p, pr+"/comments/")
		id, sub, _ := strings.Cut(rest, "/")
		for _, c := range f.comments {
			if fmt.Sprint(c.ID) == id {
				if sub == "resolve" {
					c.Resolution = map[string]any{"user": bot}
				}
				j(c)
				return
			}
		}
		w.WriteHeader(404)
	default:
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"error":{"message":"not found ` + r.Method + " " + p + `"}}`))
	}
}

func TestBitbucketPullRequestReview(t *testing.T) {
	fb := &fakeBitbucket{contents: map[string]string{}, private: true}
	for k, v := range prContents {
		fb.contents[k] = v
	}
	bb := httptest.NewServer(fb)
	defer bb.Close()
	app, srv, st, owner := newSCMApp(t, bb.URL)
	defer srv.Close()

	conn, _ := owner.must(201, "POST", "/api/integrations/scm", map[string]any{"provider": "bitbucket", "repo": "acme/shop", "token": "bb-token"})
	connID := conn["id"].(string)
	if conn["hookManaged"] != true || fb.hookSecret == "" {
		t.Fatalf("hook: %v", conn)
	}
	send := func(event string, payload map[string]any, sig string) (int, map[string]any) {
		b, _ := json.Marshal(payload)
		if sig == "" {
			sig = bitbucket.Sign(fb.hookSecret, b)
		}
		req, _ := http.NewRequest("POST", srv.URL+"/api/webhooks/bitbucket/"+connID, bytes.NewReader(b))
		req.Header.Set("X-Event-Key", event)
		req.Header.Set("X-Hub-Signature", sig)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		app.bg.Wait()
		return res.StatusCode, out
	}
	prPayload := map[string]any{"id": 9, "title": "PR", "state": "OPEN", "author": map[string]any{"display_name": "Dev"},
		"source": map[string]any{"commit": map[string]any{"hash": "abc999"}}, "links": map[string]any{"html": map[string]any{"href": "https://bitbucket.org/acme/shop/pull-requests/9"}}}
	if code, _ := send("pullrequest:created", map[string]any{"pullrequest": prPayload}, "sha256=00"); code != 401 {
		t.Fatalf("bad signature should be 401, got %d", code)
	}

	// 1. PR created: build status, inline comments, summary; bot identity learned
	send("pullrequest:created", map[string]any{"pullrequest": prPayload, "actor": map[string]any{"uuid": "{dev}"}}, "")
	inline := 0
	var pkg *bbComment
	for _, c := range fb.comments {
		if c.Inline != nil {
			inline++
			if c.Inline["path"] == "package.json" {
				pkg = c
			}
		}
	}
	if strings.Join(fb.statuses, ",") != "INPROGRESS,FAILED" || inline != 3 || len(fb.comments) != 4 {
		t.Fatalf("statuses=%v inline=%d comments=%d", fb.statuses, inline, len(fb.comments))
	}
	st.Read(func(db *store.DB) {
		if db.SCMConnections[0].BotID != "{bot}" {
			t.Errorf("bot identity not learned: %q", db.SCMConnections[0].BotID)
		}
	})

	// 2. a person resolves the malware comment -> suppression (private repo)
	_, out := send("pullrequest:comment_resolved", map[string]any{"pullrequest": prPayload, "actor": map[string]any{"uuid": "{alice}", "display_name": "Alice"},
		"comment": map[string]any{"id": pkg.ID, "content": map[string]any{"raw": pkg.Content["raw"]}}}, "")
	if out["result"] != "triage updated (resolved)" {
		t.Fatalf("resolution: %v", out)
	}
	// BugSentry's own resolutions are ignored
	if _, out := send("pullrequest:comment_resolved", map[string]any{"pullrequest": prPayload, "actor": map[string]any{"uuid": "{bot}"},
		"comment": map[string]any{"id": pkg.ID, "content": map[string]any{"raw": pkg.Content["raw"]}}}, ""); out["result"] != "ignored" {
		t.Fatalf("bot resolution: %v", out)
	}
	if _, out := send("pullrequest:comment_reopened", map[string]any{"pullrequest": prPayload, "actor": map[string]any{"uuid": "{alice}", "display_name": "Alice"},
		"comment": map[string]any{"id": pkg.ID, "content": map[string]any{"raw": pkg.Content["raw"]}}}, ""); out["result"] != "triage updated (reopened)" {
		t.Fatalf("reopen: %v", out)
	}

	// 3. reply command
	send("pullrequest:comment_created", map[string]any{"pullrequest": prPayload, "actor": map[string]any{"uuid": "{alice}", "display_name": "Alice"},
		"comment": map[string]any{"id": 777, "content": map[string]any{"raw": "/bugsentry ignore fixture"}, "parent": map[string]any{"id": pkg.ID}}}, "")
	last := fb.comments[len(fb.comments)-1]
	if !strings.Contains(last.Content["raw"].(string), "Marked as **false positive**") || last.Parent == nil || pkg.Resolution == nil {
		t.Fatalf("command reply: %+v resolved=%v", last, pkg.Resolution)
	}

	// 4. fix the YAML issue and push: thread resolved; dismissed malware not re-reported
	fb.mu.Lock()
	fb.contents["app.py"] = strings.Replace(fb.contents["app.py"], "yaml.load", "yaml.safe_load", 1)
	fb.mu.Unlock()
	before := len(fb.comments)
	send("pullrequest:updated", map[string]any{"pullrequest": prPayload, "actor": map[string]any{"uuid": "{dev}"}}, "")
	var s store.PRScan
	st.Read(func(db *store.DB) { s = *db.PRScans[len(db.PRScans)-1] })
	if s.Provider != "bitbucket" || s.Resolved != 1 || len(s.Items) != 1 || s.Items[0].Path != "svc/db.go" {
		t.Fatalf("second scan: %+v", s)
	}
	newInline := 0
	for _, c := range fb.comments[before:] {
		if c.Inline != nil {
			newInline++
		}
	}
	if newInline != 0 {
		t.Fatalf("no new inline comments expected, got %d", newInline)
	}

	// 5. public repositories don't trust resolutions or commands
	fb.private = false
	_ = st.Write(func(db *store.DB) error { db.SCMConnections[0].Private = false; return nil })
	if _, out := send("pullrequest:comment_resolved", map[string]any{"pullrequest": prPayload, "actor": map[string]any{"uuid": "{mallory}", "display_name": "Mallory"},
		"comment": map[string]any{"id": pkg.ID, "content": map[string]any{"raw": pkg.Content["raw"].(string) + " "}}}, ""); !strings.HasPrefix(out["result"].(string), "public repository") {
		t.Fatalf("public resolution: %v", out)
	}
}
