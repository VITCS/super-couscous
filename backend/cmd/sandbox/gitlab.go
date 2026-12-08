package main

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

// GitLab emulates GitLab REST v4 for project acme/shop (id 42), merge request !3.
type GitLab struct {
	s        *Sandbox
	repo     *Repo
	mu       sync.Mutex
	hooks    map[string]glHook
	nextHook int
	statuses []string
	disc     []*glDisc
	notes    []string
	calls    []string
	lastSHA  string
	// on-demand review
	botReviewer bool
}

type glHook struct{ URL, Token string }

type glUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type glNoteT struct {
	ID         int64   `json:"id"`
	Body       string  `json:"body"`
	Author     glUser  `json:"author"`
	Resolvable bool    `json:"resolvable"`
	Resolved   bool    `json:"resolved"`
	ResolvedBy *glUser `json:"resolved_by"`
}

type glDisc struct {
	ID    string     `json:"id"`
	Notes []*glNoteT `json:"notes"`
	Path  string     `json:"-"`
	Line  int        `json:"-"`
}

var (
	glBot   = glUser{900, "bugsentry-bot"}
	glDev   = glUser{901, "developer"}
	glGuest = glUser{902, "guest"}
)

func newGitLab(s *Sandbox) *GitLab { return &GitLab{s: s, repo: newRepo(), hooks: map[string]glHook{}} }

func (g *GitLab) routes(m *http.ServeMux) {
	m.HandleFunc("/gitlab/api/v4/", g.api)
	m.HandleFunc("/gitlab", g.dashboard)
	m.HandleFunc("POST /gitlab-action", g.action)
}

