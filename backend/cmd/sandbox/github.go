package main

import (
	"crypto"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const ghToken = "ghs_sandbox_installation_token"

// GitHub emulates the GitHub App APIs BugSentry uses for acme/shop PR #7.
type GitHub struct {
	s        *Sandbox
	repo     *Repo
	mu       sync.Mutex
	installs map[int64]*ghInstall
	nextInst int64
	prOpen   bool
	checks   []*ghCheck
	threads  []*ghThread
	reviews  int
	calls    []string
	convo    []string // pull request conversation (on-demand requests and replies)
}

type ghInstall struct {
	ID      int64
	Account string
	Created time.Time
}

type ghCheck struct {
	ID                                      int64
	SHA, Status, Conclusion, Title, Summary string
	Annotations                             []map[string]any
}

type ghThread struct {
	NodeID     string
	CommentID  int64
	Path       string
	Line       int
	Body       string
	Resolved   bool
	ResolvedBy string
	Replies    []string
}

func newGitHub(s *Sandbox) *GitHub {
	return &GitHub{s: s, repo: newRepo(), installs: map[int64]*ghInstall{}, nextInst: 500}
}

func (g *GitHub) bot() string { return g.s.cfg.GitHubSlug + "[bot]" }

func (g *GitHub) routes(m *http.ServeMux) {
	m.HandleFunc("/github/", g.api)
	m.HandleFunc("/github-web/", g.web)
	m.HandleFunc("/github", g.dashboard)
	m.HandleFunc("POST /github-action", g.action)
}

func (g *GitHub) verifyJWT(r *http.Request) bool {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	p := strings.Split(tok, ".")
	if len(p) != 3 {
		return false
	}
	sig, _ := base64.RawURLEncoding.DecodeString(p[2])
	sum := sha256.Sum256([]byte(p[0] + "." + p[1]))
	if rsa.VerifyPKCS1v15(g.s.pub, crypto.SHA256, sum[:], sig) != nil {
		return false
	}
	raw, _ := base64.RawURLEncoding.DecodeString(p[1])
	var c struct {
		Iss string `json:"iss"`
		Exp int64  `json:"exp"`
	}
	_ = json.Unmarshal(raw, &c)
	return c.Iss == strconv.FormatInt(g.s.cfg.GitHubAppID, 10) && time.Now().Unix() < c.Exp
}

func (g *GitHub) api(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/github")
	body := readBody(r)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, r.Method+" "+p)
	if strings.HasPrefix(p, "/app/") {
		if !g.verifyJWT(r) {
			writeJSON(w, 401, map[string]string{"message": "A JSON web token could not be decoded"})
			return
		}
		rest := strings.TrimPrefix(p, "/app/installations/")
		idStr, sub, _ := strings.Cut(rest, "/")
		id, _ := strconv.ParseInt(idStr, 10, 64)
		in := g.installs[id]
		if in == nil {
			writeJSON(w, 404, map[string]string{"message": "Not Found"})
			return
		}
		if r.Method == "POST" && sub == "access_tokens" {
			writeJSON(w, 201, map[string]any{"token": ghToken, "expires_at": time.Now().Add(time.Hour).UTC()})
			return
		}
		writeJSON(w, 200, map[string]any{"id": in.ID, "account": map[string]any{"login": in.Account, "type": "Organization"}, "created_at": in.Created.UTC()})
		return
	}
	if r.Header.Get("Authorization") != "token "+ghToken {
		writeJSON(w, 401, map[string]string{"message": "Bad credentials"})
		return
	}
	pr := "/repos/acme/shop/pulls/7"
	switch {
	case p == "/installation/repositories":
		writeJSON(w, 200, map[string]any{"repositories": []any{map[string]any{"full_name": "acme/shop"}}})
	case r.Method == "GET" && p == pr:
		writeJSON(w, 200, map[string]any{"number": 7, "title": "Add data loader and reporting", "html_url": g.s.cfg.base() + "/github#pr",
			"state": "open", "user": map[string]any{"login": "developer"}, "head": map[string]any{"sha": g.repo.SHA()}})
	case r.Method == "POST" && p == "/repos/acme/shop/issues/7/comments":
		g.convo = append(g.convo, g.bot()+": "+str(body["body"]))
		writeJSON(w, 201, map[string]any{"id": 90000 + len(g.convo)})
	case r.Method == "POST" && strings.HasPrefix(p, "/repos/acme/shop/issues/comments/") && strings.HasSuffix(p, "/reactions"):
		g.convo = append(g.convo, g.bot()+" reacted :"+str(body["content"])+":")
		writeJSON(w, 201, map[string]any{"id": 1})
	case p == pr+"/files":
		var out []any
		for _, path := range g.repo.Paths() {
			out = append(out, map[string]any{"filename": path, "status": "added", "patch": g.repo.Patch(path)})
		}
		writeJSON(w, 200, out)
	case strings.HasPrefix(p, "/repos/acme/shop/contents/"):
		path, _ := url.PathUnescape(strings.TrimPrefix(p, "/repos/acme/shop/contents/"))
		c, ok := g.repo.Content(path)
		if !ok || r.URL.Query().Get("ref") != g.repo.SHA() {
			writeJSON(w, 404, map[string]string{"message": "Not Found"})
			return
		}
		w.Header().Set("Content-Type", "application/vnd.github.raw")
		_, _ = w.Write([]byte(c))
	case r.Method == "POST" && p == "/repos/acme/shop/check-runs":
		c := &ghCheck{ID: int64(len(g.checks) + 1), SHA: str(body["head_sha"]), Status: "in_progress"}
		g.checks = append(g.checks, c)
		writeJSON(w, 201, map[string]any{"id": c.ID})
	case r.Method == "PATCH" && strings.HasPrefix(p, "/repos/acme/shop/check-runs/"):
		id, _ := strconv.Atoi(strings.TrimPrefix(p, "/repos/acme/shop/check-runs/"))
		if id < 1 || id > len(g.checks) {
			writeJSON(w, 404, map[string]string{"message": "Not Found"})
			return
		}
		c := g.checks[id-1]
		if out := asMap(body["output"]); out != nil {
			c.Title, c.Summary = str(out["title"]), str(out["summary"])
			for _, a := range out["annotations"].([]any) {
				c.Annotations = append(c.Annotations, a.(map[string]any))
			}
		}
		if st := str(body["status"]); st != "" {
			c.Status, c.Conclusion = st, str(body["conclusion"])
		}
		writeJSON(w, 200, map[string]any{"id": c.ID})
	case r.Method == "GET" && p == pr+"/comments":
		var out []any
		for _, t := range g.threads {
			out = append(out, map[string]any{"id": t.CommentID, "body": t.Body})
		}
		writeJSON(w, 200, out)
	case r.Method == "POST" && p == pr+"/reviews":
		g.reviews++
		for _, c := range body["comments"].([]any) {
			m := c.(map[string]any)
			n := len(g.threads) + 1
			g.threads = append(g.threads, &ghThread{NodeID: fmt.Sprintf("PRRT_%d", n), CommentID: int64(9000 + n), Path: str(m["path"]), Line: int(num(m["line"])), Body: str(m["body"])})
		}
		writeJSON(w, 200, map[string]any{"id": g.reviews})
	case r.Method == "POST" && p == "/graphql":
		q := str(body["query"])
		vars := asMap(body["variables"])
		if strings.Contains(q, "resolveReviewThread") {
			for _, t := range g.threads {
				if t.NodeID == vars["id"] {
					t.Resolved, t.ResolvedBy = true, g.bot()
				}
			}
			writeJSON(w, 200, map[string]any{"data": map[string]any{"resolveReviewThread": map[string]any{"thread": map[string]any{"id": vars["id"]}}}})
			return
		}
		nodes := []any{}
		for _, t := range g.threads {
			var rb any
			if t.ResolvedBy != "" {
				rb = map[string]any{"login": t.ResolvedBy}
			}
			nodes = append(nodes, map[string]any{"id": t.NodeID, "isResolved": t.Resolved, "resolvedBy": rb,
				"comments": map[string]any{"nodes": []any{map[string]any{"databaseId": t.CommentID, "body": t.Body, "author": map[string]any{"login": g.bot()}}}}})
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequest": map[string]any{"reviewThreads": map[string]any{
			"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""}, "nodes": nodes}}}}})
	case strings.HasPrefix(p, "/repos/acme/shop/collaborators/"):
		user := strings.TrimSuffix(strings.TrimPrefix(p, "/repos/acme/shop/collaborators/"), "/permission")
		perm := "read"
		if user == "maintainer" {
			perm = "write"
		}
		writeJSON(w, 200, map[string]any{"permission": perm})
	case r.Method == "POST" && strings.HasPrefix(p, pr+"/comments/") && strings.HasSuffix(p, "/replies"):
		id, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(p, pr+"/comments/"), "/replies"), 10, 64)
		for _, t := range g.threads {
			if t.CommentID == id {
				t.Replies = append(t.Replies, g.bot()+": "+str(body["body"]))
			}
		}
		writeJSON(w, 201, map[string]any{"id": 1})
	case r.Method == "GET" && strings.HasPrefix(p, "/repos/acme/shop/pulls/comments/"):
		id, _ := strconv.ParseInt(strings.TrimPrefix(p, "/repos/acme/shop/pulls/comments/"), 10, 64)
		for _, t := range g.threads {
			if t.CommentID == id {
				writeJSON(w, 200, map[string]any{"id": t.CommentID, "body": t.Body})
				return
			}
		}
		writeJSON(w, 404, map[string]string{"message": "Not Found"})
	default:
		writeJSON(w, 404, map[string]string{"message": "Not Found: " + r.Method + " " + p})
	}
}

