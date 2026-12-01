package api

import (
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/engine"
	"github.com/VITCS/super-couscous/backend/internal/report"
	"github.com/VITCS/super-couscous/backend/internal/scm"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

// Version is the server version reported in SARIF output; cmd/server sets it.
var Version = "dev"

const (
	maxChangeFiles   = 500
	maxChangeFileLen = 1 << 20
)

// changeFile is a changed file's new content, plus its diff hunks when the
// caller doesn't send one combined diff.
type changeFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Patch   string `json:"patch,omitempty"`
}

type changeRequest struct {
	// Where the change comes from; all optional, shown in the scan history.
	Source  string `json:"source"` // e.g. jenkins, azure-devops, gitea, circleci
	Repo    string `json:"repo"`
	Number  int    `json:"number"` // pull/merge request number, 0 for a branch or commit
	Title   string `json:"title"`
	Author  string `json:"author"`
	URL     string `json:"url"`
	Ref     string `json:"ref"`
	HeadSHA string `json:"headSha"`

	// The change: a unified diff (`git diff base...head`) and/or per-file
	// patches, plus the new content of each changed file. A file with
	// content but no diff counts as entirely new.
	Diff  string       `json:"diff"`
	Files []changeFile `json:"files"`
}

type skippedFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type changeResponse struct {
	ID           string        `json:"id"`
	Conclusion   string        `json:"conclusion"` // success | failure
	Title        string        `json:"title"`
	Summary      string        `json:"summary"` // Markdown, ready to post as a PR comment
	FilesScanned int           `json:"filesScanned"`
	Rules        int           `json:"rules"`
	Blocking     int           `json:"blocking"`
	Excluded     int           `json:"excluded"` // on changed lines but triaged away
	Findings     []report.Item `json:"findings"`
	Skipped      []skippedFile `json:"skipped"`
}

