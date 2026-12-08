package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/bbserver"
	"github.com/VITCS/super-couscous/backend/internal/bitbucket"
	"github.com/VITCS/super-couscous/backend/internal/gitea"
	"github.com/VITCS/super-couscous/backend/internal/gitlab"
	"github.com/VITCS/super-couscous/backend/internal/scm"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

// SCMConfig configures GitLab/Bitbucket connections.
type SCMConfig struct {
	PublicAPIURL string        // where GitLab/Bitbucket can reach this API (enables automatic webhooks)
	AllowPrivate bool          // allow http and private-network hosts (local development and tests only)
	Net          scm.NetPolicy // trusted internal code hosts, set by the administrator
	BitbucketAPI string        // override for tests; default https://api.bitbucket.org/2.0
}

// WithSCM attaches GitLab/Bitbucket settings.
func (a *API) WithSCM(c SCMConfig) *API {
	c.PublicAPIURL = strings.TrimRight(c.PublicAPIURL, "/")
	c.Net.AllowAll = c.Net.AllowAll || c.AllowPrivate
	if c.BitbucketAPI == "" {
		c.BitbucketAPI = bitbucket.DefaultAPI
	}
	a.scmc = c
	return a
}

func (a *API) scmHTTP() *http.Client { return a.scmc.Net.Client() }

// hostError explains a refused private-network connection, or returns the error as is.
func (a *API) hostError(prefix string, err error) string {
	if errors.Is(err, scm.ErrPrivateAddress) {
		return "That server is on a private network, which BugSentry doesn't connect to unless your BugSentry administrator trusts it. " +
			"Ask them to add the host to BUGSENTRY_TRUSTED_SCM_HOSTS (and its certificate authority to BUGSENTRY_SCM_CA_FILE if it uses an internal one)."
	}
	var ue *url.Error
	if errors.As(err, &ue) { // DNS, connection or TLS failure: never reached the server's API
		msg := ue.Err.Error()
		if strings.Contains(msg, "certificate") {
			return "BugSentry reached the server but doesn't trust its TLS certificate (" + msg + "). If it uses an internal certificate authority, " +
				"ask your BugSentry administrator to add it to BUGSENTRY_SCM_CA_FILE."
		}
		return "BugSentry couldn't reach the server (" + msg + "). Check the URL, and that the server is reachable from where BugSentry runs."
	}
	return prefix + err.Error()
}

func (a *API) webhookURL(provider, connID string) string {
	base := a.scmc.PublicAPIURL
	if base == "" {
		base = a.appBase()
	}
	return base + "/api/webhooks/" + provider + "/" + connID
}

func (a *API) gitlabClient(c *store.SCMConnection) (*gitlab.Client, error) {
	tok, err := a.open(c.TokenEnc)
	if err != nil {
		return nil, err
	}
	return &gitlab.Client{BaseURL: c.BaseURL, Token: tok, HTTP: a.scmHTTP()}, nil
}

func (a *API) bitbucketClient(c *store.SCMConnection) (*bitbucket.Client, error) {
	tok, err := a.open(c.TokenEnc)
	if err != nil {
		return nil, err
	}
	ws, repo, _ := strings.Cut(c.Repo, "/")
	return &bitbucket.Client{BaseURL: c.BaseURL, Token: tok, Workspace: ws, Repo: repo, HTTP: a.scmHTTP()}, nil
}