// send delivers a signed GitHub webhook.
func (g *GitHub) send(event string, payload map[string]any) {
	body, _ := json.Marshal(payload)
	mac := hmac.New(sha256.New, []byte(g.s.cfg.GitHubSecret))
	mac.Write(body)
	g.s.deliver("github", event+"/"+str(payload["action"]), g.s.cfg.APIURL+"/api/webhooks/github", body, map[string]string{
		"X-GitHub-Event": event, "X-Hub-Signature-256": "sha256=" + hex.EncodeToString(mac.Sum(nil)), "X-GitHub-Delivery": randHex(8)})
}

func (g *GitHub) prPayload(action string, inst int64) map[string]any {
	return map[string]any{"action": action, "installation": map[string]any{"id": inst}, "repository": map[string]any{"full_name": "acme/shop"},
		"sender": map[string]any{"login": "developer", "type": "User"},
		"pull_request": map[string]any{"number": 7, "title": "Add data loader and reporting", "html_url": g.s.cfg.base() + "/github#pr",
			"state": "open", "user": map[string]any{"login": "developer"}, "head": map[string]any{"sha": g.repo.SHA()}}}
}

func (g *GitHub) latestInstall() int64 {
	var id int64
	for k := range g.installs {
		if k > id {
			id = k
		}
	}
	return id
}

