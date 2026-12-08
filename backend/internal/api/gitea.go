package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/gitea"
	"github.com/VITCS/super-couscous/backend/internal/scm"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

// Gitea and Forgejo (self-hosted, or Codeberg): REST v1, connected per
// repository with an access token. Gitea's API can't reply inside a review
// thread or resolve one, so BugSentry posts its follow-ups on the
// conversation, marked so it won't repeat them.

const provGitea = "gitea"

func (a *API) giteaClient(c *store.SCMConnection) (*gitea.Client, error) {
	tok, err := a.open(c.TokenEnc)
	if err != nil {
		return nil, err
	}
	owner, repo, _ := strings.Cut(c.Repo, "/")
	return &gitea.Client{BaseURL: c.BaseURL, Token: tok, Owner: owner, Repo: repo, HTTP: a.scmHTTP()}, nil
}

// connectGitea validates the server, token and repository and fills conn.
func (a *API) connectGitea(ctx context.Context, conn *store.SCMConnection, baseURL, repo, token string) (int, string) {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://codeberg.org"
	}
	base, err := a.scmc.Net.ValidateBaseURL(baseURL)
	if err != nil {
		return 400, err.Error()
	}
	owner, name, _ := strings.Cut(repo, "/")
	c := &gitea.Client{BaseURL: base, Token: token, Owner: owner, Repo: name, HTTP: a.scmHTTP()}
	info, err := c.GetRepo(ctx)
	if err != nil {
		return 400, a.hostError("Gitea rejected the token or repository: ", err)
	}
	bot, err := c.CurrentUser(ctx)
	if err != nil {
		return 400, "Couldn't read the token's user: " + err.Error()
	}
	conn.BaseURL, conn.Repo, conn.RepoID, conn.WebURL, conn.Private = base, info.FullName, strconv.FormatInt(info.ID, 10), info.HTMLURL, info.Private
	conn.BotID, conn.BotName = strconv.FormatInt(bot.ID, 10), bot.Login
	return 0, ""
}

// ---------- review provider ----------

var giteaDoneRe = regexp.MustCompile(`<!-- bugsentry-done:(\d+) -->`)

type giteaProvider struct {
	a     *API
	c     *gitea.Client
	conn  *store.SCMConnection
	n     int
	sha   string
	paths map[string]string // thread id -> file, for follow-up notes
}

func (a *API) newGiteaProvider(conn *store.SCMConnection, n int, sha string) (*giteaProvider, error) {
	c, err := a.giteaClient(conn)
	if err != nil {
		return nil, err
	}
	return &giteaProvider{a: a, c: c, conn: conn, n: n, sha: sha, paths: map[string]string{}}, nil
}

func (g *giteaProvider) Name() string { return provGitea }

func (g *giteaProvider) ChangedFiles(ctx context.Context) ([]scm.ChangedFile, error) {
	diff, err := g.c.Diff(ctx, g.n)
	if err != nil {
		return nil, err
	}
	files := scm.SplitUnifiedDiff(diff)
	if len(files) > maxPRFiles {
		files = files[:maxPRFiles]
	}
	return files, nil
}

func (g *giteaProvider) FileContent(ctx context.Context, path string) (string, error) {
	return g.c.Raw(ctx, g.sha, path)
}

func (g *giteaProvider) StartStatus(ctx context.Context) error {
	return g.c.SetStatus(ctx, g.sha, "pending", checkName, "Scanning changed files…", g.a.appBase()+"/integrations")
}

func (g *giteaProvider) FinishStatus(ctx context.Context, conclusion, title, _ string, _ []scm.Annotation) error {
	state := "success"
	if conclusion == "failure" {
		state = "failure"
	}
	return g.c.SetStatus(ctx, g.sha, state, checkName, title, g.a.appBase()+"/integrations")
}