type connRow struct {
	ID          string    `json:"id"`
	Provider    string    `json:"provider"`
	Repo        string    `json:"repo"`
	WebURL      string    `json:"webUrl"`
	BaseURL     string    `json:"baseUrl"`
	BotName     string    `json:"botName"`
	Private     bool      `json:"private"`
	HookManaged bool      `json:"hookManaged"`
	WebhookURL  string    `json:"webhookUrl"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	LastEventAt time.Time `json:"lastEventAt,omitzero"`
}

// GET /api/integrations/scm
func (a *API) listSCM(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	out := []connRow{}
	a.st.Read(func(db *store.DB) {
		for _, c := range db.SCMConnections {
			if c.OrgID == u.OrgID {
				out = append(out, connRow{c.ID, c.Provider, c.Repo, c.WebURL, c.BaseURL, c.BotName, c.Private, c.HookID != "", a.webhookURL(c.Provider, c.ID), c.CreatedBy, c.CreatedAt, c.LastEventAt})
			}
		}
	})
	writeJSON(w, 200, map[string]any{"connections": out, "autoWebhooks": a.scmc.PublicAPIURL != "", "canManage": canManage(u),
		"trustedHosts": a.scmc.Net.Describe(), "httpAllowed": a.scmc.Net.AllowHTTP, "allHostsAllowed": a.scmc.Net.AllowAll})
}

// POST /api/integrations/scm {provider, baseUrl, repo, token}
func (a *API) createSCM(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireManager(w, r)
	if !ok {
		return
	}
	var in struct {
		Provider string `json:"provider"`
		BaseURL  string `json:"baseUrl"`
		Repo     string `json:"repo"`
		Token    string `json:"token"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	in.Repo, in.Token = strings.Trim(strings.TrimSpace(in.Repo), "/"), strings.TrimSpace(in.Token)
	if in.Token == "" || in.Repo == "" || !strings.Contains(in.Repo, "/") {
		writeErr(w, 400, "enter the repository as group/project (GitLab), workspace/repository (Bitbucket Cloud), PROJECT/repository (Bitbucket Data Center) or owner/repository (Gitea), and an access token")
		return
	}
	conn := &store.SCMConnection{ID: store.NewID("scm"), OrgID: u.OrgID, Provider: in.Provider, CreatedBy: u.Name, CreatedAt: time.Now()}
	secret := randomHex(24)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var hookErr error
	switch in.Provider {
	case "gitlab":
		base := in.BaseURL
		if base == "" {
			base = "https://gitlab.com"
		}
		base, err := a.scmc.Net.ValidateBaseURL(base)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		c := &gitlab.Client{BaseURL: base, Token: in.Token, HTTP: a.scmHTTP()}
		proj, err := c.GetProject(ctx, in.Repo)
		if err != nil {
			writeErr(w, 400, a.hostError("GitLab rejected the token or project: ", err))
			return
		}
		bot, err := c.CurrentUser(ctx)
		if err != nil {
			writeErr(w, 400, "Couldn't read the token's user: "+err.Error())
			return
		}
		conn.BaseURL, conn.Repo, conn.RepoID, conn.WebURL = base, proj.PathWithNamespace, strconv.FormatInt(proj.ID, 10), proj.WebURL
		conn.BotID, conn.BotName, conn.Private = strconv.FormatInt(bot.ID, 10), bot.Username, proj.Visibility != "public"
		if a.scmConnected(conn) {
			writeErr(w, 409, "That repository is already connected to BugSentry.")
			return
		}
		if a.scmc.PublicAPIURL != "" {
			id, err := c.CreateHook(ctx, conn.RepoID, a.webhookURL("gitlab", conn.ID), secret)
			if err == nil {
				conn.HookID = strconv.FormatInt(id, 10)
			}
			hookErr = err
		}
	case "bitbucket":
		ws, repo, _ := strings.Cut(in.Repo, "/")
		c := &bitbucket.Client{BaseURL: a.scmc.BitbucketAPI, Token: in.Token, Workspace: ws, Repo: repo, HTTP: a.scmHTTP()}
		info, err := c.GetRepo(ctx)
		if err != nil {
			writeErr(w, 400, "Bitbucket rejected the token or repository: "+err.Error())
			return
		}
		conn.BaseURL, conn.Repo, conn.RepoID, conn.WebURL, conn.Private = a.scmc.BitbucketAPI, info.FullName, info.UUID, info.Links.HTML.Href, info.IsPrivate
		if me, err := c.CurrentUser(ctx); err == nil {
			conn.BotID, conn.BotName = me.UUID, me.DisplayName
		}
		if a.scmConnected(conn) {
			writeErr(w, 409, "That repository is already connected to BugSentry.")
			return
		}
		if a.scmc.PublicAPIURL != "" {
			id, err := c.CreateHook(ctx, a.webhookURL("bitbucket", conn.ID), secret)
			if err == nil {
				conn.HookID = id
			}
			hookErr = err
		}
	case provBBServer, provGitea:
		var code int
		var msg string
		if in.Provider == provBBServer {
			code, msg = a.connectBBServer(ctx, conn, in.BaseURL, in.Repo, in.Token)
		} else {
			code, msg = a.connectGitea(ctx, conn, in.BaseURL, in.Repo, in.Token)
		}
		if code != 0 {
			writeErr(w, code, msg)
			return
		}
		if a.scmConnected(conn) {
			writeErr(w, 409, "That repository is already connected to BugSentry.")
			return
		}
		if a.scmc.PublicAPIURL != "" {
			conn.HookID, hookErr = a.createHook(ctx, conn, in.Token, secret)
		}
	default:
		writeErr(w, 400, "provider must be gitlab, bitbucket, bitbucket-server or gitea")
		return
	}
	var err error
	if conn.TokenEnc, err = a.seal(in.Token); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if conn.SecretEnc, err = a.seal(secret); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	dup := false
	_ = a.st.Write(func(db *store.DB) error {
		for _, x := range db.SCMConnections {
			if x.Provider == conn.Provider && strings.EqualFold(x.Repo, conn.Repo) && x.BaseURL == conn.BaseURL {
				dup = true
				return nil
			}
		}
		db.SCMConnections = append(db.SCMConnections, conn)
		return nil
	})
	if dup {
		// lost a race with another connect: remove the webhook we just created
		a.deleteHook(ctx, conn)
		writeErr(w, 409, "That repository is already connected to BugSentry.")
		return
	}
	out := map[string]any{"id": conn.ID, "repo": conn.Repo, "hookManaged": conn.HookID != "", "webhookUrl": a.webhookURL(conn.Provider, conn.ID)}
	if conn.HookID == "" {
		// shown once so the user can add the webhook by hand
		out["webhookSecret"] = secret
		if hookErr != nil {
			out["hookError"] = hookErr.Error()
		}
	}
	writeJSON(w, 201, out)
}