// ---------------- github.com pages ----------------

func (g *GitHub) web(w http.ResponseWriter, r *http.Request) {
	// /github-web/apps/<slug>/installations/new?state=…
	if !strings.HasSuffix(r.URL.Path, "/installations/new") {
		http.NotFound(w, r)
		return
	}
	state := r.URL.Query().Get("state")
	if r.Method == http.MethodPost {
		g.mu.Lock()
		g.nextInst++
		in := &ghInstall{ID: g.nextInst, Account: "acme", Created: time.Now()}
		g.installs[in.ID] = in
		g.mu.Unlock()
		g.send("installation", map[string]any{"action": "created", "installation": map[string]any{"id": in.ID, "account": map[string]any{"login": "acme", "type": "Organization"}},
			"repositories": []any{map[string]any{"full_name": "acme/shop"}}, "sender": map[string]any{"login": "admin", "type": "User"}})
		q := url.Values{"installation_id": {strconv.FormatInt(in.ID, 10)}, "setup_action": {"install"}, "state": {r.FormValue("state")}}
		http.Redirect(w, r, g.s.cfg.WebURL+"/integrations/github/callback?"+q.Encode(), http.StatusSeeOther)
		return
	}
	html := fmt.Sprintf(`<div class="card" style="max-width:520px"><h2>Install %s</h2>
<p>Install on organization <b>acme</b>, repository <code>acme/shop</code>.</p>
<p class="muted">Permissions: Checks (read &amp; write), Pull requests (read &amp; write), Contents (read), Metadata (read).</p>
<form method="post"><input type="hidden" name="state" value="%s"><button class="btn">Install</button></form></div>`, esc(g.s.cfg.GitHubSlug), esc(state))
	g.s.render(w, "GitHub · Install app", 0, template.HTML(html))
}

