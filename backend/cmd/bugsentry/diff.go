package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/engine"
	"github.com/VITCS/super-couscous/backend/internal/report"
	"github.com/VITCS/super-couscous/backend/internal/scm"
)

// changeResult mirrors the server's POST /api/changes/scan response.
type changeResult struct {
	ID           string        `json:"id,omitempty"`
	Conclusion   string        `json:"conclusion"`
	Title        string        `json:"title"`
	Summary      string        `json:"summary"`
	FilesScanned int           `json:"filesScanned"`
	Rules        int           `json:"rules"`
	Blocking     int           `json:"blocking"`
	Excluded     int           `json:"excluded"`
	Findings     []report.Item `json:"findings"`
	Skipped      []struct {
		Path   string `json:"path"`
		Reason string `json:"reason"`
	} `json:"skipped"`
}

// baseFromCI finds the pull request's target branch in common CI variables.
func baseFromCI() string {
	for _, k := range []string{
		"BUGSENTRY_BASE",
		"GITHUB_BASE_REF",                     // GitHub Actions
		"CI_MERGE_REQUEST_TARGET_BRANCH_NAME", // GitLab CI
		"BITBUCKET_PR_DESTINATION_BRANCH",     // Bitbucket Pipelines
		"SYSTEM_PULLREQUEST_TARGETBRANCH",     // Azure Pipelines
		"CHANGE_TARGET",                       // Jenkins multibranch
		"DRONE_TARGET_BRANCH",                 // Drone / Woodpecker
		"CI_COMMIT_TARGET_BRANCH",             // Woodpecker
	} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			if k == "BUGSENTRY_BASE" {
				return v // any ref or commit, used as given
			}
			v = strings.TrimPrefix(v, "refs/heads/")
			if !strings.HasPrefix(v, "origin/") {
				v = "origin/" + v
			}
			return v
		}
	}
	return "origin/main"
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func runDiff(args []string) int {
	fl := flag.NewFlagSet("diff", flag.ExitOnError)
	base := fl.String("base", "", "branch or commit the change merges into (default: from CI variables, else origin/main)")
	format := fl.String("format", "text", "output: text, json, sarif or markdown")
	output := fl.String("output", "", "write the report to this file instead of stdout")
	local := fl.Bool("local", false, "scan offline with the built-in rules, even if BUGSENTRY_TOKEN is set")
	repo := fl.String("repo", "", "repository name shown in BugSentry (default: from the origin remote)")
	number := fl.Int("number", 0, "pull/merge request number shown in BugSentry")
	title := fl.String("title", "", "pull request title shown in BugSentry")
	link := fl.String("url", "", "pull request link shown in BugSentry")
	source := fl.String("source", "", "CI system name shown in BugSentry (default: detected)")
	failOn := fl.String("fail-on", "block", "exit 1 when: block (blocking findings), any (any finding) or never")
	_ = fl.Parse(args)
	switch *format {
	case "text", "json", "sarif", "markdown":
	default:
		fmt.Fprintln(os.Stderr, "error: --format must be text, json, sarif or markdown")
		return 2
	}

	dir := "."
	if fl.NArg() > 0 {
		dir = fl.Arg(0)
	}
	top, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: not a git repository:", err)
		return 2
	}
	top = strings.TrimSpace(top)
	if *base == "" {
		*base = baseFromCI()
	}
	mb, err := git(top, "merge-base", *base, "HEAD")
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: can't find where HEAD branched from %s (fetch it first, e.g. `git fetch origin main`): %v\n", *base, err)
		return 2
	}
	mb = strings.TrimSpace(mb)
	// compare the merge base with the working tree: committed and uncommitted changes
	diff, err := git(top, "diff", "--no-color", "--no-ext-diff", "--unified=0", "--find-renames", mb)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	var files []engine.File
	added := map[string]map[int]bool{}
	for _, cf := range scm.SplitUnifiedDiff(diff) {
		if cf.Removed || cf.Path == "" || engine.Skip(cf.Path) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(top, filepath.FromSlash(cf.Path)))
		if err != nil || len(b) > 1<<20 || bytes.IndexByte(b, 0) >= 0 {
			continue
		}
		lines := scm.AddedLines(cf.Patch)
		if len(lines) == 0 {
			continue
		}
		files = append(files, engine.File{Path: cf.Path, Content: string(b)})
		added[cf.Path] = lines
	}

	var res changeResult
	token := os.Getenv("BUGSENTRY_TOKEN")
	if token != "" && !*local {
		head, _ := git(top, "rev-parse", "HEAD")
		branch, _ := git(top, "rev-parse", "--abbrev-ref", "HEAD")
		if *repo == "" {
			*repo = repoFromRemote(top)
		}
		if *source == "" {
			*source = detectCI()
		}
		if *number == 0 {
			*number = prNumberFromCI()
		}
		payload := map[string]any{"source": *source, "repo": *repo, "number": *number, "title": *title, "url": *link,
			"ref": strings.TrimSpace(branch), "headSha": strings.TrimSpace(head), "diff": diff, "files": changeFiles(files)}
		res, err = postChange(token, payload)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 2
		}
	} else {
		res = localChange(files, added)
	}

	var out bytes.Buffer
	switch *format {
	case "json":
		enc := json.NewEncoder(&out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
	case "sarif":
		enc := json.NewEncoder(&out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report.ToSARIF(version, res.Findings))
	case "markdown":
		out.WriteString("### BugSentry: " + res.Title + "\n\n" + res.Summary)
	default:
		writeText(&out, res, *base, *output == "")
	}
	if *output != "" {
		if err := os.WriteFile(*output, out.Bytes(), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 2
		}
		fmt.Fprintf(os.Stderr, "BugSentry: %s (report: %s)\n", res.Title, *output)
	} else {
		_, _ = os.Stdout.Write(out.Bytes())
	}
	switch {
	case *failOn == "never":
	case *failOn == "any" && len(res.Findings) > 0:
		return 1
	case res.Conclusion == "failure":
		return 1
	}
	return 0
}

