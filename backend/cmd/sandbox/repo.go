package main

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Repo is the sandbox's "acme/shop" pull request: the files it adds or changes.
// Every provider (GitHub, GitLab, Bitbucket) serves the same scenario.
type Repo struct {
	mu    sync.Mutex
	files map[string]string // path -> content at the PR head
	head  int               // bumps on every push
}

func newRepo() *Repo {
	return &Repo{head: 1, files: map[string]string{
		"app.py":                "import yaml\nimport os\n\ndef load(data):\n    return yaml.load(data)\n\ndef ping(host):\n    return os.system(\"ping -c1 \" + host)\n",
		"svc/db.go":             "package svc\n\nimport (\n\t\"database/sql\"\n\t\"fmt\"\n)\n\nfunc Get(db *sql.DB, id string) {\n\tdb.Query(fmt.Sprintf(\"SELECT * FROM t WHERE id = '%s'\", id))\n}\n",
		"web/profile.js":        "export function render(user) {\n  document.getElementById(\"bio\").innerHTML = user.bio;\n}\n",
		"package.json":          "{\n  \"name\": \"shop\",\n  \"dependencies\": {\n    \"event-stream\": \"3.3.6\",\n    \"lodash\": \"4.17.15\"\n  }\n}\n",
		"tests/test_helpers.py": "import hashlib\n\ndef h(x):\n    return hashlib.md5(x)\n",
	}}
}

// SHA is the current head commit id.
func (r *Repo) SHA() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := fmt.Sprintf("%x", 0xabc000+r.head) // e.g. abc001
	return h + strings.Repeat("0", 40-len(h))
}

// Paths returns changed files in a stable order.
func (r *Repo) Paths() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ps []string
	for p := range r.files {
		ps = append(ps, p)
	}
	sort.Strings(ps)
	return ps
}

// Content returns a file at head.
func (r *Repo) Content(path string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.files[path]
	return c, ok
}

// Patch returns a unified-diff hunk adding the whole file (the PR adds these files).
func (r *Repo) Patch(path string) string {
	c, _ := r.Content(path)
	lines := strings.Split(strings.TrimSuffix(c, "\n"), "\n")
	var b strings.Builder
	fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", len(lines))
	for _, l := range lines {
		b.WriteString("+" + l + "\n")
	}
	return b.String()
}

// FullDiff returns a multi-file git diff (Bitbucket).
func (r *Repo) FullDiff() string {
	var b strings.Builder
	for _, p := range r.Paths() {
		fmt.Fprintf(&b, "diff --git a/%s b/%s\nnew file mode 100644\n--- /dev/null\n+++ b/%s\n%s", p, p, p, r.Patch(p))
	}
	return b.String()
}

// PushFix fixes the YAML bug (as a developer would) and returns the new head.
func (r *Repo) PushFix() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.files["app.py"] = strings.Replace(r.files["app.py"], "yaml.load(data)", "yaml.safe_load(data)", 1)
	r.head++
}

// Reset restores the vulnerable PR.
func (r *Repo) Reset() {
	fresh := newRepo()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.files, r.head = fresh.files, r.head+1
}
