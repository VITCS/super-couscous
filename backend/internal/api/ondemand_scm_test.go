package api

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/VITCS/super-couscous/backend/internal/bitbucket"
	"github.com/VITCS/super-couscous/backend/internal/scm"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

func lastPRScan(st *store.Store) store.PRScan {
	var s store.PRScan
	st.Read(func(db *store.DB) { s = *db.PRScans[len(db.PRScans)-1] })
	return s
}

func countPRScans(st *store.Store) int {
	n := 0
	st.Read(func(db *store.DB) { n = len(db.PRScans) })
	return n
}

func TestGitLabOnDemandReview(t *testing.T) {
	fg := &fakeGitLab{contents: map[string]string{}}
	for k, v := range prContents {
		fg.contents[k] = v
	}
	gl := httptest.NewServer(fg)
	defer gl.Close()
	app, srv, st, owner := newSCMApp(t, "")
	defer srv.Close()
	conn, _ := owner.must(201, "POST", "/api/integrations/scm", map[string]any{"provider": "gitlab", "baseUrl": gl.URL, "repo": "acme/shop", "token": "glpat-secret"})
	connID := conn["id"].(string)
	owner.must(200, "PUT", "/api/integrations/review-settings", map[string]string{"mode": "on_demand"})

	send := func(payload map[string]any) string {
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", srv.URL+"/api/webhooks/gitlab/"+connID, bytes.NewReader(b))
		req.Header.Set("X-Gitlab-Token", fg.hookToken)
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
	user := func(id int) map[string]any {
		return map[string]any{"id": id, "username": map[int]string{901: "dev", 902: "guest"}[id]}
	}
	mr := func(action, oldrev string, by int, reviewers, prev, cur []int) map[string]any {
		ids := func(xs []int) []any {
			out := []any{}
			for _, x := range xs {
				out = append(out, map[string]any{"id": x})
			}
			return out
		}
		p := map[string]any{"object_kind": "merge_request", "user": user(by), "reviewers": ids(reviewers),
			"object_attributes": map[string]any{"iid": 3, "action": action, "state": "opened", "title": "MR", "url": "https://gitlab.example/acme/shop/-/merge_requests/3", "oldrev": oldrev, "last_commit": map[string]any{"id": "def456"}}}
		if cur != nil {
			p["changes"] = map[string]any{"reviewers": map[string]any{"previous": ids(prev), "current": ids(cur)}}
		}
		return p
	}
	note := func(by int, text string) map[string]any {
		return map[string]any{"object_kind": "note", "user": user(by), "merge_request": map[string]any{"iid": 3},
			"object_attributes": map[string]any{"note": text, "noteable_type": "MergeRequest", "discussion_id": "top1", "url": "https://gitlab.example/n/1"}}
	}

	if res := send(mr("open", "", 901, nil, nil, nil)); !strings.HasPrefix(res, "on-demand mode") || countPRScans(st) != 0 {
		t.Fatalf("on-demand open: %q", res)
	}
	// a Guest asking BugSentry to review is refused
	send(mr("update", "", 902, []int{900}, nil, []int{900}))
	if countPRScans(st) != 0 || len(fg.notes) != 1 || fg.notes[0] != reviewDeniedMsg {
		t.Fatalf("guest reviewer request: scans=%d notes=%v", countPRScans(st), fg.notes)
	}
	// a Developer adds BugSentry as a reviewer: it reviews
	if res := send(mr("update", "", 901, []int{900}, []int{}, []int{900})); res != "review requested" {
		t.Fatalf("reviewer request: %q", res)
	}
	if s := lastPRScan(st); s.Trigger != "reviewer" || s.RequestedBy != "dev" || s.Status != "completed" || s.HeadSHA != "def456" || len(fg.statuses) != 2 {
		t.Fatalf("reviewer scan: %+v statuses=%v", s, fg.statuses)
	}
	// still a reviewer: a push of the same commit isn't reviewed twice; other users' pushes aren't reviewed without BugSentry as reviewer
	if res := send(mr("update", "old1", 901, []int{900}, nil, nil)); res != "already reviewed this commit" {
		t.Fatalf("same commit: %q", res)
	}
	if res := send(mr("update", "old1", 901, nil, nil, nil)); !strings.HasPrefix(res, "on-demand mode") {
		t.Fatalf("push without BugSentry as reviewer: %q", res)
	}
	// "/bugsentry review" always reviews (Developer), and is refused for a Guest
	if res := send(note(901, "/bugsentry review")); res != "review requested" {
		t.Fatalf("command: %q", res)
	}
	if s := lastPRScan(st); s.Trigger != "command" || s.Title != "MR" || countPRScans(st) != 2 {
		t.Fatalf("command scan: %+v", s)
	}
	send(note(902, "/bugsentry review"))
	if countPRScans(st) != 2 || fg.notes[len(fg.notes)-1] != reviewDeniedMsg {
		t.Fatalf("guest command should be refused")
	}
}

func TestBitbucketOnDemandReview(t *testing.T) {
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
	_ = st.Write(func(db *store.DB) error { db.SCMConnections[0].BotID = "{bot}"; return nil })
	owner.must(200, "PUT", "/api/integrations/review-settings", map[string]string{"mode": "on_demand"})

	send := func(event string, payload map[string]any) string {
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", srv.URL+"/api/webhooks/bitbucket/"+connID, bytes.NewReader(b))
		req.Header.Set("X-Event-Key", event)
		req.Header.Set("X-Hub-Signature", bitbucket.Sign(fb.hookSecret, b))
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
	pr := func(reviewers ...string) map[string]any {
		rs := []any{}
		for _, r := range reviewers {
			rs = append(rs, map[string]any{"uuid": r})
		}
		return map[string]any{"id": 9, "title": "PR", "state": "OPEN", "author": map[string]any{"display_name": "Dev"}, "reviewers": rs,
			"source": map[string]any{"commit": map[string]any{"hash": "abc999"}}, "links": map[string]any{"html": map[string]any{"href": "https://bitbucket.org/acme/shop/pull-requests/9"}}}
	}
	if res := send("pullrequest:created", map[string]any{"pullrequest": pr("{alice}")}); !strings.HasPrefix(res, "on-demand mode") {
		t.Fatalf("on-demand created: %q", res)
	}
	if res := send("pullrequest:updated", map[string]any{"pullrequest": pr("{alice}", "{bot}")}); !strings.HasPrefix(res, "scan started") {
		t.Fatalf("bot as reviewer: %q", res)
	}
	if s := lastPRScan(st); s.Trigger != "reviewer" || s.Status != "completed" {
		t.Fatalf("reviewer scan: %+v", s)
	}
	if res := send("pullrequest:updated", map[string]any{"pullrequest": pr("{alice}", "{bot}")}); res != "already reviewed this commit" {
		t.Fatalf("title edit: %q", res)
	}
	comment := map[string]any{"pullrequest": pr(), "actor": map[string]any{"uuid": "{dev}", "display_name": "Dev"},
		"comment": map[string]any{"id": 77, "content": map[string]any{"raw": "/bugsentry review"}}}
	if res := send("pullrequest:comment_created", comment); res != "review requested" {
		t.Fatalf("command: %q", res)
	}
	if s := lastPRScan(st); s.Trigger != "command" || s.RequestedBy != "Dev" || countPRScans(st) != 2 {
		t.Fatalf("command scan: %+v", s)
	}
	// public repository: Bitbucket can't tell us the commenter can write, so refuse
	_ = st.Write(func(db *store.DB) error { db.SCMConnections[0].Private = false; return nil })
	before := len(fb.comments)
	send("pullrequest:comment_created", comment)
	if countPRScans(st) != 2 || len(fb.comments) != before+1 || !strings.Contains(fb.comments[len(fb.comments)-1].Content["raw"].(string), "private repositories") {
		t.Fatalf("public repo command should be refused")
	}
}

// An enterprise GitLab on a private network with an internal certificate authority.
func TestPrivateGitHost(t *testing.T) {
	fg := &fakeGitLab{contents: map[string]string{}}
	gl := httptest.NewTLSServer(fg)
	defer gl.Close()
	pool, err := scm.LoadCAs(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: gl.Certificate().Raw}))
	if err != nil {
		t.Fatal(err)
	}
	_, loop, _ := net.ParseCIDR("127.0.0.0/8")
	connect := func(policy scm.NetPolicy) (int, map[string]any) {
		_, srv, _, owner := newSCMAppWith(t, SCMConfig{PublicAPIURL: "https://hooks.bugsentry.test", Net: policy})
		defer srv.Close()
		code, body, _ := owner.do("POST", "/api/integrations/scm", map[string]any{"provider": "gitlab", "baseUrl": gl.URL, "repo": "acme/shop", "token": "glpat-secret"})
		return code, body
	}
	code, body := connect(scm.NetPolicy{RootCAs: pool})
	if code != 400 || !strings.Contains(body["error"].(string), "BUGSENTRY_TRUSTED_SCM_HOSTS") {
		t.Fatalf("untrusted private host should be refused with guidance: %d %v", code, body)
	}
	if code, body := connect(scm.NetPolicy{Nets: []*net.IPNet{loop}}); code != 400 || !strings.Contains(body["error"].(string), "BUGSENTRY_SCM_CA_FILE") {
		t.Fatalf("trusted host with an unknown certificate authority must fail and say why: %d %v", code, body)
	}
	// a server that isn't listening: say so, not "rejected the token"
	_, srv0, _, owner0 := newSCMAppWith(t, SCMConfig{Net: scm.NetPolicy{AllowAll: true}})
	code0, body0, _ := owner0.do("POST", "/api/integrations/scm", map[string]any{"provider": "bitbucket-server", "baseUrl": "http://127.0.0.1:1", "repo": "ACME/shop", "token": "t"})
	srv0.Close()
	if code0 != 400 || !strings.Contains(body0["error"].(string), "couldn't reach the server") {
		t.Fatalf("unreachable server: %d %v", code0, body0)
	}
	if code, body := connect(scm.NetPolicy{Nets: []*net.IPNet{loop}, RootCAs: pool}); code != 201 {
		t.Fatalf("trusted host with its CA should connect: %d %v", code, body)
	}

	// the trusted list is shown to the team
	_, srv, _, owner := newSCMAppWith(t, SCMConfig{Net: scm.NetPolicy{Hosts: []string{"gitlab.corp.example"}, Nets: []*net.IPNet{loop}}})
	defer srv.Close()
	list, _ := owner.must(200, "GET", "/api/integrations/scm", nil)
	if hosts := list["trustedHosts"].([]any); len(hosts) != 2 || hosts[0] != "gitlab.corp.example" || hosts[1] != "127.0.0.0/8" {
		t.Fatalf("trusted hosts: %v", list["trustedHosts"])
	}
}