func changeFiles(files []engine.File) []map[string]string {
	out := make([]map[string]string, 0, len(files))
	for _, f := range files {
		out = append(out, map[string]string{"path": f.Path, "content": f.Content})
	}
	return out
}

// localChange scans offline with built-in rules and default policies:
// critical and malware block, high comments, the rest are monitored.
func localChange(files []engine.File, added map[string]map[int]bool) changeResult {
	var rules []*engine.Compiled
	for _, r := range engine.Builtin() {
		if c, err := engine.Compile(r); err == nil {
			rules = append(rules, c)
		}
	}
	res := engine.Scan(files, rules)
	items := []report.Item{}
	seen := map[string]bool{}
	for _, f := range res.Findings {
		on := false
		for l := f.Line; l <= max(f.Line, f.EndLine); l++ {
			on = on || added[f.Path][l]
		}
		if !on || seen[f.Fingerprint] {
			continue
		}
		seen[f.Fingerprint] = true
		mode := "monitor"
		switch {
		case f.Severity == engine.SevCritical || f.Product == "malware":
			mode = "block"
		case f.Severity == engine.SevHigh:
			mode = "comment"
		}
		items = append(items, report.NewItem(f, mode))
	}
	report.Sort(items)
	conclusion, title, blocking := report.Verdict(items)
	return changeResult{Conclusion: conclusion, Title: title, Summary: report.Markdown(len(files), len(rules), items, 0),
		FilesScanned: len(files), Rules: len(rules), Blocking: blocking, Findings: items}
}