func (g *giteaProvider) Threads(ctx context.Context) ([]scm.Thread, error) {
	cs, err := g.c.ReviewComments(ctx, g.n)
	if err != nil {
		return nil, err
	}
	done := map[string]bool{}
	if notes, err := g.c.IssueComments(ctx, g.n); err == nil {
		for _, n := range notes {
			if strings.EqualFold(n.User.Login, g.conn.BotName) {
				for _, m := range giteaDoneRe.FindAllStringSubmatch(n.Body, -1) {
					done[m[1]] = true
				}
			}
		}
	}
	canWrite := map[string]bool{}
	var out []scm.Thread
	for _, c := range cs {
		fp := scm.FingerprintOf(c.Body)
		if fp == "" || (g.conn.BotName != "" && !strings.EqualFold(c.User.Login, g.conn.BotName)) {
			continue
		}
		id := strconv.FormatInt(c.ID, 10)
		g.paths[id] = c.Path
		t := scm.Thread{ID: id, CommentID: id, Fingerprint: fp}
		switch {
		case c.Resolver != nil && !strings.EqualFold(c.Resolver.Login, g.conn.BotName):
			login := c.Resolver.Login
			if _, ok := canWrite[login]; !ok {
				canWrite[login] = g.c.CanWrite(ctx, login)
			}
			t.Resolved, t.ResolvedBy, t.ResolvedByHuman = true, login, canWrite[login]
		case done[id]:
			t.Resolved, t.ResolvedByBot = true, true // BugSentry already followed up
		}
		out = append(out, t)
	}
	return out, nil
}

func (g *giteaProvider) PostComments(ctx context.Context, summary string, comments []scm.Comment) error {
	rc := make([]gitea.ReviewComment, 0, len(comments))
	for _, c := range comments {
		rc = append(rc, gitea.ReviewComment{Path: c.Path, Body: c.Body, NewPosition: c.Line})
	}
	return g.c.CreateReview(ctx, g.n, g.sha, summary, rc)
}

// Reply posts on the conversation (Gitea can't reply inside a review thread).
func (g *giteaProvider) Reply(ctx context.Context, t scm.Thread, body string) error {
	where := ""
	if p := g.paths[t.ID]; p != "" {
		where = fmt.Sprintf("`%s`: ", p)
	}
	return g.c.CreateIssueComment(ctx, g.n, where+body+"\n\n<!-- bugsentry-done:"+t.ID+" -->")
}

// Resolve is a no-op: Gitea's API can't resolve review threads. The marker in
// Reply records that BugSentry already followed up.
func (g *giteaProvider) Resolve(context.Context, scm.Thread) error { return nil }

// ---------- webhook ----------

type giteaPayload struct {
	Action            string            `json:"action"`
	Number            int               `json:"number"`
	PullRequest       gitea.PullRequest `json:"pull_request"`
	RequestedReviewer *gitea.User       `json:"requested_reviewer"`
	Sender            gitea.User        `json:"sender"`
	IsPull            bool              `json:"is_pull"`
	Issue             struct {
		Number      int  `json:"number"`
		PullRequest *any `json:"pull_request"`
	} `json:"issue"`
	Comment struct {
		ID   int64      `json:"id"`
		Body string     `json:"body"`
		User gitea.User `json:"user"`
	} `json:"comment"`
}

