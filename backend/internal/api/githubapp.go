package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/engine"
	"github.com/VITCS/super-couscous/backend/internal/github"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

// GitHubConfig enables the GitHub App pull-request integration.
type GitHubConfig struct {
	App           *github.App
	WebhookSecret string
	AppSlug       string // github.com/apps/<slug>
	WebURL        string // https://github.com (or GHES); used for install links
}

// WithGitHub attaches the GitHub App integration.
func (a *API) WithGitHub(c GitHubConfig) *API {
	if c.WebURL == "" {
		c.WebURL = "https://github.com"
	}
	a.gh = c
	return a
}

func (a *API) githubEnabled() bool { return a.gh.App != nil }

const (
	checkName       = "BugSentry"
	maxPRFiles      = 300
	maxFetchedFiles = 150
	installStateTTL = time.Hour
)

// ---------- install state: ties a GitHub install back to the org that started it ----------

func (a *API) installState(orgID string, now time.Time) string {
	payload := orgID + "|" + strconv.FormatInt(now.Add(installStateTTL).Unix(), 10)
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte("gh-install|" + payload))
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a *API) checkInstallState(state, orgID string, now time.Time) bool {
	p, sig, ok := strings.Cut(state, ".")
	if !ok {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte("gh-install|" + string(raw)))
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return false
	}
	org, exp, ok := strings.Cut(string(raw), "|")
	ts, _ := strconv.ParseInt(exp, 10, 64)
	return ok && org == orgID && now.Unix() < ts
}

// ---------- user-facing endpoints ----------

// GET /api/integrations/github
func (a *API) githubStatus(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	type instRow struct {
		ID       int64     `json:"id"`
		Account  string    `json:"account"`
		Repos    []string  `json:"repos"`
		LinkedBy string    `json:"linkedBy"`
		LinkedAt time.Time `json:"linkedAt"`
	}
	insts := []instRow{}
	scans := []store.PRScan{}
	a.st.Read(func(db *store.DB) {
		for _, i := range db.GitHubInstalls {
			if i.OrgID == u.OrgID {
				insts = append(insts, instRow{i.ID, i.Account, i.Repos, i.LinkedBy, i.LinkedAt})
			}
		}
		for j := len(db.PRScans) - 1; j >= 0 && len(scans) < 50; j-- {
			if db.PRScans[j].OrgID == u.OrgID {
				scans = append(scans, *db.PRScans[j])
			}
		}
	})
	writeJSON(w, 200, map[string]any{"configured": a.githubEnabled(), "appSlug": a.gh.AppSlug, "installations": insts, "prScans": scans, "canManage": canManage(u)})
}

// POST /api/integrations/github/install -> {url}
func (a *API) githubInstallURL(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireManager(w, r)
	if !ok {
		return
	}
	if !a.githubEnabled() || a.gh.AppSlug == "" {
		writeErr(w, 400, "The GitHub App isn't configured on this server. See docs/github-app-setup.md.")
		return
	}
	url := fmt.Sprintf("%s/apps/%s/installations/new?state=%s", strings.TrimRight(a.gh.WebURL, "/"), a.gh.AppSlug, a.installState(u.OrgID, time.Now()))
	writeJSON(w, 200, map[string]string{"url": url})
}