func postChange(token string, payload map[string]any) (changeResult, error) {
	var res changeResult
	base := strings.TrimRight(os.Getenv("BUGSENTRY_URL"), "/")
	if base == "" {
		base = "http://localhost:8080"
	}
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", base+"/api/changes/scan", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return res, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode != 200 {
		return res, fmt.Errorf("server returned %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	err = json.Unmarshal(raw, &res)
	return res, err
}

func writeText(w io.Writer, res changeResult, base string, color bool) {
	c := func(code string) string {
		if color {
			return code
		}
		return ""
	}
	fmt.Fprintf(w, "%sScanned %d changed file(s) against %s with %d rules; reporting only added lines%s\n\n", c(dim), res.FilesScanned, base, res.Rules, c(reset))
	for _, f := range res.Findings {
		fmt.Fprintf(w, "%s%-8s%s %s%s%s  %s:%d  [%s]\n", c(sevColor[f.Severity]), strings.ToUpper(f.Severity), c(reset), c(bold), f.Title, c(reset), f.Path, f.Line, f.Mode)
		fmt.Fprintf(w, "         %s%s%s\n         %s\n", c(dim), f.RuleID, c(reset), f.Message)
		if f.Fix != nil {
			fmt.Fprintf(w, "         fix: %s\n", f.Fix.Replacement)
		}
		fmt.Fprintln(w)
	}
	if res.Excluded > 0 {
		fmt.Fprintf(w, "%s%d finding(s) skipped: triaged in BugSentry%s\n", c(dim), res.Excluded, c(reset))
	}
	fmt.Fprintf(w, "%s%s%s\n", c(bold), res.Title, c(reset))
}

// repoFromRemote turns the origin URL into owner/name.
func repoFromRemote(dir string) string {
	u, err := git(dir, "remote", "get-url", "origin")
	if err != nil {
		return filepath.Base(dir)
	}
	u = strings.TrimSuffix(strings.TrimSpace(u), ".git")
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
		if j := strings.Index(u, "@"); j >= 0 && j < strings.Index(u+"/", "/") {
			u = u[j+1:] // drop credentials
		}
		if j := strings.Index(u, "/"); j >= 0 {
			return u[j+1:]
		}
	}
	if strings.HasPrefix(u, "/") || strings.HasPrefix(u, ".") || filepath.IsAbs(u) {
		return filepath.Base(filepath.Clean(u)) // a local path: don't send the machine's folders
	}
	if i := strings.Index(u, ":"); i >= 0 { // git@host:owner/name
		return u[i+1:]
	}
	return u
}

func detectCI() string {
	for _, c := range []struct{ env, name string }{
		{"GITHUB_ACTIONS", "github-actions"}, {"GITLAB_CI", "gitlab-ci"}, {"BITBUCKET_BUILD_NUMBER", "bitbucket-pipelines"},
		{"TF_BUILD", "azure-pipelines"}, {"JENKINS_URL", "jenkins"}, {"CIRCLECI", "circleci"}, {"DRONE", "drone"},
		{"CI_PIPELINE_ID", "woodpecker"}, {"BUILDKITE", "buildkite"}, {"TEAMCITY_VERSION", "teamcity"},
	} {
		if os.Getenv(c.env) != "" {
			return c.name
		}
	}
	return "cli"
}

func prNumberFromCI() int {
	for _, k := range []string{"CI_MERGE_REQUEST_IID", "BITBUCKET_PR_ID", "SYSTEM_PULLREQUEST_PULLREQUESTNUMBER", "CHANGE_ID", "DRONE_PULL_REQUEST", "CI_COMMIT_PULL_REQUEST", "BUILDKITE_PULL_REQUEST"} {
		if n, err := strconv.Atoi(os.Getenv(k)); err == nil && n > 0 {
			return n
		}
	}
	// GitHub Actions: refs/pull/<n>/merge
	if ref := os.Getenv("GITHUB_REF"); strings.HasPrefix(ref, "refs/pull/") {
		if n, err := strconv.Atoi(strings.Split(strings.TrimPrefix(ref, "refs/pull/"), "/")[0]); err == nil {
			return n
		}
	}
	return 0
}