// POST /api/webhooks/gitea/{id}
func (a *API) giteaWebhook(w http.ResponseWriter, r *http.Request) {
	conn := a.connByID(r.PathValue("id"))
	if conn == nil || conn.Provider != provGitea {
		writeErr(w, 404, "unknown connection")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
	if err != nil {
		writeErr(w, 400, "could not read body")
		return
	}
	sig := r.Header.Get("X-Gitea-Signature")
	if sig == "" {
		sig = r.Header.Get("X-Forgejo-Signature")
	}
	secret, err := a.open(conn.SecretEnc)
	if err != nil || gitea.VerifySignature(secret, body, sig) != nil {
		writeErr(w, 401, "invalid signature")
		return
	}
	event := r.Header.Get("X-Gitea-Event")
	if event == "" {
		event = r.Header.Get("X-Forgejo-Event")
	}
	var p giteaPayload
	if err := json.Unmarshal(body, &p); err != nil {
		writeErr(w, 400, "invalid payload")
		return
	}
	a.touchConn(conn.ID)
	result := a.handleGiteaEvent(conn, event, p)
	log.Printf("gitea webhook %s %s/%s -> %s", conn.Repo, event, p.Action, result)
	writeJSON(w, http.StatusAccepted, map[string]string{"result": result})
}

func (a *API) handleGiteaEvent(conn *store.SCMConnection, event string, p giteaPayload) string {
	isBot := func(u gitea.User) bool { return conn.BotName != "" && strings.EqualFold(u.Login, conn.BotName) }
	switch event {
	case "pull_request", "pull_request_sync", "pull_request_review_request":
		pr := p.PullRequest
		if pr.State != "" && pr.State != "open" {
			return "pull request not open"
		}
		scan := store.PRScan{Provider: provGitea, ConnectionID: conn.ID, OrgID: conn.OrgID, Repo: conn.Repo, Number: pr.Number,
			Title: pr.Title, Author: pr.User.Login, URL: pr.HTMLURL, HeadSHA: pr.Head.SHA}
		switch p.Action {
		case "review_requested":
			if p.RequestedReviewer == nil || !isBot(*p.RequestedReviewer) {
				return "ignored review request"
			}
			scan.Trigger, scan.RequestedBy = triggerReviewer, p.Sender.Login
			a.bg.Add(1)
			go func() {
				defer a.bg.Done()
				a.giteaRequestedReview(conn, p.Sender.Login, scan, true)
			}()
			return "review requested"
		case "opened", "reopened", "synchronized":
			scan.Trigger = triggerAuto
			if a.reviewMode(conn.OrgID) == reviewOnDemand {
				if !pr.HasReviewer(conn.BotName) {
					return "on-demand mode: request a review from BugSentry or comment /bugsentry review"
				}
				if a.alreadyReviewed(provGitea, conn.ID, conn.Repo, pr.Number, pr.Head.SHA) {
					return "already reviewed this commit"
				}
				scan.Trigger = triggerReviewer
			}
			return a.startGiteaReview(conn, scan)
		}
		return "ignored action"

	case "issue_comment", "pull_request_comment":
		if p.Action != "created" || p.Issue.PullRequest == nil && !p.IsPull || isBot(p.Comment.User) {
			return "ignored comment"
		}
		if !scm.IsReviewRequest(p.Comment.Body) {
			return "no command"
		}
		by := p.Comment.User.Login
		scan := store.PRScan{Provider: provGitea, ConnectionID: conn.ID, OrgID: conn.OrgID, Repo: conn.Repo, Number: p.Issue.Number,
			Trigger: triggerCommand, RequestedBy: by}
		a.bg.Add(1)
		go func() {
			defer a.bg.Done()
			a.giteaRequestedReview(conn, by, scan, false)
		}()
		return "review requested"
	}
	return "ignored event"
}

func (a *API) startGiteaReview(conn *store.SCMConnection, s store.PRScan) string {
	scan := a.newPRScan(s)
	prov, err := a.newGiteaProvider(conn, s.Number, s.HeadSHA)
	if err != nil {
		a.finishPRScan(scan.ID, func(x *store.PRScan) { x.Status, x.Error = "failed", err.Error() })
		return "error"
	}
	a.startReview(prov, scan)
	return "scan started " + scan.ID
}

// giteaRequestedReview checks the requester can write, refreshes the PR and reviews it.
func (a *API) giteaRequestedReview(conn *store.SCMConnection, by string, s store.PRScan, dedupe bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := a.giteaClient(conn)
	if err != nil {
		return
	}
	if !c.CanWrite(ctx, by) {
		_ = c.CreateIssueComment(ctx, s.Number, reviewDeniedMsg)
		return
	}
	pr, err := c.GetPR(ctx, s.Number)
	if err != nil || pr.State != "open" {
		return
	}
	s.HeadSHA, s.Title, s.URL, s.Author = pr.Head.SHA, pr.Title, pr.HTMLURL, pr.User.Login
	if dedupe && a.alreadyReviewed(provGitea, conn.ID, conn.Repo, s.Number, s.HeadSHA) {
		return
	}
	prov, err := a.newGiteaProvider(conn, s.Number, s.HeadSHA)
	if err != nil {
		return
	}
	a.runReview(prov, a.newPRScan(s))
}
