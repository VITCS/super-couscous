package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/VITCS/super-couscous/backend/internal/bbserver"
	"github.com/VITCS/super-couscous/backend/internal/gitea"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

// selfHostedRepo is the pull request both fakes serve: every file is new,
// so every line is an added line.
type selfHostedRepo struct {
	files map[string]string
	sha   string
}

func newSelfHostedRepo() *selfHostedRepo {
	r := &selfHostedRepo{files: map[string]string{}, sha: "sha0001"}
	for k, v := range prContents {
		r.files[k] = v
	}
	return r
}

func (r *selfHostedRepo) paths() []string {
	var ps []string
	for p := range r.files {
		ps = append(ps, p)
	}
	sort.Strings(ps)
	return ps
}

func (r *selfHostedRepo) lines(p string) []string {
	return strings.Split(strings.TrimSuffix(r.files[p], "\n"), "\n")
}

func (r *selfHostedRepo) unified() string {
	var b strings.Builder
	for _, p := range r.paths() {
		ls := r.lines(p)
		fmt.Fprintf(&b, "diff --git a/%s b/%s\nnew file mode 100644\n--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n", p, p, p, len(ls))
		for _, l := range ls {
			b.WriteString("+" + l + "\n")
		}
	}
	return b.String()
}

func (r *selfHostedRepo) pushFix() {
	r.files["app.py"] = strings.Replace(r.files["app.py"], "yaml.load(", "yaml.safe_load(", 1)
	r.sha = "sha0002"
}

// ======================= fake Bitbucket Data Center =======================

type bbsComment struct {
	ID             int64          `json:"id"`
	Version        int            `json:"version"`
	Text           string         `json:"text"`
	Author         bbserver.User  `json:"author"`
	Anchor         any            `json:"anchor,omitempty"`
	ThreadResolved bool           `json:"threadResolved"`
	ThreadResolver *bbserver.User `json:"threadResolver,omitempty"`
	Comments       []*bbsComment  `json:"comments"`
}

type fakeBBS struct {
	mu         sync.Mutex
	repo       *selfHostedRepo
	public     bool
	hookSecret string
	hookGone   bool
	statuses   []string
	comments   []*bbsComment
	nextID     int64
}

func (f *fakeBBS) find(id int64) *bbsComment {
	for _, c := range f.comments {
		if c.ID == id {
			return c
		}
		for _, r := range c.Comments {
			if r.ID == id {
				return r
			}
		}
	}
	return nil
}