func (g *GitLab) api(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("PRIVATE-TOKEN") != g.s.cfg.GitLabToken {
		writeJSON(w, 401, map[string]string{"message": "401 Unauthorized"})
		return
	}
	p := strings.TrimPrefix(r.URL.EscapedPath(), "/gitlab/api/v4")
	body := readBody(r)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, r.Method+" "+p)
	mr := "/projects/42/merge_requests/3"
	switch {
	case p == "/projects/acme%2Fshop" || p == "/projects/42":
		writeJSON(w, 200, map[string]any{"id": 42, "path_with_namespace": "acme/shop", "web_url": g.s.cfg.base() + "/gitlab", "visibility": "private"})
	case p == "/user":
		writeJSON(w, 200, glBot)
	case r.Method == "POST" && p == "/projects/42/hooks":
		g.nextHook++
		id := strconv.Itoa(g.nextHook)
		g.hooks[id] = glHook{str(body["url"]), str(body["token"])}
		writeJSON(w, 201, map[string]any{"id": g.nextHook})
	case r.Method == "DELETE" && strings.HasPrefix(p, "/projects/42/hooks/"):
		delete(g.hooks, strings.TrimPrefix(p, "/projects/42/hooks/"))
		w.WriteHeader(204)
	case p == mr:
		sha := g.repo.SHA()
		writeJSON(w, 200, map[string]any{"iid": 3, "title": "Add data loader and reporting", "sha": sha, "state": "opened", "web_url": g.s.cfg.base() + "/gitlab#mr",
			"author": glDev, "diff_refs": map[string]any{"base_sha": "base000", "start_sha": "base000", "head_sha": sha}})
	case p == mr+"/diffs":
		var out []any
		for _, path := range g.repo.Paths() {
			out = append(out, map[string]any{"old_path": path, "new_path": path, "diff": g.repo.Patch(path), "deleted_file": false})
		}
		writeJSON(w, 200, out)
	case strings.HasPrefix(p, "/projects/42/repository/files/"):
		path, _ := url.PathUnescape(strings.TrimSuffix(strings.TrimPrefix(p, "/projects/42/repository/files/"), "/raw"))
		c, ok := g.repo.Content(path)
		if !ok {
			writeJSON(w, 404, map[string]string{"message": "404 File Not Found"})
			return
		}
		_, _ = w.Write([]byte(c))
	case r.Method == "POST" && strings.HasPrefix(p, "/projects/42/statuses/"):
		sha := strings.TrimPrefix(p, "/projects/42/statuses/")
		g.statuses = append(g.statuses, fmt.Sprintf("%s %s — %s", sha[:7], str(body["state"]), str(body["description"])))
		writeJSON(w, 201, map[string]any{})
	case r.Method == "GET" && p == mr+"/discussions":
		writeJSON(w, 200, g.disc)
	case r.Method == "POST" && p == mr+"/discussions":
		pos := asMap(body["position"])
		d := &glDisc{ID: fmt.Sprintf("disc%02d", len(g.disc)+1), Path: str(pos["new_path"]), Line: int(num(pos["new_line"])),
			Notes: []*glNoteT{{ID: int64(5000 + len(g.disc)), Body: str(body["body"]), Author: glBot, Resolvable: true}}}
		if str(pos["head_sha"]) != g.repo.SHA() {
			writeJSON(w, 400, map[string]string{"message": "position head_sha is stale"})
			return
		}
		g.disc = append(g.disc, d)
		writeJSON(w, 201, d)
	case r.Method == "POST" && p == mr+"/notes":
		g.notes = append(g.notes, str(body["body"]))
		writeJSON(w, 201, map[string]any{})
	case strings.HasPrefix(p, mr+"/discussions/"):
		id, sub, _ := strings.Cut(strings.TrimPrefix(p, mr+"/discussions/"), "/")
		d := g.find(id)
		if d == nil {
			writeJSON(w, 404, map[string]string{"message": "404 Not found"})
			return
		}
		switch {
		case r.Method == "GET":
			writeJSON(w, 200, d)
		case r.Method == "POST" && sub == "notes":
			d.Notes = append(d.Notes, &glNoteT{ID: 7000, Body: str(body["body"]), Author: glBot})
			writeJSON(w, 201, map[string]any{})
		case r.Method == "PUT":
			d.Notes[0].Resolved = r.URL.Query().Get("resolved") == "true"
			u := glBot
			d.Notes[0].ResolvedBy = &u
			if !d.Notes[0].Resolved {
				d.Notes[0].ResolvedBy = nil
			}
			writeJSON(w, 200, d)
		}
	case strings.HasPrefix(p, "/projects/42/members/all/"):
		switch strings.TrimPrefix(p, "/projects/42/members/all/") {
		case "901":
			writeJSON(w, 200, map[string]any{"access_level": 30})
		case "902":
			writeJSON(w, 200, map[string]any{"access_level": 10})
		default:
			writeJSON(w, 404, map[string]string{"message": "404 Not found"})
		}
	default:
		writeJSON(w, 404, map[string]string{"message": "404 " + r.Method + " " + p})
	}
}

func (g *GitLab) find(id string) *glDisc {
	for _, d := range g.disc {
		if d.ID == id {
			return d
		}
	}
	return nil
}

func (g *GitLab) send(kind string, payload map[string]any) {
	body, _ := json.Marshal(payload)
	g.mu.Lock()
	hooks := map[string]glHook{}
	for k, v := range g.hooks {
		hooks[k] = v
	}
	g.mu.Unlock()
	if len(hooks) == 0 {
		g.s.mu.Lock()
		g.s.logs = append(g.s.logs, Delivery{Provider: "gitlab", Event: kind, Response: "no webhook registered — connect GitLab in BugSentry first"})
		g.s.mu.Unlock()
	}
	for _, h := range hooks {
		g.s.deliver("gitlab", kind, h.URL, body, map[string]string{"X-Gitlab-Token": h.Token, "X-Gitlab-Event": kind})
	}
}

