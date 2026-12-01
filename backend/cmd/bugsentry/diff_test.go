package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/VITCS/super-couscous/backend/internal/api"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
}

// newRepo makes a repo whose main branch has an old eval() and a feature
// branch that adds another eval() and a malicious dependency.
func newRepo(t *testing.T) string {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	write := func(p, c string) {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, p), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run(t, dir, "git", "init", "-q", "-b", "main")
	write("app.py", "def old(a):\n    return eval(a)\n")
	run(t, dir, "git", "add", ".")
	run(t, dir, "git", "commit", "-q", "-m", "base")
	run(t, dir, "git", "checkout", "-q", "-b", "feature")
	write("app.py", "def old(a):\n    return eval(a)\n\ndef new(b):\n    return eval(b)\n")
	write("package.json", "{\n  \"dependencies\": {\n    \"event-stream\": \"3.3.6\"\n  }\n}\n")
	run(t, dir, "git", "add", ".")
	run(t, dir, "git", "commit", "-q", "-m", "feature")
	return dir
}

func TestDiffLocal(t *testing.T) {
	dir := newRepo(t)
	t.Setenv("BUGSENTRY_TOKEN", "")
	out := filepath.Join(t.TempDir(), "r.json")
	if code := runDiff([]string{"--base", "main", "--format", "json", "--output", out, dir}); code != 1 {
		t.Fatalf("malware dependency should fail the check, exit %d", code)
	}
	var res changeResult
	b, _ := os.ReadFile(out)
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	evals := 0
	for _, f := range res.Findings {
		if f.Path == "app.py" {
			evals++
			if f.Line != 5 {
				t.Fatalf("only the added eval (line 5) should be reported, got line %d", f.Line)
			}
		}
	}
	if evals != 1 || res.Conclusion != "failure" || res.FilesScanned != 2 {
		t.Fatalf("unexpected result: %+v", res)
	}

	// SARIF to a file; --fail-on never keeps CI green
	sarif := filepath.Join(t.TempDir(), "r.sarif")
	if code := runDiff([]string{"--base", "main", "--format", "sarif", "--output", sarif, "--fail-on", "never", dir}); code != 0 {
		t.Fatalf("--fail-on never: exit %d", code)
	}
	if b, _ := os.ReadFile(sarif); !strings.Contains(string(b), `"version": "2.1.0"`) {
		t.Fatalf("sarif output: %s", b)
	}

	// nothing changed against itself
	if code := runDiff([]string{"--base", "HEAD", "--output", filepath.Join(t.TempDir(), "x.txt"), dir}); code != 0 {
		t.Fatalf("empty change should pass, exit %d", code)
	}
}

func TestBaseFromCI(t *testing.T) {
	for _, k := range []string{"BUGSENTRY_BASE", "GITHUB_BASE_REF", "CI_MERGE_REQUEST_TARGET_BRANCH_NAME", "BITBUCKET_PR_DESTINATION_BRANCH", "SYSTEM_PULLREQUEST_TARGETBRANCH", "CHANGE_TARGET", "DRONE_TARGET_BRANCH", "CI_COMMIT_TARGET_BRANCH"} {
		t.Setenv(k, "")
	}
	if b := baseFromCI(); b != "origin/main" {
		t.Fatalf("default: %s", b)
	}
	t.Setenv("SYSTEM_PULLREQUEST_TARGETBRANCH", "refs/heads/release/2.0")
	if b := baseFromCI(); b != "origin/release/2.0" {
		t.Fatalf("azure: %s", b)
	}
	t.Setenv("BUGSENTRY_BASE", "abc123")
	if b := baseFromCI(); b != "abc123" {
		t.Fatalf("explicit: %s", b)
	}
	for in, want := range map[string]string{
		"https://user:pw@git.acme.test/acme/api.git": "acme/api",
		"git@github.com:acme/api.git":                "acme/api",
		"ssh://git@gitea.acme.test:2222/team/svc":    "team/svc",
		"/home/me/src/shop.git":                      "shop",
	} {
		dir := t.TempDir()
		run(t, dir, "git", "init", "-q")
		run(t, dir, "git", "remote", "add", "origin", in)
		if got := repoFromRemote(dir); got != want {
			t.Fatalf("repoFromRemote(%s) = %s, want %s", in, got, want)
		}
	}
}

// captureMail records outgoing email so the test can follow the verify link.
type captureMail struct{ last string }

func (c *captureMail) Enabled() bool { return true }
func (c *captureMail) Send(to, subject, body string) (bool, error) {
	c.last = body
	return true, nil
}

func TestDiffRemote(t *testing.T) {
	dir := newRepo(t)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mail := &captureMail{}
	srv := httptest.NewServer(api.New(st, []byte("test-secret-test-secret-test-secret"), nil).WithAppURL("http://app.test").WithMail(mail).Handler())
	defer srv.Close()

	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar}
	post := func(path string, body any) map[string]any {
		b, _ := json.Marshal(body)
		res, err := hc.Post(srv.URL+path, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		if res.StatusCode >= 300 {
			t.Fatalf("%s: %d %v", path, res.StatusCode, out)
		}
		return out
	}
	post("/api/auth/signup", map[string]string{"email": "ci@example.test", "password": "password-123", "name": "CI", "org": "CI"})
	i := strings.Index(mail.last, "token=")
	post("/api/auth/verify-email", map[string]string{"token": strings.Fields(mail.last[i+6:])[0]})
	post("/api/billing/change", map[string]any{"plan": "team", "seats": 1, "interval": "month"})
	token := post("/api/me/api-token", nil)["token"].(string)

	t.Setenv("BUGSENTRY_TOKEN", token)
	t.Setenv("BUGSENTRY_URL", srv.URL)
	for _, k := range []string{"GITHUB_ACTIONS", "GITLAB_CI", "BITBUCKET_BUILD_NUMBER", "TF_BUILD", "CI_MERGE_REQUEST_IID", "BITBUCKET_PR_ID", "SYSTEM_PULLREQUEST_PULLREQUESTNUMBER"} {
		t.Setenv(k, "") // the test may itself run in CI
	}
	t.Setenv("CHANGE_ID", "12") // Jenkins multibranch PR number
	t.Setenv("JENKINS_URL", "https://ci.example.test/")
	out := filepath.Join(t.TempDir(), "r.json")
	if code := runDiff([]string{"--base", "main", "--format", "json", "--output", out, dir}); code != 1 {
		t.Fatalf("server verdict should fail the check, exit %d", code)
	}
	var res changeResult
	b, _ := os.ReadFile(out)
	if err := json.Unmarshal(b, &res); err != nil || res.ID == "" || res.Conclusion != "failure" {
		t.Fatalf("remote result: %v %s", err, b)
	}
	var recorded *store.PRScan
	st.Read(func(db *store.DB) {
		for _, s := range db.PRScans {
			if s.ID == res.ID {
				cp := *s
				recorded = &cp
			}
		}
	})
	if recorded == nil || recorded.Source != "jenkins" || recorded.Number != 12 || recorded.Ref != "feature" || recorded.Repo == "" || len(recorded.HeadSHA) != 40 {
		t.Fatalf("recorded scan: %+v", recorded)
	}
}