func (g *GitHub) dashboard(w http.ResponseWriter, r *http.Request) {
	b := &strings.Builder{}
	g.mu.Lock()
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				fmt.Fprintf(b, "<pre>render error: %v</pre>", rec)
			}
		}()
		b.WriteString(`<div class="card"><h2>Installations</h2>`)
		if len(g.installs) == 0 {
			b.WriteString(`<p class="muted">None yet. In BugSentry go to Integrations → Connect GitHub.</p>`)
		}
		for _, in := range g.installs {
			fmt.Fprintf(b, `<p><code>%d</code> on <b>%s</b> · acme/shop · installed %s</p>`, in.ID, in.Account, in.Created.Format("15:04:05"))
		}
		b.WriteString(`</div>`)
		fmt.Fprintf(b, `<div class="card" id="pr"><h2>acme/shop · pull request #7 “Add data loader and reporting” · head <code>%s</code></h2><div class="row">`, g.repo.SHA()[:7])
		for _, a := range [][2]string{{"open", "Open pull request"}, {"fix", "Push a fix (yaml.safe_load)"}, {"reset", "Reset to vulnerable code"}} {
			fmt.Fprintf(b, `<form method="post" action="/github-action"><button class="btn%s" name="do" value="%s">%s</button></form>`, map[bool]string{true: "", false: " s"}[a[0] == "open"], a[0], a[1])
		}
		b.WriteString(`</div><p class="muted" style="margin:10px 0 4px">On-demand review (set "Only when asked" on BugSentry’s Integrations page to see the difference):</p><div class="row">`)
		for _, a := range [][2]string{{"review-maintainer", "Comment /bugsentry review (maintainer)"}, {"review-outsider", "Comment /bugsentry review (outsider)"}, {"rerun", "Re-run the BugSentry check"}} {
			fmt.Fprintf(b, `<form method="post" action="/github-action"><button class="btn s" name="do" value="%s">%s</button></form>`, a[0], a[1])
		}
		b.WriteString(`</div><h2 style="margin-top:14px">Conversation</h2><pre>` + esc(strings.Join(g.convo, "\n")) + `</pre>`)
		b.WriteString(`<h2 style="margin-top:14px">Checks</h2><table><tr><th>#</th><th>Commit</th><th>Status</th><th>Title</th><th>Annotations</th></tr>`)
		for i := len(g.checks) - 1; i >= 0; i-- {
			c := g.checks[i]
			cls := "ok"
			if c.Conclusion == "failure" {
				cls = "bad"
			}
			var anns []string
			for _, a := range c.Annotations {
				anns = append(anns, fmt.Sprintf("%s %s:%v %s", a["annotation_level"], a["path"], a["start_line"], a["title"]))
			}
			fmt.Fprintf(b, `<tr><td>%d</td><td><code>%s</code></td><td><span class="chip %s">%s %s</span></td><td>%s</td><td><pre>%s</pre></td></tr>`, c.ID, c.SHA[:7], cls, c.Status, c.Conclusion, esc(c.Title), esc(strings.Join(anns, "\n")))
		}
		b.WriteString(`</table><h2 style="margin-top:14px">Review threads</h2><table><tr><th>Where</th><th>Comment</th><th>State</th><th>Act as…</th></tr>`)
		for _, t := range g.threads {
			state := `<span class="chip">open</span>`
			if t.Resolved {
				state = `<span class="chip ok">resolved by ` + esc(t.ResolvedBy) + `</span>`
			}
			fmt.Fprintf(b, `<tr><td><code>%s:%d</code></td><td><pre>%s</pre>%s</td><td>%s</td><td class="row">`, esc(t.Path), t.Line, esc(t.Body), repliesHTML(t.Replies), state)
			for _, a := range [][2]string{{"resolve-maintainer", "Resolve (maintainer)"}, {"resolve-outsider", "Resolve (outsider)"}, {"unresolve-maintainer", "Unresolve (maintainer)"}, {"ignore-maintainer", "Reply /bugsentry ignore (maintainer)"}, {"ignore-outsider", "Reply /bugsentry ignore (outsider)"}} {
				fmt.Fprintf(b, `<form method="post" action="/github-action"><input type="hidden" name="thread" value="%s"><button class="btn s" name="do" value="%s">%s</button></form>`, t.NodeID, a[0], a[1])
			}
			b.WriteString(`</td></tr>`)
		}
		if len(g.threads) == 0 {
			b.WriteString(`<tr><td colspan="4" class="muted">No review comments yet.</td></tr>`)
		}
		b.WriteString(`</table></div><div class="card"><h2>API calls from BugSentry</h2><pre>`)
		start := max(0, len(g.calls)-40)
		b.WriteString(esc(strings.Join(g.calls[start:], "\n")))
		b.WriteString(`</pre></div>`)
	}()
	g.mu.Unlock()
	g.s.render(w, "GitHub", 0, template.HTML(b.String()))
}

