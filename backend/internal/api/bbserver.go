package api

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/bbserver"
	"github.com/VITCS/super-couscous/backend/internal/scm"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

// Bitbucket Server / Data Center: self-hosted, REST api 1.0. Connected per
// repository with an HTTP access token (repository or project level).

const provBBServer = "bitbucket-server"

func (a *API) bbserverClient(c *store.SCMConnection) (*bbserver.Client, error) {
	tok, err := a.open(c.TokenEnc)
	if err != nil {
		return nil, err
	}
	project, repo, _ := strings.Cut(c.Repo, "/")
	return &bbserver.Client{BaseURL: c.BaseURL, Token: tok, Project: project, Repo: repo, HTTP: a.scmHTTP()}, nil
}

// connectBBServer validates the server, token and repository and fills conn.
// It returns an HTTP status and message on failure.
func (a *API) connectBBServer(ctx context.Context, conn *store.SCMConnection, baseURL, repo, token string) (int, string) {
	if strings.TrimSpace(baseURL) == "" {
		return 400, "enter your Bitbucket server's URL, e.g. https://bitbucket.example.com"
	}
	base, err := a.scmc.Net.ValidateBaseURL(baseURL)
	if err != nil {
		return 400, err.Error()
	}
	project, slug, _ := strings.Cut(repo, "/")
	c := &bbserver.Client{BaseURL: base, Token: token, Project: project, Repo: slug, HTTP: a.scmHTTP()}
	info, user, err := c.GetRepo(ctx)
	if err != nil {
		return 400, a.hostError("Bitbucket rejected the token or repository: ", err)
	}
	conn.BaseURL, conn.Repo, conn.RepoID, conn.WebURL = base, info.Project.Key+"/"+info.Slug, strconv.FormatInt(info.ID, 10), info.WebURL()
	conn.Private = !info.Public && !info.Project.Public
	conn.BotID, conn.BotName = user, user
	return 0, ""
}

// ---------- review provider ----------

type bbserverProvider struct {
	a    *API
	c    *bbserver.Client
	conn *store.SCMConnection
	id   int
	sha  string
}

func (a *API) newBBServerProvider(conn *store.SCMConnection, id int, sha string) (*bbserverProvider, error) {
	c, err := a.bbserverClient(conn)
	if err != nil {
		return nil, err
	}
	return &bbserverProvider{a: a, c: c, conn: conn, id: id, sha: sha}, nil
}

func (b *bbserverProvider) Name() string { return provBBServer }

func (b *bbserverProvider) ChangedFiles(ctx context.Context) ([]scm.ChangedFile, error) {
	diffs, err := b.c.Diff(ctx, b.id)
	if err != nil {
		return nil, err
	}
	var out []scm.ChangedFile
	for _, d := range diffs {
		out = append(out, scm.ChangedFile{Path: d.Path, Patch: d.Patch, Removed: d.Removed})
		if len(out) >= maxPRFiles {
			break
		}
	}
	return out, nil
}

func (b *bbserverProvider) FileContent(ctx context.Context, path string) (string, error) {
	return b.c.Raw(ctx, b.sha, path)
}

func (b *bbserverProvider) StartStatus(ctx context.Context) error {
	return b.c.SetBuildStatus(ctx, b.sha, "INPROGRESS", "BUGSENTRY", checkName, "Scanning changed files…", b.a.appBase()+"/integrations")
}

func (b *bbserverProvider) FinishStatus(ctx context.Context, conclusion, title, _ string, _ []scm.Annotation) error {
	state := "SUCCESSFUL"
	if conclusion == "failure" {
		state = "FAILED"
	}
	return b.c.SetBuildStatus(ctx, b.sha, state, "BUGSENTRY", checkName, title, b.a.appBase()+"/integrations")
}

