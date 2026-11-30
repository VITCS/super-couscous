package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"

	"github.com/VITCS/super-couscous/backend/internal/store"
)

// client is a tiny cookie-carrying JSON client against the test server.
type client struct {
	t    *testing.T
	base string
	hc   *http.Client
}

func newClient(t *testing.T, base string) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: base, hc: &http.Client{Jar: jar}}
}

func (c *client) do(method, path string, body any) (int, map[string]any, []any) {
	c.t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, rdr)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.hc.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var obj map[string]any
	var arr []any
	if len(raw) > 0 && raw[0] == '[' {
		_ = json.Unmarshal(raw, &arr)
	} else {
		_ = json.Unmarshal(raw, &obj)
	}
	return res.StatusCode, obj, arr
}

func (c *client) must(want int, method, path string, body any) (map[string]any, []any) {
	c.t.Helper()
	code, obj, arr := c.do(method, path, body)
	if code != want {
		c.t.Fatalf("%s %s: want %d, got %d: %v", method, path, want, code, obj)
	}
	return obj, arr
}

func num(v any) int { f, _ := v.(float64); return int(f) }

func TestEndToEnd(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mb := &mailbox{}
	srv := httptest.NewServer(New(st, []byte("test-secret-test-secret-test-secret"), []string{"admin@bugsentry.test"}).WithMail(mb).Handler())
	defer srv.Close()

	anon := newClient(t, srv.URL)
	anon.must(401, "GET", "/api/findings", nil)
	_, plans := anon.must(200, "GET", "/api/plans", nil)
	if len(plans) != 3 {
		t.Fatalf("want 3 plans, got %d", len(plans))
	}
	anon.must(201, "POST", "/api/leads/demo", map[string]string{"email": "lead@bugsentry.test", "first": "Lee", "company": "Acme"})
	anon.must(400, "POST", "/api/leads/newsletter", map[string]string{"email": "nope"})

	// --- user signs up: Free plan by default
	u := newClient(t, srv.URL)
	u.must(201, "POST", "/api/auth/signup", map[string]string{"email": "dev@bugsentry.test", "password": "password-123", "name": "Dev", "org": "Dev Team"})
	verifyEmail(t, u, mb, "dev@bugsentry.test")
	me, _ := u.must(200, "GET", "/api/me", nil)
	if me["plan"] != "free" || me["isAdmin"] != false {
		t.Fatalf("unexpected me: %v", me)
	}
	u.must(403, "GET", "/api/admin/overview", nil)

	// --- sample project: project + scan metered
	sample, _ := u.must(201, "POST", "/api/projects/sample", nil)
	pid := sample["project"].(map[string]any)["id"].(string)
	if n := num(sample["scan"].(map[string]any)["counts"].(map[string]any)["open"]); n < 20 {
		t.Fatalf("sample scan found only %d findings", n)
	}
	bill, _ := u.must(200, "GET", "/api/billing", nil)
	usage := bill["usage"].(map[string]any)
	if num(usage["scans"]) != 1 || num(usage["projects"]) != 1 {
		t.Fatalf("usage not metered: %v", usage)
	}

	// --- findings, triage with memory, autofix
	list, _ := u.must(200, "GET", "/api/findings?project="+pid, nil)
	var yamlID, depID string
	for _, f := range list["findings"].([]any) {
		m := f.(map[string]any)
		switch m["ruleId"] {
		case "python.yaml-unsafe-load":
			yamlID = m["id"].(string)
		case "deps.CVE-2021-44906":
			depID = m["id"].(string)
		}
	}
	if yamlID == "" || depID == "" {
		t.Fatal("expected yaml and minimist findings")
	}
	res, _ := u.must(200, "POST", "/api/findings/"+depID+"/triage", map[string]any{"status": "ignored", "reason": "build-only", "remember": true, "scope": "file"})
	if res["memory"] == nil {
		t.Fatal("memory not created")
	}
	fix, _ := u.must(200, "POST", "/api/findings/"+yamlID+"/apply-fix", nil)
	if num(fix["scan"].(map[string]any)["fixed"]) != 1 {
		t.Fatalf("autofix did not resolve the finding: %v", fix)
	}
	got, _ := u.must(200, "GET", "/api/findings/"+depID, nil)
	if got["finding"].(map[string]any)["status"] != "ignored" {
		t.Fatal("triage was lost after rescan")
	}

	// --- free plan limits: custom rules (3) and projects (3)
	for i := 0; i < 3; i++ {
		u.must(201, "POST", "/api/rules", map[string]any{"id": fmt.Sprintf("dev.rule-%d", i), "message": "m", "severity": "low", "languages": []string{"python"}, "patterns": []string{"print(...)"}})
	}
	u.must(402, "POST", "/api/rules", map[string]any{"id": "dev.rule-x", "message": "m", "severity": "low", "languages": []string{"python"}, "patterns": []string{"print(...)"}})
	u.must(201, "POST", "/api/projects", map[string]any{"name": "p2"})
	u.must(201, "POST", "/api/projects", map[string]any{"name": "p3"})
	u.must(402, "POST", "/api/projects", map[string]any{"name": "p4"})
	tok, _ := u.must(200, "POST", "/api/me/api-token", nil)
	cli := newClient(t, srv.URL)
	cliReq := func(want int) {
		req, _ := http.NewRequest("POST", srv.URL+"/api/cli/scan", bytes.NewReader([]byte(`{"project":"p2","files":[{"path":"a.py","content":"eval(x)\n"}]}`)))
		req.Header.Set("Authorization", "Bearer "+tok["token"].(string))
		resp, err := cli.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("cli scan: want %d got %d", want, resp.StatusCode)
		}
	}
	cliReq(402) // CLI upload is a Team feature

	// --- upgrade to Team: trial, then admin ends the period -> paid renewal
	b, _ := u.must(200, "POST", "/api/billing/change", map[string]any{"plan": "team", "seats": 5, "interval": "month"})
	sub := b["subscription"].(map[string]any)
	if sub["plan"] != "team" || sub["status"] != "trialing" || num(sub["seats"]) != 5 {
		t.Fatalf("unexpected subscription after upgrade: %v", sub)
	}
	u.must(201, "POST", "/api/projects", map[string]any{"name": "p4"})
	cliReq(200)
	u.must(400, "POST", "/api/billing/change", map[string]any{"plan": "enterprise"})

	// --- admin
	ad := newClient(t, srv.URL)
	ad.must(201, "POST", "/api/auth/signup", map[string]string{"email": "admin@bugsentry.test", "password": "password-123", "name": "Admin"})
	verifyEmail(t, ad, mb, "admin@bugsentry.test")
	ov, _ := ad.must(200, "GET", "/api/admin/overview", nil)
	if num(ov["users"]) != 2 || num(ov["byPlan"].(map[string]any)["team"]) != 1 || num(ov["leads"].(map[string]any)["demo"]) != 1 {
		t.Fatalf("unexpected overview: %v", ov)
	}
	_, orgs := ad.must(200, "GET", "/api/admin/orgs?q=dev", nil)
	if len(orgs) != 1 {
		t.Fatalf("want 1 org matching dev, got %d", len(orgs))
	}
	orgID := orgs[0].(map[string]any)["id"].(string)
	s2, _ := ad.must(200, "PUT", "/api/admin/orgs/"+orgID+"/subscription", map[string]any{"endPeriodNow": true})
	if s2["status"] != "active" {
		t.Fatalf("trial should convert to active at period end: %v", s2)
	}
	b, _ = u.must(200, "GET", "/api/billing", nil)
	invs := b["invoices"].([]any)
	if num(invs[0].(map[string]any)["amountCents"]) != 5*4000 {
		t.Fatalf("renewal invoice should be 5 x $40: %v", invs[0])
	}
	ov, _ = ad.must(200, "GET", "/api/admin/overview", nil)
	if num(ov["mrrCents"]) != 20000 {
		t.Fatalf("MRR should be $200, got %v", ov["mrrCents"])
	}

	// --- cancel: stays Team until period end, then drops to Free
	b, _ = u.must(200, "POST", "/api/billing/change", map[string]any{"plan": "free"})
	if b["subscription"].(map[string]any)["cancelAtPeriodEnd"] != true {
		t.Fatal("downgrade should be scheduled")
	}
	ad.must(200, "PUT", "/api/admin/orgs/"+orgID+"/subscription", map[string]any{"endPeriodNow": true})
	me, _ = u.must(200, "GET", "/api/me", nil)
	if me["plan"] != "free" {
		t.Fatalf("expected free after cancellation, got %v", me["plan"])
	}

	_, users := ad.must(200, "GET", "/api/admin/users", nil)
	_, leads := ad.must(200, "GET", "/api/admin/leads", nil)
	_, ev := ad.must(200, "GET", "/api/admin/usage?org="+orgID, nil)
	_, inv := ad.must(200, "GET", "/api/admin/invoices", nil)
	if len(users) != 2 || len(leads) != 1 || len(ev) == 0 || len(inv) < 2 {
		t.Fatalf("admin lists: users=%d leads=%d usage=%d invoices=%d", len(users), len(leads), len(ev), len(inv))
	}

	// --- isolation: another org cannot see this org's data
	ad.must(404, "GET", "/api/projects/"+pid, nil)
	ad.must(404, "GET", "/api/findings/"+yamlID, nil)

	// --- logout clears the session
	u.must(204, "POST", "/api/auth/logout", nil)
	u.must(401, "GET", "/api/me", nil)
}