// cleanChangePath normalizes a repository-relative path, or returns "".
func cleanChangePath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, `\`, "/"))
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) {
		return ""
	}
	p = path.Clean(p)
	if p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return ""
	}
	return p
}

// POST /api/changes/scan[?format=json|sarif|markdown]
//
// A provider-neutral pull-request check: any CI system or git host sends the
// diff and the changed files' new content, and gets back the same verdict a
// connected GitHub/GitLab/Bitbucket repository gets. It reads nothing from
// the code host and writes nothing back, so it works with any git server.
func (a *API) scanChanges(w http.ResponseWriter, r *http.Request) {
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "sarif" && format != "markdown" {
		writeErr(w, 400, "format must be json, sarif or markdown")
		return
	}
	var in changeRequest
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if len(in.Files) == 0 {
		writeErr(w, 400, "send the new content of the changed files in files[]")
		return
	}
	if len(in.Files) > maxChangeFiles {
		writeErr(w, 400, fmt.Sprintf("at most %d files per change", maxChangeFiles))
		return
	}
	u := userFrom(r)
	if err := a.st.Write(func(db *store.DB) error {
		if err := checkLimit(db, u.OrgID, "cli"); err != nil {
			return err
		}
		return checkLimit(db, u.OrgID, "scan")
	}); err != nil {
		writeLimitOr500(w, err)
		return
	}

	patches := map[string]string{}
	removed := map[string]bool{}
	for _, cf := range scm.SplitUnifiedDiff(in.Diff) {
		if p := cleanChangePath(cf.Path); p != "" {
			patches[p] += cf.Patch
			removed[p] = removed[p] || cf.Removed
		}
	}
	var files []engine.File
	added := map[string]map[int]bool{}
	skipped := []skippedFile{}
	for _, f := range in.Files {
		p := cleanChangePath(f.Path)
		switch {
		case p == "":
			skipped = append(skipped, skippedFile{f.Path, "invalid path"})
			continue
		case added[p] != nil:
			skipped = append(skipped, skippedFile{p, "listed twice"})
			continue
		case removed[p]:
			skipped = append(skipped, skippedFile{p, "deleted by the change"})
			continue
		case engine.Skip(p):
			skipped = append(skipped, skippedFile{p, "vendored, generated or binary path"})
			continue
		case len(f.Content) > maxChangeFileLen:
			skipped = append(skipped, skippedFile{p, "larger than 1 MB"})
			continue
		case strings.ContainsRune(f.Content, 0):
			skipped = append(skipped, skippedFile{p, "binary content"})
			continue
		}
		patch := f.Patch
		if patch == "" {
			patch = patches[p]
		}
		lines := map[int]bool{}
		if patch != "" {
			lines = scm.AddedLines(patch)
		} else if _, inDiff := patches[p]; !inDiff {
			// no diff for this file: treat it as new
			for i := 1; i <= strings.Count(f.Content, "\n")+1; i++ {
				lines[i] = true
			}
		}
		if len(lines) == 0 {
			skipped = append(skipped, skippedFile{p, "no added lines"})
			continue
		}
		files = append(files, engine.File{Path: p, Content: f.Content})
		added[p] = lines
	}

	ca := a.analyzeChange(u.OrgID, files, added)
	conclusion, title, blocking := report.Verdict(ca.Items)
	summary := report.Markdown(len(files), ca.Rules, ca.Items, len(ca.Excluded))

	source := strings.TrimSpace(in.Source)
	if len(source) > 40 {
		source = source[:40]
	}
	trunc := func(s string, n int) string {
		s = strings.TrimSpace(s)
		if len(s) > n {
			return s[:n]
		}
		return s
	}
	link := trunc(in.URL, 500)
	if !strings.HasPrefix(link, "https://") && !strings.HasPrefix(link, "http://") {
		link = "" // only web links are shown as links in the UI
	}
	items := []store.PRFinding{}
	for _, it := range ca.Items {
		items = append(items, store.PRFinding{RuleID: it.RuleID, Title: it.Title, Severity: it.Severity, Product: it.Product,
			Path: it.Path, Line: it.Line, Mode: it.Mode, HasFix: it.Fix != nil, Fingerprint: it.Fingerprint})
	}
	now := time.Now()
	rec := store.PRScan{
		ID: store.NewID("prs"), Provider: "api", Source: source, OrgID: u.OrgID,
		Repo: trunc(in.Repo, 200), Number: max(0, in.Number), Title: trunc(in.Title, 300), Author: trunc(in.Author, 100),
		URL: link, Ref: trunc(in.Ref, 200), HeadSHA: trunc(in.HeadSHA, 64),
		Status: "completed", Conclusion: conclusion, FilesScanned: len(files), Blocking: blocking, Items: items,
		CreatedAt: now, CompletedAt: now,
	}
	_ = a.st.Write(func(db *store.DB) error {
		db.PRScans = append(db.PRScans, &rec)
		if len(db.PRScans) > 2000 {
			db.PRScans = db.PRScans[len(db.PRScans)-2000:]
		}
		recordUsage(db, store.UsageEvent{OrgID: u.OrgID, Kind: "scan", Trigger: "api_change", Files: ca.Stats.Files, Lines: ca.Stats.Lines, At: now})
		for _, id := range ca.MemoryHits {
			for _, m := range db.Memories {
				if m.ID == id {
					m.Hits++
				}
			}
		}
		return nil
	})

	w.Header().Set("X-BugSentry-Conclusion", conclusion)
	w.Header().Set("X-BugSentry-Scan", rec.ID)
	switch format {
	case "sarif":
		w.Header().Set("Content-Type", "application/sarif+json")
		writeJSONBody(w, report.ToSARIF(Version, ca.Items))
	case "markdown":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = w.Write([]byte("### BugSentry: " + title + "\n\n" + summary))
	default:
		writeJSON(w, 200, changeResponse{ID: rec.ID, Conclusion: conclusion, Title: title, Summary: summary, FilesScanned: len(files),
			Rules: ca.Rules, Blocking: blocking, Excluded: len(ca.Excluded), Findings: ca.Items, Skipped: skipped})
	}
}
