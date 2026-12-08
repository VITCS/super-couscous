package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/scm"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

func TestDismissalLabels(t *testing.T) {
	st, _ := store.Open(t.TempDir())
	mb := &mailbox{}
	app := New(st, []byte("test-secret-test-secret-test-secret"), nil).WithMail(mb)
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()
	u := newClient(t, srv.URL)
	me, _ := u.must(201, "POST", "/api/auth/signup", map[string]string{"email": "lab@bugsentry.test", "password": "password-123", "name": "Lab", "org": "Lab"})
	orgID := me["user"].(map[string]any)["orgId"].(string)
	u.must(201, "POST", "/api/projects/sample", nil)
	// a second project where one rule fires twice, for a remembered label
	pr, _ := u.must(201, "POST", "/api/projects", map[string]any{"name": "twins"})
	pid := pr["id"].(string)
	if inner, ok := pr["project"].(map[string]any); ok {
		pid = inner["id"].(string)
	}
	u.must(200, "POST", "/api/projects/"+pid+"/files", map[string]any{"files": []map[string]string{
		{"path": "a/one.py", "content": "def f(x):\n    return eval(x)\n"},
		{"path": "b/two.py", "content": "def g(y):\n    return eval(y)\n"},
	}})
	u.must(200, "POST", "/api/projects/"+pid+"/scan", nil)

	findings := func(query string) ([]map[string]any, map[string]any) {
		res, _ := u.must(200, "GET", "/api/findings?"+query, nil)
		var out []map[string]any
		for _, f := range res["findings"].([]any) {
			out = append(out, f.(map[string]any))
		}
		return out, res["facets"].(map[string]any)
	}
	open, _ := findings("status=open")
	// pick findings: two of the same rule (for a remembered label) and two others
	byRule := map[string][]map[string]any{}
	for _, f := range open {
		byRule[f["ruleId"].(string)] = append(byRule[f["ruleId"].(string)], f)
	}
	var pair []map[string]any
	var singles []map[string]any
	for _, fs := range byRule {
		if len(fs) >= 2 && pair == nil {
			pair = fs
		} else {
			singles = append(singles, fs[0])
		}
	}
	if pair == nil || len(singles) < 2 {
		t.Fatalf("sample project should have a repeated rule and other findings: %d open, %d rules", len(open), len(byRule))
	}
	id := func(f map[string]any) string { return f["id"].(string) }
	get := func(f map[string]any) map[string]any {
		r, _ := u.must(200, "GET", "/api/findings/"+id(f), nil)
		if inner, ok := r["finding"].(map[string]any); ok {
			return inner
		}
		return r
	}

	// ignoring without a label defaults to false positive
	u.must(200, "POST", "/api/findings/"+id(singles[0])+"/triage", map[string]any{"status": "ignored", "reason": "scanner can't see the validator"})
	if f := get(singles[0]); f["resolution"] != "false_positive" || f["status"] != "ignored" {
		t.Fatalf("default label: %v", f)
	}
	u.must(400, "POST", "/api/findings/"+id(singles[1])+"/triage", map[string]any{"status": "ignored", "resolution": "meh"})

	// by design, remembered for the rule: the other finding of that rule gets the same label
	u.must(200, "POST", "/api/findings/"+id(pair[0])+"/triage", map[string]any{"status": "ignored", "resolution": "by_design", "reason": "intended", "remember": true, "scope": "rule"})
	if f := get(pair[1]); f["status"] != "provisionally_ignored" || f["resolution"] != "by_design" {
		t.Fatalf("remembered label should carry over: %v", f)
	}

	// accepted risk: needs a reason and a valid review period; gets a review date
	u.must(400, "POST", "/api/findings/"+id(singles[1])+"/triage", map[string]any{"status": "ignored", "resolution": "accepted_risk"})
	u.must(400, "POST", "/api/findings/"+id(singles[1])+"/triage", map[string]any{"status": "ignored", "resolution": "accepted_risk", "reason": "x", "reviewInDays": 45})
	u.must(200, "POST", "/api/findings/"+id(singles[1])+"/triage", map[string]any{"status": "ignored", "resolution": "accepted_risk", "reason": "behind VPN, fix in Q3", "reviewInDays": 30})
	f := get(singles[1])
	exp, _ := time.Parse(time.RFC3339, f["resolutionExpires"].(string))
	if f["resolution"] != "accepted_risk" || exp.Before(time.Now().AddDate(0, 0, 29)) || exp.After(time.Now().AddDate(0, 0, 31)) {
		t.Fatalf("accepted risk review date: %v", f)
	}

	// facets and filtering
	_, facets := findings("status=all")
	res := facets["resolution"].(map[string]any)
	if num(res["false_positive"]) != 1 || num(res["by_design"]) < 2 || num(res["accepted_risk"]) != 1 {
		t.Fatalf("resolution facets: %v", res)
	}
	risky, _ := findings("status=ignored&resolution=accepted_risk")
	if len(risky) != 1 || id(risky[0]) != id(singles[1]) {
		t.Fatalf("filter by label: %d", len(risky))
	}

	// when the review date passes, the finding reopens on its own
	_ = st.Write(func(db *store.DB) error {
		for _, x := range db.Findings {
			if x.ID == id(singles[1]) {
				x.ResolutionExpires = time.Now().Add(-time.Hour)
			}
		}
		return nil
	})
	f = get(singles[1])
	if f["status"] != "ignored" {
		t.Fatalf("expiry applies when findings are listed, not on a single read: %v", f["status"])
	}
	findings("status=open")
	f = get(singles[1])
	if f["status"] != "open" || f["resolution"] != nil || !strings.Contains(f["triageReason"].(string), "Accepted risk expired") {
		t.Fatalf("expired risk should reopen: %v", f)
	}

	// reopening clears the label
	u.must(200, "POST", "/api/findings/"+id(singles[0])+"/triage", map[string]any{"status": "open"})
	if f := get(singles[0]); f["resolution"] != nil {
		t.Fatalf("reopen should clear the label: %v", f)
	}

	// code-review commands carry labels; accepted risk needs a reason; expired dismissals stop applying
	fp := pair[1]["fingerprint"].(string)
	cmd, _ := scm.ParseCommand("/bugsentry accepted-risk")
	if r := app.applyCommand(orgID, "github", "fpX", cmd, "maya", ""); !strings.Contains(r, "needs a reason") {
		t.Fatalf("accepted risk without a reason: %q", r)
	}
	cmd, _ = scm.ParseCommand("/bugsentry accepted-risk 30d compensating control in place")
	if r := app.applyCommand(orgID, "github", "fpX", cmd, "maya", ""); !strings.Contains(r, "accepted risk") || !strings.Contains(r, "reopens for review") {
		t.Fatalf("accepted risk reply: %q", r)
	}
	cmd, _ = scm.ParseCommand("/bugsentry by-design admins only")
	app.applyCommand(orgID, "gitlab", fp, cmd, "maya", "")
	st.Read(func(db *store.DB) {
		sup := suppressedMap(db, orgID)
		if sup["fpX"] == nil || sup["fpX"].Resolution != "accepted_risk" || sup["fpX"].Expires.IsZero() || sup[fp] == nil || sup[fp].Resolution != "by_design" {
			t.Errorf("suppressions: %+v %+v", sup["fpX"], sup[fp])
		}
	})
	_ = st.Write(func(db *store.DB) error {
		for _, s := range db.Suppressions {
			if s.Fingerprint == "fpX" {
				s.Expires = time.Now().Add(-time.Minute)
			}
		}
		return nil
	})
	st.Read(func(db *store.DB) {
		if suppressedMap(db, orgID)["fpX"] != nil {
			t.Error("an expired accepted risk must not suppress findings in reviews")
		}
	})
}