func (g *GitLab) mrEvent(action, oldrev string) map[string]any {
	g.mu.Lock()
	reviewers := []any{}
	if g.botReviewer {
		reviewers = append(reviewers, glBot)
	}
	g.mu.Unlock()
	return map[string]any{"object_kind": "merge_request", "user": glDev, "reviewers": reviewers, "object_attributes": map[string]any{
		"iid": 3, "action": action, "state": "opened", "title": "Add data loader and reporting", "url": g.s.cfg.base() + "/gitlab#mr",
		"oldrev": oldrev, "last_commit": map[string]any{"id": g.repo.SHA()}}}
}

func (g *GitLab) dashboard(w http.ResponseWriter, r *http.Request) {
	b := &strings.Builder{}
	g.mu.Lock()
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				fmt.Fprintf(b, "<pre>render error: %v</pre>", rec)
			}
		}()
		fmt.Fprintf(b, `<div class="card"><h2>Project acme/shop</h2><p>Connect in BugSentry with GitLab URL <code>%s/gitlab</code>, project <code>acme/shop</code>, token <code>%s</code>.</p><p>Webhooks registered: %d</p></div>`,
			g.s.cfg.base(), esc(g.s.cfg.GitLabToken), len(g.hooks))
		fmt.Fprintf(b, `<div class="card" id="mr"><h2>Merge request !3 · head <code>%s</code></h2><div class="row">`, g.repo.SHA()[:7])
		for _, a := range [][2]string{{"open", "Open merge request"}, {"fix", "Push a fix"}, {"reset", "Reset to vulnerable code"}} {
			fmt.Fprintf(b, `<form method="post" action="/gitlab-action"><button class="btn%s" name="do" value="%s">%s</button></form>`, map[bool]string{true: "", false: " s"}[a[0] == "open"], a[0], a[1])
		}
		reviewerNote := "not a reviewer"
		if g.botReviewer {
			reviewerNote = "a reviewer"
		}
		fmt.Fprintf(b, `</div><p class="muted" style="margin:10px 0 4px">On-demand review · bugsentry-bot is %s:</p><div class="row">`, reviewerNote)
		for _, a := range [][2]string{{"reviewer-developer", "Add bugsentry-bot as reviewer (Developer)"}, {"reviewer-guest", "Add bugsentry-bot as reviewer (Guest)"}, {"unreviewer", "Remove bugsentry-bot as reviewer"}, {"review-developer", "Comment /bugsentry review (Developer)"}, {"review-guest", "Comment /bugsentry review (Guest)"}} {
			fmt.Fprintf(b, `<form method="post" action="/gitlab-action"><button class="btn s" name="do" value="%s">%s</button></form>`, a[0], a[1])
		}
		b.WriteString(`</div><h2 style="margin-top:14px">Commit statuses</h2><pre>` + esc(strings.Join(g.statuses, "\n")) + `</pre>`)
		b.WriteString(`<h2>Discussions</h2><table><tr><th>Where</th><th>Thread</th><th>State</th><th>Act as…</th></tr>`)
		for _, d := range g.disc {
			state := `<span class="chip">open</span>`
			if d.Notes[0].Resolved && d.Notes[0].ResolvedBy != nil {
				state = `<span class="chip ok">resolved by ` + esc(d.Notes[0].ResolvedBy.Username) + `</span>`
			}
			var rest []string
			for _, n := range d.Notes[1:] {
				rest = append(rest, n.Author.Username+": "+n.Body)
			}
			fmt.Fprintf(b, `<tr><td><code>%s:%d</code></td><td><pre>%s</pre>%s</td><td>%s</td><td class="row">`, esc(d.Path), d.Line, esc(d.Notes[0].Body), repliesHTML(rest), state)
			for _, a := range [][2]string{{"resolve-developer", "Resolve (Developer)"}, {"resolve-guest", "Resolve (Guest)"}, {"ignore-developer", "Reply /bugsentry ignore (Developer)"}, {"ignore-guest", "Reply /bugsentry ignore (Guest)"}} {
				fmt.Fprintf(b, `<form method="post" action="/gitlab-action"><input type="hidden" name="disc" value="%s"><button class="btn s" name="do" value="%s">%s</button></form>`, d.ID, a[0], a[1])
			}
			b.WriteString(`</td></tr>`)
		}
		if len(g.disc) == 0 {
			b.WriteString(`<tr><td colspan="4" class="muted">No discussions yet.</td></tr>`)
		}
		b.WriteString(`</table><h2 style="margin-top:14px">Overview notes</h2><pre>` + esc(strings.Join(g.notes, "\n")) + `</pre></div>`)
		b.WriteString(`<div class="card"><h2>API calls from BugSentry</h2><pre>` + esc(strings.Join(g.calls[max(0, len(g.calls)-40):], "\n")) + `</pre></div>`)
	}()
	g.mu.Unlock()
	g.s.render(w, "GitLab", 0, template.HTML(b.String()))
}