func (a *API) scmConnected(conn *store.SCMConnection) bool {
	dup := false
	a.st.Read(func(db *store.DB) {
		for _, x := range db.SCMConnections {
			if x.Provider == conn.Provider && strings.EqualFold(x.Repo, conn.Repo) && x.BaseURL == conn.BaseURL {
				dup = true
			}
		}
	})
	return dup
}

// DELETE /api/integrations/scm/{id}
func (a *API) deleteSCM(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireManager(w, r)
	if !ok {
		return
	}
	var conn *store.SCMConnection
	_ = a.st.Write(func(db *store.DB) error {
		kept := db.SCMConnections[:0]
		for _, c := range db.SCMConnections {
			if c.ID == r.PathValue("id") && c.OrgID == u.OrgID {
				conn = c
				continue
			}
			kept = append(kept, c)
		}
		db.SCMConnections = kept
		return nil
	})
	if conn == nil {
		writeErr(w, 404, "connection not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	a.deleteHook(ctx, conn)
	w.WriteHeader(204)
}

// createHook registers BugSentry's webhook on a connected repository (providers
// whose connect step doesn't do it inline).
func (a *API) createHook(ctx context.Context, conn *store.SCMConnection, token, secret string) (string, error) {
	switch conn.Provider {
	case provBBServer:
		project, repo, _ := strings.Cut(conn.Repo, "/")
		c := &bbserver.Client{BaseURL: conn.BaseURL, Token: token, Project: project, Repo: repo, HTTP: a.scmHTTP()}
		return c.CreateHook(ctx, a.webhookURL(provBBServer, conn.ID), secret)
	case provGitea:
		owner, repo, _ := strings.Cut(conn.Repo, "/")
		c := &gitea.Client{BaseURL: conn.BaseURL, Token: token, Owner: owner, Repo: repo, HTTP: a.scmHTTP()}
		return c.CreateHook(ctx, a.webhookURL(provGitea, conn.ID), secret)
	}
	return "", nil
}

// deleteHook removes BugSentry's webhook from a repository, if it created one.
func (a *API) deleteHook(ctx context.Context, conn *store.SCMConnection) {
	if conn.HookID == "" {
		return
	}
	switch conn.Provider {
	case "gitlab":
		if c, err := a.gitlabClient(conn); err == nil {
			_ = c.DeleteHook(ctx, conn.RepoID, conn.HookID)
		}
	case "bitbucket":
		if c, err := a.bitbucketClient(conn); err == nil {
			_ = c.DeleteHook(ctx, conn.HookID)
		}
	case provBBServer:
		if c, err := a.bbserverClient(conn); err == nil {
			_ = c.DeleteHook(ctx, conn.HookID)
		}
	case provGitea:
		if c, err := a.giteaClient(conn); err == nil {
			_ = c.DeleteHook(ctx, conn.HookID)
		}
	}
}

func (a *API) connByID(id string) *store.SCMConnection {
	var out *store.SCMConnection
	a.st.Read(func(db *store.DB) {
		for _, c := range db.SCMConnections {
			if c.ID == id {
				cp := *c
				out = &cp
			}
		}
	})
	return out
}

func (a *API) touchConn(id string) {
	_ = a.st.Write(func(db *store.DB) error {
		for _, c := range db.SCMConnections {
			if c.ID == id {
				c.LastEventAt = time.Now()
			}
		}
		return nil
	})
}

// ======================= GitLab =======================

// POST /api/webhooks/gitlab/{id}
func (a *API) gitlabWebhook(w http.ResponseWriter, r *http.Request) {
	conn := a.connByID(r.PathValue("id"))
	if conn == nil || conn.Provider != "gitlab" {
		writeErr(w, 404, "unknown connection")
		return
	}
	secret, err := a.open(conn.SecretEnc)
	if err != nil || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Gitlab-Token")), []byte(secret)) != 1 {
		writeErr(w, 401, "invalid token")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
	if err != nil {
		writeErr(w, 400, "could not read body")
		return
	}
	var p struct {
		ObjectKind string `json:"object_kind"`
		User       struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
		} `json:"user"`
		ObjectAttributes struct {
			IID          int    `json:"iid"`
			Action       string `json:"action"`
			State        string `json:"state"`
			Title        string `json:"title"`
			URL          string `json:"url"`
			OldRev       string `json:"oldrev"`
			Note         string `json:"note"`
			NoteableType string `json:"noteable_type"`
			DiscussionID string `json:"discussion_id"`
			LastCommit   struct {
				ID string `json:"id"`
			} `json:"last_commit"`
		} `json:"object_attributes"`
		MergeRequest struct {
			IID int `json:"iid"`
		} `json:"merge_request"`
		Reviewers []gitlab.User `json:"reviewers"`
		Changes   struct {
			Reviewers struct {
				Previous []gitlab.User `json:"previous"`
				Current  []gitlab.User `json:"current"`
			} `json:"reviewers"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		writeErr(w, 400, "invalid payload")
		return
	}
	a.touchConn(conn.ID)
	result := "ignored"
	oa := p.ObjectAttributes
	isBot := func(users []gitlab.User) bool {
		for _, u := range users {
			if conn.BotID != "" && strconv.FormatInt(u.ID, 10) == conn.BotID {
				return true
			}
		}
		return false
	}
	switch p.ObjectKind {
	case "merge_request":
		if oa.State != "opened" {
			break
		}
		pushed := oa.Action == "update" && oa.OldRev != ""
		trigger := ""
		switch {
		case oa.Action == "update" && isBot(p.Changes.Reviewers.Current) && !isBot(p.Changes.Reviewers.Previous):
			trigger = triggerReviewer // someone just asked BugSentry for a review
		case a.reviewMode(conn.OrgID) == reviewAuto:
			if oa.Action == "open" || oa.Action == "reopen" || pushed {
				trigger = triggerAuto
			}
		case pushed && isBot(p.Reviewers):
			trigger = triggerReviewer // on demand: re-review new commits while BugSentry stays a reviewer
		}
		if trigger == "" {
			if a.reviewMode(conn.OrgID) == reviewOnDemand {
				result = "on-demand mode: add BugSentry as a reviewer or comment /bugsentry review"
			}
			break
		}
		iid, sha, by, userID := oa.IID, oa.LastCommit.ID, p.User.Username, p.User.ID
		if trigger == triggerReviewer && a.alreadyReviewed("gitlab", conn.ID, conn.Repo, iid, sha) {
			result = "already reviewed this commit"
			break
		}
		scanTmpl := store.PRScan{Provider: "gitlab", ConnectionID: conn.ID, OrgID: conn.OrgID, Repo: conn.Repo, Number: iid,
			Title: oa.Title, Author: by, URL: oa.URL, HeadSHA: sha, Trigger: trigger}
		if trigger == triggerReviewer {
			scanTmpl.RequestedBy = by
			a.bg.Add(1)
			go func() {
				defer a.bg.Done()
				a.gitlabRequestedReview(conn, iid, userID, scanTmpl)
			}()
			result = "review requested"
			break
		}
		scan := a.newPRScan(scanTmpl)
		prov, err := a.newGitLabProvider(conn, iid, sha)
		if err != nil {
			a.finishPRScan(scan.ID, func(x *store.PRScan) { x.Status, x.Error = "failed", err.Error() })
			result = "error"
			break
		}
		a.startReview(prov, scan)
		result = "scan started " + scan.ID
	case "note":
		if oa.NoteableType == "MergeRequest" && scm.IsReviewRequest(oa.Note) && strconv.FormatInt(p.User.ID, 10) != conn.BotID {
			iid, by, userID := p.MergeRequest.IID, p.User.Username, p.User.ID
			a.bg.Add(1)
			go func() {
				defer a.bg.Done()
				a.gitlabRequestedReview(conn, iid, userID, store.PRScan{Provider: "gitlab", ConnectionID: conn.ID, OrgID: conn.OrgID,
					Repo: conn.Repo, Number: iid, Trigger: triggerCommand, RequestedBy: by})
			}()
			result = "review requested"
			break
		}
		cmd, ok := scm.ParseCommand(oa.Note)
		if oa.NoteableType != "MergeRequest" || !ok || oa.DiscussionID == "" || strconv.FormatInt(p.User.ID, 10) == conn.BotID {
			break
		}
		iid, by, userID := p.MergeRequest.IID, p.User.Username, p.User.ID
		a.bg.Add(1)
		go func() {
			defer a.bg.Done()
			a.gitlabCommand(conn, iid, oa.DiscussionID, userID, by, oa.URL, cmd)
		}()
		result = "command " + cmd.Action
	}
	log.Printf("gitlab webhook %s %s -> %s", conn.Repo, p.ObjectKind, result)
	writeJSON(w, http.StatusAccepted, map[string]string{"result": result})
}

// gitlabRequestedReview reviews a merge request someone asked for, after
// checking they have Developer access. It fills in the MR's current details.
func (a *API) gitlabRequestedReview(conn *store.SCMConnection, iid int, userID int64, s store.PRScan) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := a.gitlabClient(conn)
	if err != nil {
		return
	}
	if lvl, _ := c.AccessLevel(ctx, conn.RepoID, userID); lvl < 30 { // Developer
		_ = c.CreateNote(ctx, conn.RepoID, iid, reviewDeniedMsg)
		return
	}
	mr, err := c.GetMR(ctx, conn.RepoID, iid)
	if err != nil || mr.State != "opened" {
		return
	}
	s.HeadSHA, s.Title, s.URL, s.Author = mr.SHA, mr.Title, mr.WebURL, mr.Author.Username
	prov, err := a.newGitLabProvider(conn, iid, mr.SHA)
	if err != nil {
		return
	}
	a.runReview(prov, a.newPRScan(s))
}

func (a *API) gitlabCommand(conn *store.SCMConnection, iid int, discussionID string, userID int64, by, link string, cmd scm.Command) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := a.gitlabClient(conn)
	if err != nil {
		return
	}
	d, err := c.GetDiscussion(ctx, conn.RepoID, iid, discussionID)
	if err != nil || len(d.Notes) == 0 {
		return
	}
	fp := scm.FingerprintOf(d.Notes[0].Body)
	if fp == "" {
		return
	}
	if lvl, _ := c.AccessLevel(ctx, conn.RepoID, userID); lvl < 30 { // Developer
		_ = c.Reply(ctx, conn.RepoID, iid, discussionID, "Only project members with Developer access or higher can triage BugSentry findings.")
		return
	}
	reply := a.applyCommand(conn.OrgID, "gitlab", fp, cmd, by, link)
	_ = c.Reply(ctx, conn.RepoID, iid, discussionID, reply)
	_ = c.SetResolved(ctx, conn.RepoID, iid, discussionID, cmd.Action != "reopen")
}

type gitlabProvider struct {
	a       *API
	c       *gitlab.Client
	conn    *store.SCMConnection
	iid     int
	sha     string
	mr      gitlab.MR
	trusted map[int64]bool
}

func (a *API) newGitLabProvider(conn *store.SCMConnection, iid int, sha string) (*gitlabProvider, error) {
	c, err := a.gitlabClient(conn)
	if err != nil {
		return nil, err
	}
	return &gitlabProvider{a: a, c: c, conn: conn, iid: iid, sha: sha, trusted: map[int64]bool{}}, nil
}

func (g *gitlabProvider) Name() string { return "gitlab" }

func (g *gitlabProvider) ChangedFiles(ctx context.Context) ([]scm.ChangedFile, error) {
	mr, err := g.c.GetMR(ctx, g.conn.RepoID, g.iid)
	if err != nil {
		return nil, err
	}
	g.mr = mr
	if g.sha == "" {
		g.sha = mr.DiffRefs.HeadSHA
	}
	diffs, err := g.c.MRDiffs(ctx, g.conn.RepoID, g.iid, maxPRFiles)
	if err != nil {
		return nil, err
	}
	out := make([]scm.ChangedFile, 0, len(diffs))
	for _, d := range diffs {
		out = append(out, scm.ChangedFile{Path: d.NewPath, Patch: d.Diff, Removed: d.DeletedFile})
	}
	return out, nil
}

func (g *gitlabProvider) FileContent(ctx context.Context, path string) (string, error) {
	return g.c.RawFile(ctx, g.conn.RepoID, path, g.sha)
}

func (g *gitlabProvider) StartStatus(ctx context.Context) error {
	return g.c.SetStatus(ctx, g.conn.RepoID, g.sha, "running", checkName, "Scanning changed files…", g.a.appBase()+"/integrations")
}

func (g *gitlabProvider) FinishStatus(ctx context.Context, conclusion, title, _ string, _ []scm.Annotation) error {
	state := "success"
	if conclusion == "failure" {
		state = "failed"
	}
	return g.c.SetStatus(ctx, g.conn.RepoID, g.sha, state, checkName, title, g.a.appBase()+"/integrations")
}

func (g *gitlabProvider) Threads(ctx context.Context) ([]scm.Thread, error) {
	ds, err := g.c.Discussions(ctx, g.conn.RepoID, g.iid)
	if err != nil {
		return nil, err
	}
	var out []scm.Thread
	for _, d := range ds {
		if len(d.Notes) == 0 {
			continue
		}
		first := d.Notes[0]
		fp := scm.FingerprintOf(first.Body)
		if fp == "" || strconv.FormatInt(first.Author.ID, 10) != g.conn.BotID {
			continue
		}
		t := scm.Thread{ID: d.ID, CommentID: strconv.FormatInt(first.ID, 10), Fingerprint: fp, Resolved: first.Resolved,
			ResolvedByBot: first.Resolved && first.ResolvedBy != nil && strconv.FormatInt(first.ResolvedBy.ID, 10) == g.conn.BotID}
		if first.Resolved && first.ResolvedBy != nil && strconv.FormatInt(first.ResolvedBy.ID, 10) != g.conn.BotID {
			t.ResolvedBy = first.ResolvedBy.Username
			ok, seen := g.trusted[first.ResolvedBy.ID]
			if !seen {
				lvl, _ := g.c.AccessLevel(ctx, g.conn.RepoID, first.ResolvedBy.ID)
				ok = lvl >= 30
				g.trusted[first.ResolvedBy.ID] = ok
			}
			t.ResolvedByHuman = ok
		}
		out = append(out, t)
	}
	return out, nil
}

func (g *gitlabProvider) PostComments(ctx context.Context, summary string, comments []scm.Comment) error {
	var firstErr error
	for _, c := range comments {
		if err := g.c.CreateDiffDiscussion(ctx, g.conn.RepoID, g.iid, g.mr, c.Path, c.Line, c.Body); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	_ = g.c.CreateNote(ctx, g.conn.RepoID, g.iid, summary)
	return firstErr
}

func (g *gitlabProvider) Reply(ctx context.Context, t scm.Thread, body string) error {
	return g.c.Reply(ctx, g.conn.RepoID, g.iid, t.ID, body)
}

func (g *gitlabProvider) Resolve(ctx context.Context, t scm.Thread) error {
	return g.c.SetResolved(ctx, g.conn.RepoID, g.iid, t.ID, true)
}

// ======================= Bitbucket =======================

// POST /api/webhooks/bitbucket/{id}
func (a *API) bitbucketWebhook(w http.ResponseWriter, r *http.Request) {
	conn := a.connByID(r.PathValue("id"))
	if conn == nil || conn.Provider != "bitbucket" {
		writeErr(w, 404, "unknown connection")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
	if err != nil {
		writeErr(w, 400, "could not read body")
		return
	}
	secret, err := a.open(conn.SecretEnc)
	if err != nil || bitbucket.VerifySignature(secret, body, r.Header.Get("X-Hub-Signature")) != nil {
		writeErr(w, 401, "invalid signature")
		return
	}
	var p struct {
		Actor       bitbucket.Account `json:"actor"`
		PullRequest struct {
			ID     int               `json:"id"`
			Title  string            `json:"title"`
			State  string            `json:"state"`
			Author bitbucket.Account `json:"author"`
			Source struct {
				Commit struct {
					Hash string `json:"hash"`
				} `json:"commit"`
			} `json:"source"`
			Links struct {
				HTML struct {
					Href string `json:"href"`
				} `json:"html"`
			} `json:"links"`
			Reviewers []bitbucket.Account `json:"reviewers"`
		} `json:"pullrequest"`
		Comment bitbucket.Comment `json:"comment"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		writeErr(w, 400, "invalid payload")
		return
	}
	a.touchConn(conn.ID)
	event := r.Header.Get("X-Event-Key")
	result := "ignored"
	pr := p.PullRequest
	isBot := conn.BotID != "" && p.Actor.UUID == conn.BotID
	switch event {
	case "pullrequest:created", "pullrequest:updated":
		if pr.State != "" && pr.State != "OPEN" {
			break
		}
		trigger := triggerAuto
		if a.reviewMode(conn.OrgID) == reviewOnDemand {
			botReviewer := false
			for _, r := range pr.Reviewers {
				botReviewer = botReviewer || (conn.BotID != "" && r.UUID == conn.BotID)
			}
			if !botReviewer {
				result = "on-demand mode: add BugSentry as a reviewer or comment /bugsentry review"
				break
			}
			// Bitbucket doesn't say what changed, so review each new commit once
			if a.alreadyReviewed("bitbucket", conn.ID, conn.Repo, pr.ID, pr.Source.Commit.Hash) {
				result = "already reviewed this commit"
				break
			}
			trigger = triggerReviewer
		}
		scan := a.newPRScan(store.PRScan{Provider: "bitbucket", ConnectionID: conn.ID, OrgID: conn.OrgID, Repo: conn.Repo, Number: pr.ID,
			Title: pr.Title, Author: pr.Author.DisplayName, URL: pr.Links.HTML.Href, HeadSHA: pr.Source.Commit.Hash, Trigger: trigger})
		prov, err := a.newBitbucketProvider(conn, pr.ID, pr.Source.Commit.Hash, pr.Links.HTML.Href)
		if err != nil {
			a.finishPRScan(scan.ID, func(x *store.PRScan) { x.Status, x.Error = "failed", err.Error() })
			result = "error"
			break
		}
		a.startReview(prov, scan)
		result = "scan started " + scan.ID
	case "pullrequest:comment_created":
		if scm.IsReviewRequest(p.Comment.Content.Raw) && p.Comment.Parent == nil && !isBot && (pr.State == "" || pr.State == "OPEN") {
			by := p.Actor.DisplayName
			s := store.PRScan{Provider: "bitbucket", ConnectionID: conn.ID, OrgID: conn.OrgID, Repo: conn.Repo, Number: pr.ID,
				Title: pr.Title, Author: pr.Author.DisplayName, URL: pr.Links.HTML.Href, HeadSHA: pr.Source.Commit.Hash,
				Trigger: triggerCommand, RequestedBy: by}
			a.bg.Add(1)
			go func() {
				defer a.bg.Done()
				a.bitbucketRequestedReview(conn, s)
			}()
			result = "review requested"
			break
		}
		cmd, ok := scm.ParseCommand(p.Comment.Content.Raw)
		if !ok || p.Comment.Parent == nil || isBot {
			break
		}
		parentID, by, prID := p.Comment.Parent.ID, p.Actor.DisplayName, pr.ID
		a.bg.Add(1)
		go func() {
			defer a.bg.Done()
			a.bitbucketCommand(conn, prID, parentID, by, pr.Links.HTML.Href, cmd)
		}()
		result = "command " + cmd.Action
	case "pullrequest:comment_resolved", "pullrequest:comment_reopened":
		fp := scm.FingerprintOf(p.Comment.Content.Raw)
		if fp == "" || isBot {
			break
		}
		if !conn.Private {
			result = "public repository: dismissals by resolution are not trusted"
			break
		}
		_ = a.st.Write(func(db *store.DB) error {
			if event == "pullrequest:comment_resolved" {
				if addSuppression(db, store.Suppression{OrgID: conn.OrgID, Fingerprint: fp, Reason: "thread resolved", Source: "bitbucket", By: p.Actor.DisplayName, Link: pr.Links.HTML.Href}) {
					result = "triage updated (resolved)"
				}
			} else if removeSuppression(db, conn.OrgID, fp) {
				result = "triage updated (reopened)"
			}
			return nil
		})
	}
	log.Printf("bitbucket webhook %s %s -> %s", conn.Repo, event, result)
	writeJSON(w, http.StatusAccepted, map[string]string{"result": result})
}

// bitbucketRequestedReview reviews a pull request someone asked for with a
// comment. Bitbucket doesn't report commenters' permissions, so like triage
// commands this is accepted only on private repositories.
func (a *API) bitbucketRequestedReview(conn *store.SCMConnection, s store.PRScan) {
	prov, err := a.newBitbucketProvider(conn, s.Number, s.HeadSHA, s.URL)
	if err != nil {
		return
	}
	if !conn.Private {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = prov.c.PostComment(ctx, s.Number, "BugSentry only accepts review requests on private repositories, because Bitbucket doesn't tell us whether commenters can write to a public one.", "", 0, 0)
		return
	}
	a.runReview(prov, a.newPRScan(s))
}

func (a *API) bitbucketCommand(conn *store.SCMConnection, prID int, parentID int64, by, link string, cmd scm.Command) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := a.bitbucketClient(conn)
	if err != nil {
		return
	}
	parent, err := c.GetComment(ctx, prID, parentID)
	fp := scm.FingerprintOf(parent.Content.Raw)
	if err != nil || fp == "" {
		return
	}
	if !conn.Private {
		_, _ = c.PostComment(ctx, prID, "BugSentry only accepts triage commands on private repositories, because Bitbucket doesn't tell us whether commenters can write to a public one.", "", 0, parentID)
		return
	}
	reply := a.applyCommand(conn.OrgID, "bitbucket", fp, cmd, by, link)
	_, _ = c.PostComment(ctx, prID, reply, "", 0, parentID)
	if cmd.Action != "reopen" {
		_ = c.Resolve(ctx, prID, parentID)
	}
}

type bitbucketProvider struct {
	a    *API
	c    *bitbucket.Client
	conn *store.SCMConnection
	id   int
	sha  string
	link string
}

func (a *API) newBitbucketProvider(conn *store.SCMConnection, id int, sha, link string) (*bitbucketProvider, error) {
	c, err := a.bitbucketClient(conn)
	if err != nil {
		return nil, err
	}
	return &bitbucketProvider{a: a, c: c, conn: conn, id: id, sha: sha, link: link}, nil
}

func (b *bitbucketProvider) Name() string { return "bitbucket" }

func (b *bitbucketProvider) ChangedFiles(ctx context.Context) ([]scm.ChangedFile, error) {
	diff, err := b.c.Diff(ctx, b.id)
	if err != nil {
		return nil, err
	}
	files := scm.SplitUnifiedDiff(diff)
	if len(files) > maxPRFiles {
		files = files[:maxPRFiles]
	}
	return files, nil
}

func (b *bitbucketProvider) FileContent(ctx context.Context, path string) (string, error) {
	return b.c.Src(ctx, b.sha, path)
}

func (b *bitbucketProvider) StartStatus(ctx context.Context) error {
	return b.c.SetBuildStatus(ctx, b.sha, "INPROGRESS", "BUGSENTRY", checkName, "Scanning changed files…", b.a.appBase()+"/integrations")
}

func (b *bitbucketProvider) FinishStatus(ctx context.Context, conclusion, title, _ string, _ []scm.Annotation) error {
	state := "SUCCESSFUL"
	if conclusion == "failure" {
		state = "FAILED"
	}
	return b.c.SetBuildStatus(ctx, b.sha, state, "BUGSENTRY", checkName, title, b.a.appBase()+"/integrations")
}

func (b *bitbucketProvider) Threads(ctx context.Context) ([]scm.Thread, error) {
	cs, err := b.c.Comments(ctx, b.id)
	if err != nil {
		return nil, err
	}
	var out []scm.Thread
	for _, c := range cs {
		if c.Deleted || c.Parent != nil {
			continue
		}
		fp := scm.FingerprintOf(c.Content.Raw)
		if fp == "" || (b.conn.BotID != "" && c.User.UUID != b.conn.BotID) {
			continue
		}
		t := scm.Thread{ID: strconv.FormatInt(c.ID, 10), CommentID: strconv.FormatInt(c.ID, 10), Fingerprint: fp, Resolved: c.Resolution != nil,
			ResolvedByBot: c.Resolution != nil && c.Resolution.User.UUID == b.conn.BotID}
		if c.Resolution != nil && c.Resolution.User.UUID != b.conn.BotID {
			t.ResolvedBy = c.Resolution.User.DisplayName
			t.ResolvedByHuman = b.conn.Private
		}
		out = append(out, t)
	}
	return out, nil
}

func (b *bitbucketProvider) PostComments(ctx context.Context, summary string, comments []scm.Comment) error {
	var firstErr error
	for _, c := range comments {
		posted, err := b.c.PostComment(ctx, b.id, c.Body, c.Path, c.Line, 0)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		// learn the bot identity from our own comment when /user wasn't available
		if b.conn.BotID == "" && posted.User.UUID != "" {
			b.conn.BotID = posted.User.UUID
			_ = b.a.st.Write(func(db *store.DB) error {
				for _, x := range db.SCMConnections {
					if x.ID == b.conn.ID {
						x.BotID, x.BotName = posted.User.UUID, posted.User.DisplayName
					}
				}
				return nil
			})
		}
	}
	_, _ = b.c.PostComment(ctx, b.id, summary, "", 0, 0)
	return firstErr
}

func (b *bitbucketProvider) Reply(ctx context.Context, t scm.Thread, body string) error {
	id, _ := strconv.ParseInt(t.ID, 10, 64)
	_, err := b.c.PostComment(ctx, b.id, body, "", 0, id)
	return err
}

func (b *bitbucketProvider) Resolve(ctx context.Context, t scm.Thread) error {
	id, _ := strconv.ParseInt(t.ID, 10, 64)
	return b.c.Resolve(ctx, b.id, id)
}