// POST /api/integrations/github/link {installationId, state}
// Called by the setup-URL callback after the user installs the app on GitHub.
func (a *API) githubLink(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireManager(w, r)
	if !ok {
		return
	}
	if !a.githubEnabled() {
		writeErr(w, 400, "The GitHub App isn't configured on this server.")
		return
	}
	var in struct {
		InstallationID int64  `json:"installationId"`
		State          string `json:"state"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	now := time.Now()
	if !a.checkInstallState(in.State, u.OrgID, now) {
		writeErr(w, 400, "This install link expired or was started by another team. Start again from the Integrations page.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	inst, err := a.gh.App.GetInstallation(ctx, in.InstallationID)
	if err != nil {
		log.Printf("github get installation %d: %v", in.InstallationID, err)
		writeErr(w, 400, "GitHub doesn't know this installation. Install the app again.")
		return
	}
	// Only claim installations created moments ago by this flow, so a guessed
	// installation id from another account can't be linked.
	var existingOrg string
	a.st.Read(func(db *store.DB) {
		for _, i := range db.GitHubInstalls {
			if i.ID == inst.ID {
				existingOrg = i.OrgID
			}
		}
	})
	if existingOrg != "" && existingOrg != u.OrgID {
		writeErr(w, 409, "This GitHub installation is already connected to another BugSentry team.")
		return
	}
	if existingOrg == "" && !inst.CreatedAt.IsZero() && now.Sub(inst.CreatedAt) > installStateTTL {
		writeErr(w, 409, "This installation is older than an hour. Uninstall the app on GitHub and install it again from the Integrations page.")
		return
	}
	var repos []string
	if c, err := a.gh.App.Installation(ctx, inst.ID); err == nil {
		repos, _ = c.Repos(ctx)
	}
	_ = a.st.Write(func(db *store.DB) error {
		var rec *store.GitHubInstallation
		for _, i := range db.GitHubInstalls {
			if i.ID == inst.ID {
				rec = i
			}
		}
		if rec == nil {
			rec = &store.GitHubInstallation{ID: inst.ID, CreatedAt: now}
			db.GitHubInstalls = append(db.GitHubInstalls, rec)
		}
		rec.Account, rec.AccountType, rec.OrgID, rec.LinkedBy, rec.LinkedAt = inst.Account.Login, inst.Account.Type, u.OrgID, u.Name, now
		if repos != nil {
			rec.Repos = repos
		}
		return nil
	})
	writeJSON(w, 200, map[string]any{"ok": true, "account": inst.Account.Login, "repos": repos})
}

// DELETE /api/integrations/github/installations/{id}
func (a *API) githubUnlink(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireManager(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	found := false
	_ = a.st.Write(func(db *store.DB) error {
		for _, i := range db.GitHubInstalls {
			if i.ID == id && i.OrgID == u.OrgID {
				i.OrgID, found = "", true
			}
		}
		return nil
	})
	if !found {
		writeErr(w, 404, "installation not found")
		return
	}
	w.WriteHeader(204)
}

// ---------- webhook ----------

type ghPayload struct {
	Action       string `json:"action"`
	Installation struct {
		ID      int64 `json:"id"`
		Account struct {
			Login string `json:"login"`
			Type  string `json:"type"`
		} `json:"account"`
	} `json:"installation"`
	Repositories []struct {
		FullName string `json:"full_name"`
	} `json:"repositories"`
	RepositoriesAdded []struct {
		FullName string `json:"full_name"`
	} `json:"repositories_added"`
	RepositoriesRemoved []struct {
		FullName string `json:"full_name"`
	} `json:"repositories_removed"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	PullRequest struct {
		Number  int    `json:"number"`
		Title   string `json:"title"`
		HTMLURL string `json:"html_url"`
		State   string `json:"state"`
		User    struct {
			Login string `json:"login"`
		} `json:"user"`
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	} `json:"pull_request"`
}

// POST /api/webhooks/github
func (a *API) githubWebhook(w http.ResponseWriter, r *http.Request) {
	if !a.githubEnabled() || a.gh.WebhookSecret == "" {
		writeErr(w, 503, "github integration not configured")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
	if err != nil {
		writeErr(w, 400, "could not read body")
		return
	}
	if err := github.VerifySignature(a.gh.WebhookSecret, body, r.Header.Get("X-Hub-Signature-256")); err != nil {
		writeErr(w, 401, "invalid signature")
		return
	}
	event := r.Header.Get("X-GitHub-Event")
	var p ghPayload
	if err := json.Unmarshal(body, &p); err != nil {
		writeErr(w, 400, "invalid payload")
		return
	}
	result := a.handleGitHubEvent(event, p)
	log.Printf("github webhook %s/%s installation=%d -> %s", event, p.Action, p.Installation.ID, result)
	writeJSON(w, http.StatusAccepted, map[string]string{"result": result})
}

func (a *API) handleGitHubEvent(event string, p ghPayload) string {
	now := time.Now()
	switch event {
	case "ping":
		return "pong"
	case "installation", "installation_repositories":
		res := "ok"
		_ = a.st.Write(func(db *store.DB) error {
			var rec *store.GitHubInstallation
			for _, i := range db.GitHubInstalls {
				if i.ID == p.Installation.ID {
					rec = i
				}
			}
			if event == "installation" && p.Action == "deleted" {
				var keep []*store.GitHubInstallation
				for _, i := range db.GitHubInstalls {
					if i.ID != p.Installation.ID {
						keep = append(keep, i)
					}
				}
				db.GitHubInstalls = keep
				res = "installation removed"
				return nil
			}
			if rec == nil {
				rec = &store.GitHubInstallation{ID: p.Installation.ID, CreatedAt: now}
				db.GitHubInstalls = append(db.GitHubInstalls, rec)
			}
			if p.Installation.Account.Login != "" {
				rec.Account, rec.AccountType = p.Installation.Account.Login, p.Installation.Account.Type
			}
			set := map[string]bool{}
			for _, x := range rec.Repos {
				set[x] = true
			}
			for _, x := range p.Repositories {
				set[x.FullName] = true
			}
			for _, x := range p.RepositoriesAdded {
				set[x.FullName] = true
			}
			for _, x := range p.RepositoriesRemoved {
				delete(set, x.FullName)
			}
			rec.Repos = rec.Repos[:0]
			for x := range set {
				rec.Repos = append(rec.Repos, x)
			}
			sort.Strings(rec.Repos)
			res = "installation " + p.Action
			return nil
		})
		return res
	case "pull_request":
		switch p.Action {
		case "opened", "synchronize", "reopened", "ready_for_review":
		default:
			return "ignored action"
		}
		if p.PullRequest.State == "closed" {
			return "pull request closed"
		}
		var orgID string
		a.st.Read(func(db *store.DB) {
			for _, i := range db.GitHubInstalls {
				if i.ID == p.Installation.ID {
					orgID = i.OrgID
				}
			}
		})
		if orgID == "" {
			return "installation not linked to a BugSentry team"
		}
		scan := &store.PRScan{ID: store.NewID("prs"), OrgID: orgID, InstallationID: p.Installation.ID, Repo: p.Repository.FullName,
			Number: p.PullRequest.Number, Title: p.PullRequest.Title, Author: p.PullRequest.User.Login, URL: p.PullRequest.HTMLURL,
			HeadSHA: p.PullRequest.Head.SHA, Status: "running", Items: []store.PRFinding{}, CreatedAt: now}
		_ = a.st.Write(func(db *store.DB) error {
			db.PRScans = append(db.PRScans, scan)
			if len(db.PRScans) > 2000 {
				db.PRScans = db.PRScans[len(db.PRScans)-2000:]
			}
			return nil
		})
		cp := *scan
		a.bg.Add(1)
		go func() {
			defer a.bg.Done()
			a.runPRScan(cp)
		}()
		return "scan started " + scan.ID
	}
	return "ignored event"
}

// ---------- the PR scan ----------

func (a *API) finishPRScan(id string, fn func(s *store.PRScan)) {
	_ = a.st.Write(func(db *store.DB) error {
		for _, s := range db.PRScans {
			if s.ID == id {
				fn(s)
				s.CompletedAt = time.Now()
			}
		}
		return nil
	})
}

func levelFor(mode string) string {
	switch mode {
	case "block":
		return "failure"
	case "comment":
		return "warning"
	}
	return "notice"
}

func marker(fp string) string { return "<!-- bugsentry:" + fp + " -->" }

// suggestion builds a GitHub suggested-change block for single-line fixes.
func suggestion(content string, f engine.RawFinding) string {
	if f.Fix == nil || f.Line != f.EndLine {
		return ""
	}
	lines := strings.Split(content, "\n")
	if f.Line < 1 || f.Line > len(lines) {
		return ""
	}
	orig := lines[f.Line-1]
	if !strings.Contains(orig, f.Fix.Original) {
		return ""
	}
	return "```suggestion\n" + strings.Replace(orig, f.Fix.Original, f.Fix.Replacement, 1) + "\n```"
}

func (a *API) runPRScan(s store.PRScan) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	repo, err := github.ParseRepo(s.Repo)
	fail := func(stage string, err error) {
		log.Printf("github pr scan %s %s#%d %s: %v", s.ID, s.Repo, s.Number, stage, err)
		a.finishPRScan(s.ID, func(x *store.PRScan) { x.Status, x.Error = "failed", stage+": "+err.Error() })
	}
	if err != nil {
		fail("repo", err)
		return
	}
	gh, err := a.gh.App.Installation(ctx, s.InstallationID)
	if err != nil {
		fail("token", err)
		return
	}
	checkID, err := gh.CreateCheckRun(ctx, repo, checkName, s.HeadSHA, a.appBase()+"/integrations")
	if err != nil {
		fail("create check", err)
		return
	}
	complete := func(conclusion, title, summary string, anns []github.Annotation) {
		if err := gh.CompleteCheckRun(ctx, repo, checkID, conclusion, title, summary, anns); err != nil {
			log.Printf("github complete check %s: %v", s.ID, err)
		}
	}

	// plan limits: a PR scan counts as a scan
	if err := a.st.Write(func(db *store.DB) error { return checkLimit(db, s.OrgID, "scan") }); err != nil {
		complete("neutral", "Scan limit reached", err.Error(), nil)
		a.finishPRScan(s.ID, func(x *store.PRScan) { x.Status, x.Conclusion, x.Error = "skipped", "neutral", err.Error() })
		return
	}

	prFiles, err := gh.PullFiles(ctx, repo, s.Number, maxPRFiles)
	if err != nil {
		complete("neutral", "BugSentry couldn't read this pull request", err.Error(), nil)
		fail("list files", err)
		return
	}
	var files []engine.File
	added := map[string]map[int]bool{}
	for _, pf := range prFiles {
		if pf.Status == "removed" || engine.Skip(pf.Filename) || len(files) >= maxFetchedFiles {
			continue
		}
		content, err := gh.FileContent(ctx, repo, pf.Filename, s.HeadSHA)
		if err != nil || len(content) > 1<<20 || strings.ContainsRune(content, 0) {
			continue
		}
		files = append(files, engine.File{Path: pf.Filename, Content: content})
		added[pf.Filename] = github.AddedLines(pf.Patch)
	}

	var rules []*engine.Compiled
	ignored := map[string]bool{}
	var memories []*store.Memory
	a.st.Read(func(db *store.DB) {
		rules = compileEnabled(db, s.OrgID)
		for _, f := range db.Findings {
			if f.OrgID == s.OrgID && (f.Status == "ignored" || f.Status == "provisionally_ignored") {
				ignored[f.Fingerprint] = true
			}
		}
		for _, m := range db.Memories {
			if m.OrgID == s.OrgID {
				cp := *m
				memories = append(memories, &cp)
			}
		}
	})
	res := engine.Scan(files, rules)
	content := map[string]string{}
	for _, f := range files {
		content[f.Path] = f.Content
	}

	type hit struct {
		f    engine.RawFinding
		mode string
	}
	var hits []hit
	var memHits []string
	a.st.Read(func(db *store.DB) {
	next:
		for _, f := range res.Findings {
			lines := added[f.Path]
			onChanged := false
			for l := f.Line; l <= max(f.Line, f.EndLine); l++ {
				if lines[l] {
					onChanged = true
				}
			}
			if !onChanged || ignored[f.Fingerprint] {
				continue
			}
			for _, m := range memories {
				if memoryMatches(m, f) {
					memHits = append(memHits, m.ID)
					continue next
				}
			}
			hits = append(hits, hit{f, modeFor(db, s.OrgID, f.RuleID, f.Severity)})
		}
	})
	sort.SliceStable(hits, func(i, j int) bool {
		return engine.SeverityRank(hits[i].f.Severity) < engine.SeverityRank(hits[j].f.Severity)
	})

	// check run
	var anns []github.Annotation
	items := []store.PRFinding{}
	blocking := 0
	for _, h := range hits {
		if h.mode == "block" {
			blocking++
		}
		anns = append(anns, github.Annotation{Path: h.f.Path, StartLine: h.f.Line, EndLine: max(h.f.Line, h.f.EndLine),
			AnnotationLevel: levelFor(h.mode), Title: fmt.Sprintf("[%s] %s", h.f.Severity, h.f.Title), Message: h.f.Message + "\n\nRule: " + h.f.RuleID})
		items = append(items, store.PRFinding{RuleID: h.f.RuleID, Title: h.f.Title, Severity: h.f.Severity, Product: h.f.Product,
			Path: h.f.Path, Line: h.f.Line, Mode: h.mode, HasFix: h.f.Fix != nil})
	}
	conclusion, title := "success", "No new security issues"
	switch {
	case blocking > 0:
		conclusion, title = "failure", fmt.Sprintf("%d blocking issue(s) found", blocking)
	case len(hits) > 0:
		title = fmt.Sprintf("%d issue(s) found, none blocking", len(hits))
	}
	var sum strings.Builder
	fmt.Fprintf(&sum, "BugSentry scanned **%d changed file(s)** with %d rules and reported issues on lines added in this pull request.\n\n", len(files), len(rules))
	if len(hits) > 0 {
		sum.WriteString("| Severity | Issue | Location | Policy |\n|---|---|---|---|\n")
		for _, h := range hits {
			fmt.Fprintf(&sum, "| %s | %s | `%s:%d` | %s |\n", h.f.Severity, h.f.Title, h.f.Path, h.f.Line, h.mode)
		}
	}
	if len(memHits) > 0 {
		fmt.Fprintf(&sum, "\n%d finding(s) were skipped by your team's triage memories.\n", len(memHits))
	}
	complete(conclusion, title, sum.String(), anns)

	// review comments for "comment" and "block" policies, without duplicates
	existing, err := gh.ExistingComments(ctx, repo, s.Number)
	if err != nil {
		log.Printf("github list comments %s: %v", s.ID, err)
	}
	var comments []github.ReviewComment
	for _, h := range hits {
		if h.mode != "comment" && h.mode != "block" {
			continue
		}
		m := marker(h.f.Fingerprint)
		dup := false
		for _, b := range existing {
			if strings.Contains(b, m) {
				dup = true
			}
		}
		if dup {
			continue
		}
		body := fmt.Sprintf("**%s · %s** (`%s`)\n\n%s", strings.ToUpper(h.f.Severity[:1])+h.f.Severity[1:], h.f.Title, h.f.RuleID, h.f.Message)
		if h.f.CWE != "" {
			body += " " + h.f.CWE + "."
		}
		if sg := suggestion(content[h.f.Path], h.f); sg != "" {
			body += "\n\nSuggested fix:\n" + sg
		}
		if h.mode == "block" {
			body += "\n\n_This rule blocks merging until fixed or triaged in BugSentry._"
		}
		comments = append(comments, github.ReviewComment{Path: h.f.Path, Line: h.f.Line, Side: "RIGHT", Body: body + "\n\n" + m})
	}
	posted := 0
	if len(comments) > 0 {
		reviewBody := fmt.Sprintf("BugSentry found %d issue(s) on lines changed in this pull request.", len(comments))
		if err := gh.CreateReview(ctx, repo, s.Number, s.HeadSHA, reviewBody, comments); err != nil {
			log.Printf("github create review %s: %v", s.ID, err)
		} else {
			posted = len(comments)
		}
	}

	_ = a.st.Write(func(db *store.DB) error {
		recordUsage(db, store.UsageEvent{OrgID: s.OrgID, Kind: "scan", Trigger: "github_pr", Files: res.Stats.Files, Lines: res.Stats.Lines})
		for _, id := range memHits {
			for _, m := range db.Memories {
				if m.ID == id {
					m.Hits++
				}
			}
		}
		return nil
	})
	a.finishPRScan(s.ID, func(x *store.PRScan) {
		x.Status, x.Conclusion, x.FilesScanned, x.Comments, x.Blocking, x.Items = "completed", conclusion, len(files), posted, blocking, items
	})
}