func repliesHTML(rs []string) string {
	if len(rs) == 0 {
		return ""
	}
	return `<div class="muted">` + esc(strings.Join(rs, " ⏎ ")) + `</div>`
}

func (g *GitHub) action(w http.ResponseWriter, r *http.Request) {
	do := r.FormValue("do")
	g.mu.Lock()
	inst := g.latestInstall()
	var th *ghThread
	for _, t := range g.threads {
		if t.NodeID == r.FormValue("thread") {
			th = t
		}
	}
	g.mu.Unlock()
	switch do {
	case "open":
		g.send("pull_request", g.prPayload("opened", inst))
	case "fix":
		g.repo.PushFix()
		g.send("pull_request", g.prPayload("synchronize", inst))
	case "reset":
		g.repo.Reset()
		g.send("pull_request", g.prPayload("synchronize", inst))
	case "review-maintainer", "review-outsider":
		login := strings.TrimPrefix(do, "review-")
		assoc := map[string]string{"maintainer": "MEMBER", "outsider": "NONE"}[login]
		g.mu.Lock()
		g.convo = append(g.convo, login+": /bugsentry review")
		n := len(g.convo)
		g.mu.Unlock()
		p := g.prPayload("created", inst)
		delete(p, "pull_request")
		p["issue"] = map[string]any{"number": 7, "pull_request": map[string]any{"url": g.s.cfg.base() + "/github/repos/acme/shop/pulls/7"}}
		p["comment"] = map[string]any{"id": 88000 + n, "body": "/bugsentry review", "author_association": assoc,
			"html_url": g.s.cfg.base() + "/github#pr", "user": map[string]any{"login": login, "type": "User"}}
		g.send("issue_comment", p)
	case "rerun":
		p := g.prPayload("rerequested", inst)
		delete(p, "pull_request")
		p["sender"] = map[string]any{"login": "maintainer", "type": "User"}
		p["check_run"] = map[string]any{"head_sha": g.repo.SHA(), "app": map[string]any{"id": g.s.cfg.GitHubAppID},
			"pull_requests": []any{map[string]any{"number": 7}}}
		g.send("check_run", p)
	default:
		if th == nil {
			break
		}
		who, action, _ := strings.Cut(do, "-")
		_ = who
		login := action
		switch who {
		case "resolve", "unresolve":
			g.mu.Lock()
			th.Resolved = who == "resolve"
			th.ResolvedBy = map[bool]string{true: login, false: ""}[th.Resolved]
			body := th.Body
			g.mu.Unlock()
			p := g.prPayload(map[bool]string{true: "resolved", false: "unresolved"}[who == "resolve"], inst)
			p["sender"] = map[string]any{"login": login, "type": "User"}
			p["thread"] = map[string]any{"node_id": th.NodeID, "comments": []any{map[string]any{"id": th.CommentID, "body": body}}}
			g.send("pull_request_review_thread", p)
		case "ignore":
			assoc := map[string]string{"maintainer": "MEMBER", "outsider": "NONE"}[login]
			text := "/bugsentry ignore sandbox fixture, not production code"
			g.mu.Lock()
			th.Replies = append(th.Replies, login+": "+text)
			g.mu.Unlock()
			p := g.prPayload("created", inst)
			p["comment"] = map[string]any{"id": 77000 + len(th.Replies), "body": text, "in_reply_to_id": th.CommentID, "author_association": assoc,
				"html_url": g.s.cfg.base() + "/github#pr", "user": map[string]any{"login": login, "type": "User"}}
			g.send("pull_request_review_comment", p)
		}
	}
	http.Redirect(w, r, "/github#pr", http.StatusSeeOther)
}