func (f *fakeBBS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer bbs-token" {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"errors":[{"message":"Authentication failed"}]}`))
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	j := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
	bot := bbserver.User{Name: "bugsentry-bot", Slug: "bugsentry-bot", DisplayName: "BugSentry"}
	repo := "/rest/api/1.0/projects/ACME/repos/shop"
	pr := repo + "/pull-requests/9"
	p := r.URL.Path
	switch {
	case r.Method == "GET" && p == repo:
		w.Header().Set("X-AUSERNAME", "bugsentry-bot")
		j(map[string]any{"slug": "shop", "id": 11, "public": f.public, "project": map[string]any{"key": "ACME"}, "links": map[string]any{"self": []any{map[string]any{"href": "https://bitbucket.corp.test/projects/ACME/repos/shop/browse"}}}})
	case r.Method == "POST" && p == repo+"/webhooks":
		f.hookSecret = body["configuration"].(map[string]any)["secret"].(string)
		j(map[string]any{"id": 7})
	case r.Method == "DELETE" && p == repo+"/webhooks/7":
		f.hookGone = true
		w.WriteHeader(204)
	case r.Method == "GET" && p == pr:
		j(map[string]any{"id": 9, "title": "Add loader", "state": "OPEN", "fromRef": map[string]any{"latestCommit": f.repo.sha}, "author": map[string]any{"user": map[string]any{"name": "dev"}}})
	case r.Method == "GET" && p == pr+"/diff":
		var diffs []any
		for _, path := range f.repo.paths() {
			var lines []any
			for _, l := range f.repo.lines(path) {
				lines = append(lines, map[string]any{"line": l})
			}
			diffs = append(diffs, map[string]any{"destination": map[string]any{"toString": path}, "hunks": []any{map[string]any{
				"sourceLine": 0, "sourceSpan": 0, "destinationLine": 1, "destinationSpan": len(lines),
				"segments": []any{map[string]any{"type": "ADDED", "lines": lines}}}}})
		}
		j(map[string]any{"diffs": diffs})
	case r.Method == "GET" && strings.HasPrefix(p, repo+"/raw/"):
		if r.URL.Query().Get("at") != f.repo.sha {
			w.WriteHeader(404)
			return
		}
		path, _ := url.PathUnescape(strings.TrimPrefix(p, repo+"/raw/"))
		_, _ = w.Write([]byte(f.repo.files[path]))
	case r.Method == "POST" && strings.HasPrefix(p, "/rest/build-status/1.0/commits/"):
		f.statuses = append(f.statuses, body["state"].(string))
		w.WriteHeader(204)
	case r.Method == "POST" && p == pr+"/comments":
		f.nextID++
		c := &bbsComment{ID: 100 + f.nextID, Version: 0, Text: body["text"].(string), Author: bot, Anchor: body["anchor"]}
		if parent, ok := body["parent"].(map[string]any); ok {
			pc := f.find(int64(parent["id"].(float64)))
			pc.Comments = append(pc.Comments, c)
		} else {
			f.comments = append(f.comments, c)
		}
		j(c)
	case r.Method == "GET" && p == pr+"/activities":
		var vals []any
		for _, c := range f.comments {
			vals = append(vals, map[string]any{"action": "COMMENTED", "commentAction": "ADDED", "comment": c})
		}
		j(map[string]any{"values": vals, "isLastPage": true})
	case strings.HasPrefix(p, pr+"/comments/"):
		id, _ := strconv.ParseInt(strings.TrimPrefix(p, pr+"/comments/"), 10, 64)
		c := f.find(id)
		if c == nil {
			w.WriteHeader(404)
			return
		}
		if r.Method == "PUT" {
			if int(body["version"].(float64)) != c.Version {
				w.WriteHeader(409)
				return
			}
			c.Version++
			c.ThreadResolved, c.ThreadResolver = body["threadResolved"] == true, &bot
		}
		j(c)
	default:
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"errors":[{"message":"no route ` + r.Method + " " + p + `"}]}`))
	}
}

func TestBitbucketServerReview(t *testing.T) {
	fb := &fakeBBS{repo: newSelfHostedRepo()}
	bbs := httptest.NewServer(fb)
	defer bbs.Close()
	app, srv, st, owner := newSCMApp(t, "")
	defer srv.Close()

	owner.must(400, "POST", "/api/integrations/scm", map[string]any{"provider": "bitbucket-server", "repo": "ACME/shop", "token": "bbs-token"}) // needs a URL
	owner.must(400, "POST", "/api/integrations/scm", map[string]any{"provider": "bitbucket-server", "baseUrl": bbs.URL, "repo": "ACME/shop", "token": "wrong"})
	conn, _ := owner.must(201, "POST", "/api/integrations/scm", map[string]any{"provider": "bitbucket-server", "baseUrl": bbs.URL, "repo": "ACME/shop", "token": "bbs-token"})
	connID := conn["id"].(string)
	if conn["hookManaged"] != true || fb.hookSecret == "" || conn["webhookUrl"] != "https://hooks.bugsentry.test/api/webhooks/bitbucket-server/"+connID {
		t.Fatalf("webhook should be created: %v", conn)
	}
	st.Read(func(db *store.DB) {
		c := db.SCMConnections[0]
		if c.BotName != "bugsentry-bot" || !c.Private || c.Repo != "ACME/shop" || strings.Contains(c.TokenEnc, "bbs-token") {
			t.Errorf("connection: %+v", c)
		}
	})

	send := func(event string, payload map[string]any, sig string) (int, string) {
		b, _ := json.Marshal(payload)
		if sig == "" {
			sig = bbserver.Sign(fb.hookSecret, b)
		}
		req, _ := http.NewRequest("POST", srv.URL+"/api/webhooks/bitbucket-server/"+connID, bytes.NewReader(b))
		req.Header.Set("X-Event-Key", event)
		req.Header.Set("X-Hub-Signature", sig)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]string
		_ = json.NewDecoder(res.Body).Decode(&out)
		app.bg.Wait()
		return res.StatusCode, out["result"]
	}
	prPayload := func() map[string]any {
		return map[string]any{"id": 9, "title": "Add loader", "state": "OPEN", "fromRef": map[string]any{"latestCommit": fb.repo.sha},
			"author": map[string]any{"user": map[string]any{"name": "dev"}}, "links": map[string]any{"self": []any{map[string]any{"href": "https://bitbucket.corp.test/pr/9"}}}}
	}
	if code, _ := send("pr:opened", map[string]any{"pullRequest": prPayload()}, "sha256=00"); code != 401 {
		t.Fatalf("bad signature should be 401, got %d", code)
	}
	if _, res := send("diagnostics:ping", map[string]any{}, ""); res != "pong" {
		t.Fatalf("ping: %q", res)
	}

	// 1. PR opened: build status, inline comments on added lines, a summary
	send("pr:opened", map[string]any{"pullRequest": prPayload(), "actor": map[string]any{"name": "dev"}}, "")
	inline := map[string]*bbsComment{}
	for _, c := range fb.comments {
		if a, ok := c.Anchor.(map[string]any); ok {
			if a["lineType"] != "ADDED" || a["fileType"] != "TO" {
				t.Fatalf("inline comments must anchor to added lines: %v", a)
			}
			inline[a["path"].(string)] = c
		}
	}
	if strings.Join(fb.statuses, ",") != "INPROGRESS,FAILED" || len(inline) != 3 || len(fb.comments) != 4 || inline["app.py"] == nil || inline["package.json"] == nil {
		t.Fatalf("statuses=%v inline=%d comments=%d", fb.statuses, len(inline), len(fb.comments))
	}

	// 2. someone resolves the malware thread themselves; then a push fixes the YAML issue
	fb.comments[indexOf(fb.comments, inline["package.json"])].ThreadResolved = true
	fb.comments[indexOf(fb.comments, inline["package.json"])].ThreadResolver = &bbserver.User{Name: "alice"}
	fb.repo.pushFix()
	send("pr:from_ref_updated", map[string]any{"pullRequest": prPayload()}, "")
	yaml := inline["app.py"]
	if !yaml.ThreadResolved || len(yaml.Comments) != 1 || !strings.Contains(yaml.Comments[0].Text, "Fixed in sha0002") {
		t.Fatalf("fixed thread should get a reply and be resolved: %+v", yaml)
	}
	var sups []store.Suppression
	st.Read(func(db *store.DB) {
		for _, s := range db.Suppressions {
			sups = append(sups, *s)
		}
	})
	if len(sups) != 1 || sups[0].Source != "bitbucket-server" || sups[0].By != "alice" {
		t.Fatalf("resolving a thread on a private repo should dismiss it: %+v", sups)
	}

	// 3. "/bugsentry by-design" replied to the SQL thread
	sqli := inline["svc/db.go"]
	if _, res := send("pr:comment:added", map[string]any{"pullRequest": prPayload(), "actor": map[string]any{"name": "alice"},
		"comment": map[string]any{"id": 900, "text": "/bugsentry by-design legacy admin tool"}, "commentParentId": sqli.ID}, ""); res != "command ignore" {
		t.Fatalf("command: %q", res)
	}
	if !sqli.ThreadResolved || len(sqli.Comments) != 1 || !strings.Contains(sqli.Comments[0].Text, "by design") {
		t.Fatalf("command reply: %+v", sqli)
	}
	st.Read(func(db *store.DB) {
		if len(db.Suppressions) != 2 || db.Suppressions[1].Resolution != "by_design" {
			t.Errorf("by-design dismissal: %+v", db.Suppressions)
		}
	})

	// 4. on demand: opening waits; adding BugSentry as a reviewer reviews; a comment request reviews
	owner.must(200, "PUT", "/api/integrations/review-settings", map[string]string{"mode": "on_demand"})
	if _, res := send("pr:opened", map[string]any{"pullRequest": prPayload()}, ""); !strings.HasPrefix(res, "on-demand mode") {
		t.Fatalf("on-demand open: %q", res)
	}
	fb.repo.sha = "sha0003"
	if _, res := send("pr:reviewer:updated", map[string]any{"pullRequest": prPayload(), "actor": map[string]any{"name": "alice"},
		"addedReviewers": []any{map[string]any{"name": "bugsentry-bot"}}}, ""); !strings.HasPrefix(res, "scan started") {
		t.Fatalf("reviewer request: %q", res)
	}
	if _, res := send("pr:comment:added", map[string]any{"pullRequest": prPayload(), "actor": map[string]any{"name": "alice"},
		"comment": map[string]any{"id": 901, "text": "/bugsentry review"}}, ""); !strings.HasPrefix(res, "scan started") {
		t.Fatalf("comment request: %q", res)
	}
	if s := lastPRScan(st); s.Trigger != "command" || s.RequestedBy != "alice" || s.Status != "completed" || s.Provider != "bitbucket-server" {
		t.Fatalf("command scan: %+v", s)
	}

	// 5. disconnect removes the webhook
	owner.must(204, "DELETE", "/api/integrations/scm/"+connID, nil)
	if !fb.hookGone {
		t.Fatal("disconnect should delete the webhook")
	}
}

func indexOf(cs []*bbsComment, c *bbsComment) int {
	for i, x := range cs {
		if x == c {
			return i
		}
	}
	return -1
}

// ======================= fake Gitea / Forgejo =======================

type gtComment struct {
	ID       int64       `json:"id"`
	Body     string      `json:"body"`
	Path     string      `json:"path"`
	User     gitea.User  `json:"user"`
	Resolver *gitea.User `json:"resolver"`
}

type fakeGitea struct {
	mu         sync.Mutex
	repo       *selfHostedRepo
	hookSecret string
	statuses   []string
	reviews    [][]*gtComment
	summaries  []string
	convo      []gitea.IssueComment
	perms      map[string]string
	nextID     int64
}

func (f *fakeGitea) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "token gt-token" {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"message":"token is required"}`))
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	j := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
	bot := gitea.User{ID: 50, Login: "bugsentry"}
	repo := "/api/v1/repos/acme/shop"
	p := r.URL.Path
	switch {
	case p == "/api/v1/user":
		j(bot)
	case r.Method == "GET" && p == repo:
		j(map[string]any{"id": 21, "full_name": "acme/shop", "html_url": "https://gitea.corp.test/acme/shop", "private": true})
	case r.Method == "POST" && p == repo+"/hooks":
		f.hookSecret = body["config"].(map[string]any)["secret"].(string)
		j(map[string]any{"id": 3})
	case r.Method == "GET" && p == repo+"/pulls/5":
		j(map[string]any{"number": 5, "title": "Add loader", "state": "open", "html_url": "https://gitea.corp.test/acme/shop/pulls/5",
			"user": map[string]any{"login": "dev"}, "head": map[string]any{"sha": f.repo.sha}})
	case r.Method == "GET" && p == repo+"/pulls/5.diff":
		_, _ = w.Write([]byte(f.repo.unified()))
	case r.Method == "GET" && strings.HasPrefix(p, repo+"/raw/"):
		path, _ := url.PathUnescape(strings.TrimPrefix(p, repo+"/raw/"))
		_, _ = w.Write([]byte(f.repo.files[path]))
	case r.Method == "POST" && strings.HasPrefix(p, repo+"/statuses/"):
		f.statuses = append(f.statuses, body["state"].(string))
		j(map[string]any{})
	case r.Method == "POST" && p == repo+"/pulls/5/reviews":
		var cs []*gtComment
		for _, c := range body["comments"].([]any) {
			m := c.(map[string]any)
			f.nextID++
			cs = append(cs, &gtComment{ID: 300 + f.nextID, Body: m["body"].(string), Path: m["path"].(string), User: bot})
		}
		f.reviews = append(f.reviews, cs)
		f.summaries = append(f.summaries, body["body"].(string))
		j(map[string]any{"id": len(f.reviews)})
	case r.Method == "GET" && p == repo+"/pulls/5/reviews":
		var out []any
		for i := range f.reviews {
			out = append(out, map[string]any{"id": i + 1})
		}
		j(out)
	case r.Method == "GET" && strings.HasPrefix(p, repo+"/pulls/5/reviews/"):
		i, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(p, repo+"/pulls/5/reviews/"), "/comments"))
		j(f.reviews[i-1])
	case p == repo+"/issues/5/comments":
		if r.Method == "POST" {
			f.nextID++
			f.convo = append(f.convo, gitea.IssueComment{ID: f.nextID, Body: body["body"].(string), User: bot})
		}
		j(f.convo)
	case strings.HasPrefix(p, repo+"/collaborators/"):
		user := strings.TrimSuffix(strings.TrimPrefix(p, repo+"/collaborators/"), "/permission")
		perm := f.perms[user]
		if perm == "" {
			perm = "read"
		}
		j(map[string]any{"permission": perm})
	default:
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"message":"no route ` + r.Method + " " + p + `"}`))
	}
}

func TestGiteaReview(t *testing.T) {
	fg := &fakeGitea{repo: newSelfHostedRepo(), perms: map[string]string{"maint": "write"}}
	gt := httptest.NewServer(fg)
	defer gt.Close()
	app, srv, st, owner := newSCMApp(t, "")
	defer srv.Close()

	owner.must(400, "POST", "/api/integrations/scm", map[string]any{"provider": "gitea", "baseUrl": gt.URL, "repo": "acme/shop", "token": "nope"})
	conn, _ := owner.must(201, "POST", "/api/integrations/scm", map[string]any{"provider": "gitea", "baseUrl": gt.URL, "repo": "acme/shop", "token": "gt-token"})
	connID := conn["id"].(string)
	if conn["hookManaged"] != true || fg.hookSecret == "" {
		t.Fatalf("webhook: %v", conn)
	}

	send := func(event string, payload map[string]any) string {
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", srv.URL+"/api/webhooks/gitea/"+connID, bytes.NewReader(b))
		req.Header.Set("X-Forgejo-Event", event) // Forgejo headers work too
		req.Header.Set("X-Forgejo-Signature", gitea.Sign(fg.hookSecret, b))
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
	pr := func(action string) map[string]any {
		return map[string]any{"action": action, "number": 5, "sender": map[string]any{"login": "dev"}, "pull_request": map[string]any{
			"number": 5, "title": "Add loader", "state": "open", "html_url": "https://gitea.corp.test/acme/shop/pulls/5",
			"user": map[string]any{"login": "dev"}, "head": map[string]any{"sha": fg.repo.sha}}}
	}

	// 1. PR opened: commit status and one review with inline comments
	if res := send("pull_request", pr("opened")); !strings.HasPrefix(res, "scan started") {
		t.Fatalf("opened: %q", res)
	}
	if strings.Join(fg.statuses, ",") != "pending,failure" || len(fg.reviews) != 1 || len(fg.reviews[0]) != 3 || !strings.Contains(fg.summaries[0], "issue(s)") {
		t.Fatalf("statuses=%v reviews=%d", fg.statuses, len(fg.reviews))
	}
	byPath := map[string]*gtComment{}
	for _, c := range fg.reviews[0] {
		byPath[c.Path] = c
	}

	// 2. a maintainer resolves the malware conversation; an outsider resolves the SQL one; then a push fixes YAML
	byPath["package.json"].Resolver = &gitea.User{Login: "maint"}
	byPath["svc/db.go"].Resolver = &gitea.User{Login: "drive-by"}
	fg.repo.pushFix()
	send("pull_request", pr("synchronized"))
	var fixed []string
	for _, c := range fg.convo {
		if strings.Contains(c.Body, "Fixed in sha0002") {
			fixed = append(fixed, c.Body)
		}
	}
	if len(fixed) != 1 || !strings.Contains(fixed[0], "`app.py`") || !strings.Contains(fixed[0], fmt.Sprintf("bugsentry-done:%d", byPath["app.py"].ID)) {
		t.Fatalf("fixed note: %v", fg.convo)
	}
	st.Read(func(db *store.DB) {
		if len(db.Suppressions) != 1 || db.Suppressions[0].By != "maint" || db.Suppressions[0].Source != "gitea" {
			t.Errorf("only the maintainer's resolution counts: %+v", db.Suppressions)
		}
	})
	// another push: the fixed note isn't repeated
	fg.repo.sha = "sha0003"
	send("pull_request", pr("synchronized"))
	n := 0
	for _, c := range fg.convo {
		if strings.Contains(c.Body, "Fixed in") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the fixed note must not repeat, got %d", n)
	}

	// 3. "/bugsentry review": refused for someone without write access, run for a maintainer
	comment := func(login string) map[string]any {
		return map[string]any{"action": "created", "is_pull": true, "issue": map[string]any{"number": 5, "pull_request": map[string]any{}},
			"comment": map[string]any{"id": 77, "body": "/bugsentry review", "user": map[string]any{"login": login}}}
	}
	before := len(fg.reviews)
	send("issue_comment", comment("drive-by"))
	if len(fg.reviews) != before || fg.convo[len(fg.convo)-1].Body != reviewDeniedMsg {
		t.Fatalf("outsider request should be refused")
	}
	send("issue_comment", comment("maint"))
	if s := lastPRScan(st); s.Trigger != "command" || s.RequestedBy != "maint" || s.Status != "completed" || s.Provider != "gitea" {
		t.Fatalf("command scan: %+v", s)
	}

	// 4. on demand: opening waits; requesting BugSentry's review runs it once per commit
	owner.must(200, "PUT", "/api/integrations/review-settings", map[string]string{"mode": "on_demand"})
	if res := send("pull_request", pr("opened")); !strings.HasPrefix(res, "on-demand mode") {
		t.Fatalf("on-demand open: %q", res)
	}
	fg.repo.sha = "sha0004"
	req := pr("review_requested")
	req["sender"] = map[string]any{"login": "maint"}
	req["requested_reviewer"] = map[string]any{"login": "bugsentry"}
	before = countPRScans(st)
	if res := send("pull_request", req); res != "review requested" || countPRScans(st) != before+1 {
		t.Fatalf("review request: %q", res)
	}
	send("pull_request", req) // same commit: not again
	if countPRScans(st) != before+1 {
		t.Fatal("a repeated review request for the same commit should be skipped")
	}
}
