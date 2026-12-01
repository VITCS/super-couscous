package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/VITCS/super-couscous/backend/internal/store"
)

func TestChangeScanAPI(t *testing.T) {
	st, _ := store.Open(t.TempDir())
	mb := &mailbox{}
	srv := httptest.NewServer(New(st, []byte("test-secret-test-secret-test-secret"), nil).WithAppURL("http://app.test").WithMail(mb).Handler())
	defer srv.Close()

	u := newClient(t, srv.URL)
	u.must(201, "POST", "/api/auth/signup", map[string]string{"email": "ci@bugsentry.test", "password": "password-123", "name": "CI", "org": "CI Team"})
	verifyEmail(t, newClient(t, srv.URL), mb, "ci@bugsentry.test")
	tok, _ := u.must(200, "POST", "/api/me/api-token", nil)
	token := tok["token"].(string)

	files := []map[string]string{}
	for p, c := range prContents {
		files = append(files, map[string]string{"path": p, "content": c})
	}
	// legacy.py: line 1 already existed (not reported); only line 2 is added
	files = append(files, map[string]string{"path": "legacy.py", "content": "eval(a)\neval(b)\n", "patch": "@@ -1 +1,2 @@\n eval(a)\n+eval(b)\n"})
	files = append(files, map[string]string{"path": "../etc/passwd", "content": "x"})
	body := map[string]any{"source": "jenkins", "repo": "acme/api", "number": 7, "title": "Add loader", "url": "https://git.acme.test/acme/api/pulls/7",
		"ref": "feature/loader", "headSha": "abcdef1234567", "diff": prDiff, "files": files}

	call := func(query string, auth bool, b any) (int, http.Header, []byte) {
		raw, _ := json.Marshal(b)
		req, _ := http.NewRequest("POST", srv.URL+"/api/changes/scan"+query, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		if auth {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header, out
	}

	if code, _, _ := call("", false, body); code != 401 {
		t.Fatalf("needs auth, got %d", code)
	}
	if code, _, _ := call("", true, body); code != 402 {
		t.Fatalf("Free plan should get 402, got %d", code)
	}
	u.must(200, "POST", "/api/billing/change", map[string]any{"plan": "team", "seats": 2, "interval": "month"})
	if code, _, _ := call("?format=xml", true, body); code != 400 {
		t.Fatalf("bad format should be 400, got %d", code)
	}
	if code, _, _ := call("", true, map[string]any{"diff": prDiff}); code != 400 {
		t.Fatalf("no files should be 400, got %d", code)
	}

	// --- JSON
	code, hdr, raw := call("", true, body)
	if code != 200 {
		t.Fatalf("scan: %d %s", code, raw)
	}
	var res changeResponse
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if res.Conclusion != "failure" || hdr.Get("X-BugSentry-Conclusion") != "failure" || res.Blocking < 1 {
		t.Fatalf("malware dependency should block: %+v", res)
	}
	got := map[string]int{}
	for _, f := range res.Findings {
		got[f.Path]++
		if f.Path == "legacy.py" && f.Line != 2 {
			t.Fatalf("legacy.py: only the added line should be reported, got line %d", f.Line)
		}
		if f.Mode == "" || f.Level == "" || f.Fingerprint == "" {
			t.Fatalf("finding missing mode/level/fingerprint: %+v", f)
		}
	}
	for _, p := range []string{"app.py", "svc/db.go", "package.json", "legacy.py"} {
		if got[p] == 0 {
			t.Fatalf("expected a finding in %s, got %v", p, got)
		}
	}
	if got["legacy.py"] != 1 {
		t.Fatalf("legacy.py should have exactly one finding, got %d", got["legacy.py"])
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Reason != "invalid path" {
		t.Fatalf("../etc/passwd should be skipped: %+v", res.Skipped)
	}
	if !strings.Contains(res.Summary, "| Severity | Issue |") || res.FilesScanned != 4 {
		t.Fatalf("summary/files: %d %s", res.FilesScanned, res.Summary)
	}

	// --- SARIF
	code, hdr, raw = call("?format=sarif", true, body)
	if code != 200 || !strings.HasPrefix(hdr.Get("Content-Type"), "application/sarif+json") {
		t.Fatalf("sarif: %d %s", code, hdr.Get("Content-Type"))
	}
	var sarif struct {
		Version string `json:"version"`
		Runs    []struct {
			Tool struct {
				Driver struct {
					Name  string `json:"name"`
					Rules []struct {
						ID string `json:"id"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Results []struct {
				RuleID    string `json:"ruleId"`
				RuleIndex int    `json:"ruleIndex"`
				Level     string `json:"level"`
				Locations []struct {
					PhysicalLocation struct {
						ArtifactLocation struct {
							URI string `json:"uri"`
						} `json:"artifactLocation"`
						Region struct {
							StartLine int `json:"startLine"`
						} `json:"region"`
					} `json:"physicalLocation"`
				} `json:"locations"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(raw, &sarif); err != nil {
		t.Fatal(err)
	}
	run := sarif.Runs[0]
	if sarif.Version != "2.1.0" || run.Tool.Driver.Name != "BugSentry" || len(run.Results) != len(res.Findings) {
		t.Fatalf("sarif shape: %s", raw)
	}
	errors := 0
	for _, r := range run.Results {
		if run.Tool.Driver.Rules[r.RuleIndex].ID != r.RuleID || r.Locations[0].PhysicalLocation.Region.StartLine < 1 {
			t.Fatalf("bad sarif result: %+v", r)
		}
		if r.Level == "error" {
			errors++
		}
	}
	if errors != res.Blocking {
		t.Fatalf("blocking findings should be SARIF errors: %d vs %d", errors, res.Blocking)
	}

	// --- Markdown
	code, _, raw = call("?format=markdown", true, body)
	if code != 200 || !strings.HasPrefix(string(raw), "### BugSentry: ") {
		t.Fatalf("markdown: %d %s", code, raw)
	}

	// --- a clean change passes; a file without a diff counts as new
	code, _, raw = call("", true, map[string]any{"files": []map[string]string{{"path": "ok.py", "content": "print('hi')\n"}}})
	if code != 200 || !strings.Contains(string(raw), `"conclusion":"success"`) || !strings.Contains(string(raw), `"filesScanned":1`) {
		t.Fatalf("clean change: %d %s", code, raw)
	}

	// --- history and usage
	status, _ := u.must(200, "GET", "/api/integrations/github", nil)
	scans := status["prScans"].([]any)
	if len(scans) != 4 {
		t.Fatalf("want 4 recorded change scans, got %d", len(scans))
	}
	last := scans[len(scans)-1].(map[string]any) // newest first; this is the first JSON scan
	if last["provider"] != "api" || last["source"] != "jenkins" || last["repo"] != "acme/api" || num(last["number"]) != 7 || last["ref"] != "feature/loader" || last["conclusion"] != "failure" {
		t.Fatalf("recorded scan: %v", last)
	}
	bill, _ := u.must(200, "GET", "/api/billing", nil)
	if num(bill["usage"].(map[string]any)["scans"]) != 4 {
		t.Fatalf("each change scan should count toward the plan: %v", bill["usage"])
	}
}