func (b *bbserverProvider) Threads(ctx context.Context) ([]scm.Thread, error) {
	cs, err := b.c.Comments(ctx, b.id)
	if err != nil {
		return nil, err
	}
	var out []scm.Thread
	for _, c := range cs {
		fp := scm.FingerprintOf(c.Text)
		if fp == "" || (b.conn.BotName != "" && !strings.EqualFold(c.Author.Name, b.conn.BotName)) {
			continue
		}
		resolved, by := c.Resolved()
		id := strconv.FormatInt(c.ID, 10)
		t := scm.Thread{ID: id, CommentID: id, Fingerprint: fp, Resolved: resolved,
			ResolvedByBot: resolved && by != "" && strings.EqualFold(by, b.conn.BotName)}
		if resolved && !t.ResolvedByBot {
			// Bitbucket doesn't tell us the resolver's permissions: only trust private repositories
			t.ResolvedBy, t.ResolvedByHuman = by, b.conn.Private
		}
		out = append(out, t)
	}
	return out, nil
}

func (b *bbserverProvider) PostComments(ctx context.Context, summary string, comments []scm.Comment) error {
	var firstErr error
	for _, c := range comments {
		if _, err := b.c.PostComment(ctx, b.id, c.Body, c.Path, c.Line, 0); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	_, _ = b.c.PostComment(ctx, b.id, summary, "", 0, 0)
	return firstErr
}

func (b *bbserverProvider) Reply(ctx context.Context, t scm.Thread, body string) error {
	id, _ := strconv.ParseInt(t.ID, 10, 64)
	_, err := b.c.PostComment(ctx, b.id, body, "", 0, id)
	return err
}

func (b *bbserverProvider) Resolve(ctx context.Context, t scm.Thread) error {
	id, _ := strconv.ParseInt(t.ID, 10, 64)
	return b.c.Resolve(ctx, b.id, id)
}

// ---------- webhook ----------

type bbsPayload struct {
	EventKey         string               `json:"eventKey"`
	Actor            bbserver.User        `json:"actor"`
	PullRequest      bbserver.PullRequest `json:"pullRequest"`
	Comment          *bbserver.Comment    `json:"comment"`
	CommentParentID  int64                `json:"commentParentId"`
	AddedReviewers   []bbserver.User      `json:"addedReviewers"`
	RemovedReviewers []bbserver.User      `json:"removedReviewers"`
}

// POST /api/webhooks/bitbucket-server/{id}
func (a *API) bbserverWebhook(w http.ResponseWriter, r *http.Request) {
	conn := a.connByID(r.PathValue("id"))
	if conn == nil || conn.Provider != provBBServer {
		writeErr(w, 404, "unknown connection")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
	if err != nil {
		writeErr(w, 400, "could not read body")
		return
	}
	event := r.Header.Get("X-Event-Key")
	secret, err := a.open(conn.SecretEnc)
	if err != nil || bbserver.VerifySignature(secret, body, r.Header.Get("X-Hub-Signature")) != nil {
		writeErr(w, 401, "invalid signature")
		return
	}
	if event == "diagnostics:ping" {
		writeJSON(w, http.StatusAccepted, map[string]string{"result": "pong"})
		return
	}
	var p bbsPayload
	if err := json.Unmarshal(body, &p); err != nil {
		writeErr(w, 400, "invalid payload")
		return
	}
	a.touchConn(conn.ID)
	result := a.handleBBServerEvent(conn, event, p)
	log.Printf("bitbucket server webhook %s %s -> %s", conn.Repo, event, result)
	writeJSON(w, http.StatusAccepted, map[string]string{"result": result})
}

func (a *API) handleBBServerEvent(conn *store.SCMConnection, event string, p bbsPayload) string {
	pr := p.PullRequest
	isBot := conn.BotName != "" && strings.EqualFold(p.Actor.Name, conn.BotName)
	scanFor := func(trigger, by string) store.PRScan {
		return store.PRScan{Provider: provBBServer, ConnectionID: conn.ID, OrgID: conn.OrgID, Repo: conn.Repo, Number: pr.ID,
			Title: pr.Title, Author: pr.Author.User.Name, URL: pr.WebURL(), HeadSHA: pr.FromRef.LatestCommit, Trigger: trigger, RequestedBy: by}
	}
	if pr.State != "" && pr.State != "OPEN" {
		return "pull request not open"
	}
	switch event {
	case "pr:opened", "pr:from_ref_updated":
		trigger := triggerAuto
		if a.reviewMode(conn.OrgID) == reviewOnDemand {
			if !pr.HasReviewer(conn.BotName) {
				return "on-demand mode: add BugSentry as a reviewer or comment /bugsentry review"
			}
			if a.alreadyReviewed(provBBServer, conn.ID, conn.Repo, pr.ID, pr.FromRef.LatestCommit) {
				return "already reviewed this commit"
			}
			trigger = triggerReviewer
		}
		return a.startBBServerReview(conn, scanFor(trigger, ""))

	case "pr:reviewer:updated":
		added := false
		for _, u := range p.AddedReviewers {
			added = added || (conn.BotName != "" && strings.EqualFold(u.Name, conn.BotName))
		}
		if !added {
			return "ignored reviewer change"
		}
		if !conn.Private {
			return "public repository: review requests aren't trusted"
		}
		if a.alreadyReviewed(provBBServer, conn.ID, conn.Repo, pr.ID, pr.FromRef.LatestCommit) {
			return "already reviewed this commit"
		}
		return a.startBBServerReview(conn, scanFor(triggerReviewer, p.Actor.Name))

	case "pr:comment:added":
		if p.Comment == nil || isBot {
			return "ignored comment"
		}
		text := p.Comment.Text
		if p.CommentParentID == 0 && scm.IsReviewRequest(text) {
			if !conn.Private {
				a.bbserverReplyAsync(conn, pr.ID, 0, "BugSentry only accepts review requests on private repositories, because Bitbucket doesn't tell us whether commenters can write to a public one.")
				return "public repository: review requests aren't trusted"
			}
			return a.startBBServerReview(conn, scanFor(triggerCommand, p.Actor.Name))
		}
		cmd, ok := scm.ParseCommand(text)
		if !ok || p.CommentParentID == 0 {
			return "no command"
		}
		parentID, by, link := p.CommentParentID, p.Actor.Name, pr.WebURL()
		a.bg.Add(1)
		go func() {
			defer a.bg.Done()
			a.bbserverCommand(conn, pr.ID, parentID, by, link, cmd)
		}()
		return "command " + cmd.Action
	}
	return "ignored event"
}

func (a *API) startBBServerReview(conn *store.SCMConnection, s store.PRScan) string {
	scan := a.newPRScan(s)
	prov, err := a.newBBServerProvider(conn, s.Number, s.HeadSHA)
	if err != nil {
		a.finishPRScan(scan.ID, func(x *store.PRScan) { x.Status, x.Error = "failed", err.Error() })
		return "error"
	}
	a.startReview(prov, scan)
	return "scan started " + scan.ID
}

func (a *API) bbserverReplyAsync(conn *store.SCMConnection, prID int, parent int64, text string) {
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if c, err := a.bbserverClient(conn); err == nil {
			_, _ = c.PostComment(ctx, prID, text, "", 0, parent)
		}
	}()
}

func (a *API) bbserverCommand(conn *store.SCMConnection, prID int, parentID int64, by, link string, cmd scm.Command) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := a.bbserverClient(conn)
	if err != nil {
		return
	}
	parent, err := c.GetComment(ctx, prID, parentID)
	fp := scm.FingerprintOf(parent.Text)
	if err != nil || fp == "" {
		return
	}
	if !conn.Private {
		_, _ = c.PostComment(ctx, prID, "BugSentry only accepts triage commands on private repositories, because Bitbucket doesn't tell us whether commenters can write to a public one.", "", 0, parentID)
		return
	}
	reply := a.applyCommand(conn.OrgID, provBBServer, fp, cmd, by, link)
	_, _ = c.PostComment(ctx, prID, reply, "", 0, parentID)
	if cmd.Action != "reopen" {
		_ = c.Resolve(ctx, prID, parentID)
	}
}
