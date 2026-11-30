package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"sync"
)

// Bitbucket emulates Bitbucket Cloud REST 2.0 for acme/shop, pull request #9.
type Bitbucket struct {
	s        *Sandbox
	repo     *Repo
	mu       sync.Mutex
	hooks    map[string]bbHook
	statuses []string
	comments []*bbC
	calls    []string
}

type bbHook struct{ URL, Secret string }

type bbAcct struct {
	UUID        string `json:"uuid"`
	DisplayName string `json:"display_name"`
}

type bbC struct {
	ID         int64          `json:"id"`
	Content    map[string]any `json:"content"`
	User       bbAcct         `json:"user"`
	Inline     map[string]any `json:"inline,omitempty"`
	Parent     map[string]any `json:"parent,omitempty"`
	Resolution map[string]any `json:"resolution,omitempty"`
	Deleted    bool           `json:"deleted"`
}

var (
	bbBot   = bbAcct{"{bugsentry-bot}", "BugSentry"}
	bbAlice = bbAcct{"{alice}", "Alice (maintainer)"}
)

func newBitbucket(s *Sandbox) *Bitbucket {
	return &Bitbucket{s: s, repo: newRepo(), hooks: map[string]bbHook{}}
}

func (b *Bitbucket) routes(m *http.ServeMux) {
	m.HandleFunc("/bitbucket/", b.api)
	m.HandleFunc("/bitbucket", b.dashboard)
	m.HandleFunc("POST /bitbucket-action", b.action)
}

func (b *Bitbucket) api(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+b.s.cfg.BitbucketTok {
		writeJSON(w, 401, map[string]any{"error": map[string]string{"message": "Unauthorized"}})
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/bitbucket")
	body := readBody(r)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, r.Method+" "+p)
	base := "/repositories/acme/shop"
	pr := base + "/pullrequests/9"
	switch {
	case p == base:
		writeJSON(w, 200, map[string]any{"uuid": "{repo-shop}", "full_name": "acme/shop", "is_private": true, "links": map[string]any{"html": map[string]any{"href": b.s.cfg.base() + "/bitbucket"}}})
	case p == "/user":
		writeJSON(w, 403, map[string]any{"error": map[string]string{"message": "Access tokens can't access /user"}})
	case r.Method == "POST" && p == base+"/hooks":
		id := fmt.Sprintf("{hook-%d}", len(b.hooks)+1)
		b.hooks[id] = bbHook{str(body["url"]), str(body["secret"])}
		writeJSON(w, 201, map[string]any{"uuid": id})
	case r.Method == "DELETE" && strings.HasPrefix(p, base+"/hooks/"):
		delete(b.hooks, strings.TrimPrefix(p, base+"/hooks/"))
		w.WriteHeader(204)
	case p == pr+"/diff":
		_, _ = w.Write([]byte(b.repo.FullDiff()))
	case strings.HasPrefix(p, base+"/src/"):
		rest := strings.TrimPrefix(p, base+"/src/")
		sha, path, _ := strings.Cut(rest, "/")
		c, ok := b.repo.Content(path)
		if !ok || sha != b.repo.SHA() {
			writeJSON(w, 404, map[string]any{"error": map[string]string{"message": "not found"}})
			return
		}
		_, _ = w.Write([]byte(c))
	case r.Method == "POST" && strings.HasPrefix(p, base+"/commit/"):
		sha := strings.TrimSuffix(strings.TrimPrefix(p, base+"/commit/"), "/statuses/build")
		b.statuses = append(b.statuses, fmt.Sprintf("%s %s — %s", sha[:7], str(body["state"]), str(body["description"])))
		writeJSON(w, 201, map[string]any{})
	case r.Method == "GET" && p == pr+"/comments":
		writeJSON(w, 200, map[string]any{"values": b.comments})
	case r.Method == "POST" && p == pr+"/comments":
		c := &bbC{ID: int64(600 + len(b.comments)), Content: asMap(body["content"]), User: bbBot, Inline: asMap(body["inline"]), Parent: asMap(body["parent"])}
		b.comments = append(b.comments, c)
		writeJSON(w, 201, c)
	case strings.HasPrefix(p, pr+"/comments/"):
		id, sub, _ := strings.Cut(strings.TrimPrefix(p, pr+"/comments/"), "/")
		c := b.find(id)
		if c == nil {
			writeJSON(w, 404, map[string]any{"error": map[string]string{"message": "not found"}})
			return
		}
		if sub == "resolve" {
			c.Resolution = map[string]any{"user": bbBot}
		}
		writeJSON(w, 200, c)
	default:
		writeJSON(w, 404, map[string]any{"error": map[string]string{"message": "not found " + r.Method + " " + p}})
	}
}

func (b *Bitbucket) find(id string) *bbC {
	for _, c := range b.comments {
		if fmt.Sprint(c.ID) == id {
			return c
		}
	}
	return nil
}

func (b *Bitbucket) send(event string, payload map[string]any) {
	body, _ := json.Marshal(payload)
	b.mu.Lock()
	hooks := map[string]bbHook{}
	for k, v := range b.hooks {
		hooks[k] = v
	}
	b.mu.Unlock()
	if len(hooks) == 0 {
		b.s.mu.Lock()
		b.s.logs = append(b.s.logs, Delivery{Provider: "bitbucket", Event: event, Response: "no webhook registered — connect Bitbucket in BugSentry first"})
		b.s.mu.Unlock()
	}
	for _, h := range hooks {
		mac := hmac.New(sha256.New, []byte(h.Secret))
		mac.Write(body)
		b.s.deliver("bitbucket", event, h.URL, body, map[string]string{"X-Event-Key": event, "X-Hub-Signature": "sha256=" + hex.EncodeToString(mac.Sum(nil))})
	}
}

