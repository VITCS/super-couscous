package api

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/github"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

// Review modes: when BugSentry reviews a pull/merge request.
const (
	reviewAuto     = "auto"      // every PR, on open and on each push
	reviewOnDemand = "on_demand" // only when someone asks (comment, re-run, or adding BugSentry as a reviewer)
)

// Review triggers recorded on each PR scan.
const (
	triggerAuto     = "auto"
	triggerCommand  = "command"  // "/bugsentry review" comment
	triggerRerun    = "rerun"    // GitHub "Re-run" on the check
	triggerReviewer = "reviewer" // BugSentry's account was requested as a reviewer
)

const reviewDeniedMsg = "Only people with write access to this repository can request a BugSentry review."

// reviewMode returns the org's review mode.
func (a *API) reviewMode(orgID string) string {
	mode := reviewAuto
	a.st.Read(func(db *store.DB) {
		for _, o := range db.Orgs {
			if o.ID == orgID && o.ReviewMode == reviewOnDemand {
				mode = reviewOnDemand
			}
		}
	})
	return mode
}

// alreadyReviewed reports whether this exact commit of a PR was already
// reviewed (or is being reviewed), so reviewer-driven re-reviews skip pushes
// that changed nothing, like a title edit.
func (a *API) alreadyReviewed(provider, connID, repo string, number int, sha string) bool {
	found := false
	a.st.Read(func(db *store.DB) {
		for _, s := range db.PRScans {
			if s.Provider == provider && s.ConnectionID == connID && s.Repo == repo && s.Number == number && s.HeadSHA == sha &&
				(s.Status == "running" || s.Status == "completed") {
				found = true
			}
		}
	})
	return found
}

// GET /api/integrations/review-settings
func (a *API) getReviewSettings(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	writeJSON(w, 200, map[string]any{"mode": a.reviewMode(u.OrgID), "canManage": canManage(u)})
}

// PUT /api/integrations/review-settings {mode}
func (a *API) putReviewSettings(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireManager(w, r)
	if !ok {
		return
	}
	var in struct {
		Mode string `json:"mode"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if in.Mode != reviewAuto && in.Mode != reviewOnDemand {
		writeErr(w, 400, "mode must be auto or on_demand")
		return
	}
	_ = a.st.Write(func(db *store.DB) error {
		for _, o := range db.Orgs {
			if o.ID == u.OrgID {
				o.ReviewMode = in.Mode
			}
		}
		return nil
	})
	writeJSON(w, 200, map[string]any{"mode": in.Mode, "canManage": true})
}

// ---------- GitHub ----------

// reviewGitHubPull starts a review of a pull request by number, fetching its
// current head. Used by on-demand triggers, which don't carry the PR details.
func (a *API) reviewGitHubPull(orgID string, installationID int64, repoFull string, number int, trigger, by string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	prov, err := a.githubProvider(installationID, repoFull, number, "")
	if err != nil {
		log.Printf("github on-demand review %s#%d: %v", repoFull, number, err)
		return
	}
	pull, err := prov.gh.GetPull(ctx, prov.repo, number)
	if err != nil {
		log.Printf("github on-demand review %s#%d: get pull: %v", repoFull, number, err)
		return
	}
	if pull.State != "open" {
		return
	}
	prov.sha = pull.Head.SHA
	scan := a.newPRScan(store.PRScan{Provider: "github", OrgID: orgID, InstallationID: installationID, Repo: repoFull, Number: number,
		Title: pull.Title, Author: pull.User.Login, URL: pull.HTMLURL, HeadSHA: pull.Head.SHA, Trigger: trigger, RequestedBy: by})
	a.runReview(prov, scan) // already on a background goroutine
}

// githubReviewCommand handles "/bugsentry review" on a pull request's conversation.
func (a *API) githubReviewCommand(p ghPayload) string {
	if p.Action != "created" || p.Issue.PullRequest == nil || p.Comment.User.Type == "Bot" {
		return "ignored comment"
	}
	orgID := a.orgForInstallation(p.Installation.ID)
	if orgID == "" {
		return "installation not linked to a BugSentry team"
	}
	repo, err := github.ParseRepo(p.Repository.FullName)
	if err != nil {
		return "bad repository"
	}
	member := false
	switch p.Comment.AuthorAssociation {
	case "OWNER", "MEMBER", "COLLABORATOR":
		member = true
	}
	number, by, commentID := p.Issue.Number, p.Comment.User.Login, p.Comment.ID
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		inst, err := a.gh.App.Installation(ctx, p.Installation.ID)
		if err != nil {
			return
		}
		if !member && !inst.CanWrite(ctx, repo, by) {
			_ = inst.CreateIssueComment(ctx, repo, number, reviewDeniedMsg)
			return
		}
		_ = inst.React(ctx, repo, commentID, "eyes") // acknowledge; the check run follows
		a.reviewGitHubPull(orgID, p.Installation.ID, p.Repository.FullName, number, triggerCommand, by)
	}()
	return "review requested"
}

// githubRerun handles "Re-run" on BugSentry's check run or check suite.
func (a *API) githubRerun(p ghPayload, numbers []int, appID int64) string {
	if p.Action != "rerequested" {
		return "ignored action"
	}
	if appID != 0 && appID != a.gh.App.ID {
		return "not our check"
	}
	orgID := a.orgForInstallation(p.Installation.ID)
	if orgID == "" {
		return "installation not linked to a BugSentry team"
	}
	if len(numbers) == 0 {
		return "no pull request for this check"
	}
	for _, n := range numbers {
		a.bg.Add(1)
		go func(n int) {
			defer a.bg.Done()
			a.reviewGitHubPull(orgID, p.Installation.ID, p.Repository.FullName, n, triggerRerun, p.Sender.Login)
		}(n)
	}
	return "re-review started"
}
