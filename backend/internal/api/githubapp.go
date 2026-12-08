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

	"github.com/VITCS/super-couscous/backend/internal/github"
	"github.com/VITCS/super-couscous/backend/internal/scm"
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
	Sender struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"sender"`
	Comment struct {
		ID                int64  `json:"id"`
		Body              string `json:"body"`
		InReplyToID       int64  `json:"in_reply_to_id"`
		AuthorAssociation string `json:"author_association"`
		HTMLURL           string `json:"html_url"`
		User              struct {
			Login string `json:"login"`
			Type  string `json:"type"`
		} `json:"user"`
	} `json:"comment"`
	Thread struct {
		NodeID   string `json:"node_id"`
		Comments []struct {
			ID   int64  `json:"id"`
			Body string `json:"body"`
		} `json:"comments"`
	} `json:"thread"`
	Issue struct {
		Number      int `json:"number"`
		PullRequest *struct {
			URL string `json:"url"`
		} `json:"pull_request"`
	} `json:"issue"`
	CheckRun    ghCheck `json:"check_run"`
	CheckSuite  ghCheck `json:"check_suite"`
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

type ghCheck struct {
	HeadSHA string `json:"head_sha"`
	App     struct {
		ID int64 `json:"id"`
	} `json:"app"`
	PullRequests []struct {
		Number int `json:"number"`
	} `json:"pull_requests"`
}

func (c ghCheck) numbers() []int {
	var out []int
	for _, p := range c.PullRequests {
		out = append(out, p.Number)
	}
	return out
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
		if a.reviewMode(orgID) == reviewOnDemand {
			return "on-demand mode: comment /bugsentry review to request a review"
		}
		scan := a.newPRScan(store.PRScan{Provider: "github", OrgID: orgID, InstallationID: p.Installation.ID, Repo: p.Repository.FullName,
			Number: p.PullRequest.Number, Title: p.PullRequest.Title, Author: p.PullRequest.User.Login, URL: p.PullRequest.HTMLURL,
			HeadSHA: p.PullRequest.Head.SHA, Trigger: triggerAuto})
		prov, err := a.githubProvider(p.Installation.ID, p.Repository.FullName, p.PullRequest.Number, p.PullRequest.Head.SHA)
		if err != nil {
			a.finishPRScan(scan.ID, func(x *store.PRScan) { x.Status, x.Error = "failed", err.Error() })
			return "scan failed: " + err.Error()
		}
		a.startReview(prov, scan)
		return "scan started " + scan.ID

	case "issue_comment":
		// "/bugsentry review" on the pull request's conversation
		if !scm.IsReviewRequest(p.Comment.Body) {
			return "no command"
		}
		return a.githubReviewCommand(p)

	case "check_run":
		return a.githubRerun(p, p.CheckRun.numbers(), p.CheckRun.App.ID)

	case "check_suite":
		return a.githubRerun(p, p.CheckSuite.numbers(), p.CheckSuite.App.ID)

	case "pull_request_review_comment":
		// "/bugsentry ignore …" replies to a BugSentry comment
		if p.Action != "created" || p.Comment.InReplyToID == 0 || p.Comment.User.Type == "Bot" {
			return "ignored comment"
		}
		cmd, ok := scm.ParseCommand(p.Comment.Body)
		if !ok {
			return "no command"
		}
		orgID := a.orgForInstallation(p.Installation.ID)
		if orgID == "" {
			return "installation not linked to a BugSentry team"
		}
		prov, err := a.githubProvider(p.Installation.ID, p.Repository.FullName, p.PullRequest.Number, p.PullRequest.Head.SHA)
		if err != nil {
			return "error: " + err.Error()
		}
		switch p.Comment.AuthorAssociation {
		case "OWNER", "MEMBER", "COLLABORATOR":
		default:
			_ = prov.replyTo(p.Comment.InReplyToID, "Only repository members can triage BugSentry findings.")
			return "commenter not a member"
		}
		a.bg.Add(1)
		go func() {
			defer a.bg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			parent, err := prov.gh.GetComment(ctx, prov.repo, p.Comment.InReplyToID)
			fp := scm.FingerprintOf(parent)
			if err != nil || fp == "" {
				return
			}
			reply := a.applyCommand(orgID, "github", fp, cmd, p.Comment.User.Login, p.Comment.HTMLURL)
			_ = prov.replyTo(p.Comment.InReplyToID, reply)
			if cmd.Action != "reopen" {
				if threads, err := prov.Threads(ctx); err == nil {
					for _, t := range threads {
						if t.Fingerprint == fp && !t.Resolved {
							_ = prov.Resolve(ctx, t)
						}
					}
				}
			}
		}()
		return "command " + cmd.Action

	case "pull_request_review_thread":
		// someone resolved / unresolved a BugSentry thread on GitHub
		if p.Sender.Type == "Bot" || len(p.Thread.Comments) == 0 {
			return "ignored thread event"
		}
		fp := scm.FingerprintOf(p.Thread.Comments[0].Body)
		orgID := a.orgForInstallation(p.Installation.ID)
		if fp == "" || orgID == "" {
			return "not a BugSentry thread"
		}
		prov, err := a.githubProvider(p.Installation.ID, p.Repository.FullName, p.PullRequest.Number, p.PullRequest.Head.SHA)
		if err != nil {
			return "error: " + err.Error()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if !prov.gh.CanWrite(ctx, prov.repo, p.Sender.Login) {
			return "sender lacks write access"
		}
		changed := false
		_ = a.st.Write(func(db *store.DB) error {
			switch p.Action {
			case "resolved":
				changed = addSuppression(db, store.Suppression{OrgID: orgID, Fingerprint: fp, Reason: "thread resolved", Source: "github", By: p.Sender.Login, Link: p.PullRequest.HTMLURL})
			case "unresolved":
				changed = removeSuppression(db, orgID, fp)
			}
			return nil
		})
		if changed {
			return "triage updated (" + p.Action + ")"
		}
		return "no change"
	}
	return "ignored event"
}

func (a *API) orgForInstallation(id int64) string {
	var orgID string
	a.st.Read(func(db *store.DB) {
		for _, i := range db.GitHubInstalls {
			if i.ID == id {
				orgID = i.OrgID
			}
		}
	})
	return orgID
}

// ---------- GitHub provider for the shared review engine ----------

type githubProvider struct {
	a       *API
	gh      *github.Inst
	repo    github.Repo
	number  int
	sha     string
	checkID int64
	bot     string
}

func (a *API) githubProvider(installationID int64, repoFull string, number int, sha string) (*githubProvider, error) {
	repo, err := github.ParseRepo(repoFull)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	gh, err := a.gh.App.Installation(ctx, installationID)
	if err != nil {
		return nil, err
	}
	return &githubProvider{a: a, gh: gh, repo: repo, number: number, sha: sha, bot: a.gh.AppSlug + "[bot]"}, nil
}

func (g *githubProvider) Name() string { return "github" }

func (g *githubProvider) ChangedFiles(ctx context.Context) ([]scm.ChangedFile, error) {
	files, err := g.gh.PullFiles(ctx, g.repo, g.number, maxPRFiles)
	if err != nil {
		return nil, err
	}
	out := make([]scm.ChangedFile, 0, len(files))
	for _, f := range files {
		out = append(out, scm.ChangedFile{Path: f.Filename, Patch: f.Patch, Removed: f.Status == "removed"})
	}
	return out, nil
}

func (g *githubProvider) FileContent(ctx context.Context, path string) (string, error) {
	return g.gh.FileContent(ctx, g.repo, path, g.sha)
}

func (g *githubProvider) StartStatus(ctx context.Context) error {
	id, err := g.gh.CreateCheckRun(ctx, g.repo, checkName, g.sha, g.a.appBase()+"/integrations")
	g.checkID = id
	return err
}

func (g *githubProvider) FinishStatus(ctx context.Context, conclusion, title, summary string, anns []scm.Annotation) error {
	out := make([]github.Annotation, 0, len(anns))
	for _, a := range anns {
		out = append(out, github.Annotation{Path: a.Path, StartLine: a.StartLine, EndLine: a.EndLine, AnnotationLevel: a.Level, Title: a.Title, Message: a.Message})
	}
	return g.gh.CompleteCheckRun(ctx, g.repo, g.checkID, conclusion, title, summary, out)
}

func (g *githubProvider) Threads(ctx context.Context) ([]scm.Thread, error) {
	ts, err := g.gh.ReviewThreads(ctx, g.repo, g.number)
	if err != nil {
		// fall back to REST comments: dedupe still works, resolution info is unknown
		bodies, err2 := g.gh.ExistingComments(ctx, g.repo, g.number)
		if err2 != nil {
			return nil, err
		}
		var out []scm.Thread
		for _, b := range bodies {
			if fp := scm.FingerprintOf(b); fp != "" {
				out = append(out, scm.Thread{Fingerprint: fp})
			}
		}
		return out, nil
	}
	var out []scm.Thread
	trusted := map[string]bool{}
	for _, t := range ts {
		fp := scm.FingerprintOf(t.Body)
		if fp == "" {
			continue
		}
		human := t.Resolved && t.ResolvedBy != "" && t.ResolvedBy != g.bot
		if human {
			// only people with write access can dismiss findings
			ok, seen := trusted[t.ResolvedBy]
			if !seen {
				ok = g.gh.CanWrite(ctx, g.repo, t.ResolvedBy)
				trusted[t.ResolvedBy] = ok
			}
			human = ok
		}
		out = append(out, scm.Thread{ID: t.ID, CommentID: strconv.FormatInt(t.CommentID, 10), Fingerprint: fp, Resolved: t.Resolved,
			ResolvedBy: t.ResolvedBy, ResolvedByHuman: human, ResolvedByBot: t.Resolved && t.ResolvedBy == g.bot})
	}
	return out, nil
}

func (g *githubProvider) PostComments(ctx context.Context, summary string, comments []scm.Comment) error {
	out := make([]github.ReviewComment, 0, len(comments))
	for _, c := range comments {
		out = append(out, github.ReviewComment{Path: c.Path, Line: c.Line, Side: "RIGHT", Body: c.Body})
	}
	return g.gh.CreateReview(ctx, g.repo, g.number, g.sha, summary, out)
}

func (g *githubProvider) Reply(ctx context.Context, t scm.Thread, body string) error {
	id, err := strconv.ParseInt(t.CommentID, 10, 64)
	if err != nil || id == 0 {
		return nil
	}
	return g.gh.ReplyToComment(ctx, g.repo, g.number, id, body)
}

func (g *githubProvider) Resolve(ctx context.Context, t scm.Thread) error {
	if t.ID == "" {
		return fmt.Errorf("thread id unknown")
	}
	return g.gh.ResolveThread(ctx, t.ID)
}

func (g *githubProvider) replyTo(commentID int64, body string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return g.gh.ReplyToComment(ctx, g.repo, g.number, commentID, body)
}