func (b *Bitbucket) prPayload(actor bbAcct) map[string]any {
	return map[string]any{"actor": actor, "pullrequest": map[string]any{"id": 9, "title": "Add data loader and reporting", "state": "OPEN",
		"author": map[string]any{"display_name": "Developer"}, "source": map[string]any{"commit": map[string]any{"hash": b.repo.SHA()}},
		"links": map[string]any{"html": map[string]any{"href": b.s.cfg.base() + "/bitbucket#pr"}}}}
}

func (b *Bitbucket) dashboard(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	h := &strings.Builder{}
	fmt.Fprintf(h, `<div class="card"><h2>Repository acme/shop (private)</h2><p>Connect in BugSentry with repository <code>acme/shop</code> and token <code>%s</code>.</p><p>Webhooks registered: %d</p></div>`, esc(b.s.cfg.BitbucketTok), len(b.hooks))
	fmt.Fprintf(h, `<div class="card" id="pr"><h2>Pull request #9 · head <code>%s</code></h2><div class="row">`, b.repo.SHA()[:7])
	for _, a := range [][2]string{{"open", "Open pull request"}, {"fix", "Push a fix"}, {"reset", "Reset to vulnerable code"}} {
		fmt.Fprintf(h, `<form method="post" action="/bitbucket-action"><button class="btn%s" name="do" value="%s">%s</button></form>`, map[bool]string{true: "", false: " s"}[a[0] == "open"], a[0], a[1])
	}
	h.WriteString(`</div><h2 style="margin-top:14px">Build statuses</h2><pre>` + esc(strings.Join(b.statuses, "\n")) + `</pre><h2>Comments</h2><table><tr><th>Where</th><th>Comment</th><th>State</th><th>Act as Alice (maintainer)</th></tr>`)
	for _, c := range b.comments {
		if c.Parent != nil {
			continue
		}
		where := "general"
		if c.Inline != nil {
			where = fmt.Sprintf("%v:%v", c.Inline["path"], c.Inline["to"])
		}
		state := `<span class="chip">open</span>`
		if c.Resolution != nil {
			state = `<span class="chip ok">resolved by ` + esc(fmt.Sprint(asMap(c.Resolution["user"])["display_name"])) + `</span>`
			if u, ok := c.Resolution["user"].(bbAcct); ok {
				state = `<span class="chip ok">resolved by ` + esc(u.DisplayName) + `</span>`
			}
		}
		var replies []string
		for _, x := range b.comments {
			if x.Parent != nil && int64(num(x.Parent["id"])) == c.ID {
				replies = append(replies, x.User.DisplayName+": "+str(x.Content["raw"]))
			}
		}
		fmt.Fprintf(h, `<tr><td><code>%s</code></td><td><pre>%s</pre>%s</td><td>%s</td><td class="row">`, esc(where), esc(str(c.Content["raw"])), repliesHTML(replies), state)
		if c.Inline != nil {
			for _, a := range [][2]string{{"resolve", "Resolve"}, {"reopen", "Reopen"}, {"ignore", "Reply /bugsentry ignore"}} {
				fmt.Fprintf(h, `<form method="post" action="/bitbucket-action"><input type="hidden" name="c" value="%d"><button class="btn s" name="do" value="%s">%s</button></form>`, c.ID, a[0], a[1])
			}
		}
		h.WriteString(`</td></tr>`)
	}
	h.WriteString(`</table></div><div class="card"><h2>API calls from BugSentry</h2><pre>` + esc(strings.Join(b.calls[max(0, len(b.calls)-40):], "\n")) + `</pre></div>`)
	b.mu.Unlock()
	b.s.render(w, "Bitbucket", 0, template.HTML(h.String()))
}

func (b *Bitbucket) action(w http.ResponseWriter, r *http.Request) {
	do := r.FormValue("do")
	switch do {
	case "open":
		b.send("pullrequest:created", b.prPayload(bbAcct{"{dev}", "Developer"}))
	case "fix":
		b.repo.PushFix()
		b.send("pullrequest:updated", b.prPayload(bbAcct{"{dev}", "Developer"}))
	case "reset":
		b.repo.Reset()
		b.send("pullrequest:updated", b.prPayload(bbAcct{"{dev}", "Developer"}))
	default:
		b.mu.Lock()
		c := b.find(r.FormValue("c"))
		var raw string
		if c != nil {
			raw = str(c.Content["raw"])
			switch do {
			case "resolve":
				c.Resolution = map[string]any{"user": bbAlice}
			case "reopen":
				c.Resolution = nil
			case "ignore":
				b.comments = append(b.comments, &bbC{ID: int64(600 + len(b.comments)), Content: map[string]any{"raw": "/bugsentry ignore sandbox fixture, not production code"}, User: bbAlice, Parent: map[string]any{"id": c.ID}})
			}
		}
		b.mu.Unlock()
		if c != nil {
			p := b.prPayload(bbAlice)
			switch do {
			case "resolve", "reopen":
				p["comment"] = map[string]any{"id": c.ID, "content": map[string]any{"raw": raw}}
				b.send(map[string]string{"resolve": "pullrequest:comment_resolved", "reopen": "pullrequest:comment_reopened"}[do], p)
			case "ignore":
				p["comment"] = map[string]any{"id": 99000, "content": map[string]any{"raw": "/bugsentry ignore sandbox fixture, not production code"}, "parent": map[string]any{"id": c.ID}}
				b.send("pullrequest:comment_created", p)
			}
		}
	}
	http.Redirect(w, r, "/bitbucket#pr", http.StatusSeeOther)
}