func (g *GitLab) action(w http.ResponseWriter, r *http.Request) {
	do := r.FormValue("do")
	switch do {
	case "open":
		g.send("Merge Request Hook", g.mrEvent("open", ""))
	case "fix":
		old := g.repo.SHA()
		g.repo.PushFix()
		g.send("Merge Request Hook", g.mrEvent("update", old))
	case "reset":
		old := g.repo.SHA()
		g.repo.Reset()
		g.send("Merge Request Hook", g.mrEvent("update", old))
	case "reviewer-developer", "reviewer-guest", "unreviewer":
		g.mu.Lock()
		was := g.botReviewer
		g.botReviewer = do != "unreviewer"
		g.mu.Unlock()
		prev, cur := []any{}, []any{}
		if was {
			prev = append(prev, glBot)
		}
		if do != "unreviewer" {
			cur = append(cur, glBot)
		}
		ev := g.mrEvent("update", "")
		ev["user"] = map[string]glUser{"reviewer-developer": glDev, "reviewer-guest": glGuest, "unreviewer": glDev}[do]
		ev["changes"] = map[string]any{"reviewers": map[string]any{"previous": prev, "current": cur}}
		g.send("Merge Request Hook", ev)
	case "review-developer", "review-guest":
		user := map[string]glUser{"review-developer": glDev, "review-guest": glGuest}[do]
		g.mu.Lock()
		g.notes = append(g.notes, user.Username+": /bugsentry review")
		g.mu.Unlock()
		g.send("Note Hook", map[string]any{"object_kind": "note", "user": user, "merge_request": map[string]any{"iid": 3},
			"object_attributes": map[string]any{"note": "/bugsentry review", "noteable_type": "MergeRequest", "discussion_id": "top" + randHex(3),
				"url": g.s.cfg.base() + "/gitlab#mr"}})
	default:
		verb, who, _ := strings.Cut(do, "-")
		user := map[string]glUser{"developer": glDev, "guest": glGuest}[who]
		g.mu.Lock()
		d := g.find(r.FormValue("disc"))
		if d != nil && verb == "resolve" {
			// GitLab only lets people with permission resolve; the sandbox lets anyone, BugSentry must check
			u := user
			d.Notes[0].Resolved, d.Notes[0].ResolvedBy = true, &u
		}
		if d != nil && verb == "ignore" {
			d.Notes = append(d.Notes, &glNoteT{ID: 8000, Body: "/bugsentry ignore sandbox fixture, not production code", Author: user})
		}
		g.mu.Unlock()
		if d != nil && verb == "ignore" {
			g.send("Note Hook", map[string]any{"object_kind": "note", "user": user, "merge_request": map[string]any{"iid": 3},
				"object_attributes": map[string]any{"note": "/bugsentry ignore sandbox fixture, not production code", "noteable_type": "MergeRequest",
					"discussion_id": d.ID, "url": g.s.cfg.base() + "/gitlab#mr"}})
		}
	}
	http.Redirect(w, r, "/gitlab#mr", http.StatusSeeOther)
}
