// Package api exposes BugSentry over HTTP/JSON.
package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/mail"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

// API holds dependencies for the HTTP handlers.
type API struct {
	st     *store.Store
	secret []byte
	admins map[string]struct{}
	pay    PaymentsConfig
	appURL string
	gh     GitHubConfig
	scmc   SCMConfig
	bg     sync.WaitGroup // background work (PR scans); tests wait on it
	mail   mail.Sender
}

// WithAppURL sets the public web URL used in invite links.
func (a *API) WithAppURL(u string) *API { a.appURL = strings.TrimRight(u, "/"); return a }

// WithMail enables outgoing email (invites).
func (a *API) WithMail(s mail.Sender) *API { a.mail = s; return a }

// New builds the API. adminEmails are granted platform-admin access.
func New(st *store.Store, secret []byte, adminEmails []string) *API {
	a := &API{st: st, secret: secret, admins: map[string]struct{}{}, mail: mail.Config{}, scmc: SCMConfig{BitbucketAPI: "https://api.bitbucket.org/2.0"}}
	for _, e := range adminEmails {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			a.admins[e] = struct{}{}
		}
	}
	return a
}

type ctxKey int

const userKey ctxKey = 0

// Handler returns the router.
func (a *API) Handler() http.Handler {
	m := http.NewServeMux()

	// public
	m.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	m.HandleFunc("POST /api/auth/signup", a.signup)
	m.HandleFunc("POST /api/auth/login", a.login)
	m.HandleFunc("POST /api/auth/logout", a.logout)
	m.HandleFunc("POST /api/auth/verify-email", a.verifyEmail)
	m.HandleFunc("POST /api/auth/forgot-password", a.forgotPassword)
	m.HandleFunc("POST /api/auth/reset-password", a.resetPassword)
	m.HandleFunc("POST /api/leads/{kind}", a.createLead)
	m.HandleFunc("POST /api/playground/run", a.playgroundRun)
	m.HandleFunc("GET /api/registry", a.registry)
	m.HandleFunc("GET /api/plans", a.listPlans)
	m.HandleFunc("POST /api/webhooks/dodo", a.dodoWebhook)
	m.HandleFunc("POST /api/webhooks/github", a.githubWebhook)
	m.HandleFunc("POST /api/webhooks/gitlab/{id}", a.gitlabWebhook)
	m.HandleFunc("POST /api/webhooks/bitbucket/{id}", a.bitbucketWebhook)
	m.HandleFunc("POST /api/webhooks/bitbucket-server/{id}", a.bbserverWebhook)
	m.HandleFunc("POST /api/webhooks/gitea/{id}", a.giteaWebhook)
	m.HandleFunc("GET /api/invites/{token}", a.getInvite)
	m.HandleFunc("POST /api/invites/{token}/accept", a.acceptInvite)

	// authenticated
	auth := func(h http.HandlerFunc) http.Handler { return a.requireAuth(h) }
	m.Handle("GET /api/me", auth(a.me))
	m.Handle("POST /api/auth/resend-verification", auth(a.resendVerification))
	m.Handle("POST /api/me/api-token", auth(a.rotateAPIToken))
	m.Handle("GET /api/dashboard", auth(a.dashboard))

	m.Handle("GET /api/projects", auth(a.listProjects))
	m.Handle("POST /api/projects", auth(a.createProject))
	m.Handle("POST /api/projects/sample", auth(a.createSample))
	m.Handle("GET /api/projects/{id}", auth(a.getProject))
	m.Handle("DELETE /api/projects/{id}", auth(a.deleteProject))
	m.Handle("POST /api/projects/{id}/files", auth(a.addFiles))
	m.Handle("POST /api/projects/{id}/upload", auth(a.uploadZip))
	m.Handle("GET /api/projects/{id}/file", auth(a.getFile))
	m.Handle("POST /api/projects/{id}/scan", auth(a.scanProject))
	m.Handle("GET /api/projects/{id}/scans", auth(a.listScans))

	m.Handle("GET /api/findings", auth(a.listFindings))
	m.Handle("GET /api/findings/{id}", auth(a.getFinding))
	m.Handle("POST /api/findings/{id}/triage", auth(a.triageFinding))
	m.Handle("POST /api/findings/{id}/apply-fix", auth(a.applyFix))

	m.Handle("GET /api/dependencies", auth(a.listDependencies))

	m.Handle("GET /api/rules", auth(a.listRules))
	m.Handle("POST /api/rules", auth(a.createRule))
	m.Handle("PUT /api/rules/{id}", auth(a.updateRule))
	m.Handle("DELETE /api/rules/{id}", auth(a.deleteRule))
	m.Handle("PUT /api/rules/{id}/mode", auth(a.setRuleMode))

	m.Handle("GET /api/memories", auth(a.listMemories))
	m.Handle("DELETE /api/memories/{id}", auth(a.deleteMemory))

	m.Handle("POST /api/cli/scan", auth(a.cliScan))
	m.Handle("POST /api/changes/scan", auth(a.scanChanges))

	m.Handle("GET /api/billing", auth(a.getBilling))
	m.Handle("POST /api/billing/change", auth(a.changePlan))
	m.Handle("POST /api/billing/resume", auth(a.resumePlan))
	m.Handle("POST /api/billing/portal", auth(a.billingPortal))

	m.Handle("GET /api/integrations/github", auth(a.githubStatus))
	m.Handle("POST /api/integrations/github/install", auth(a.githubInstallURL))
	m.Handle("POST /api/integrations/github/link", auth(a.githubLink))
	m.Handle("DELETE /api/integrations/github/installations/{id}", auth(a.githubUnlink))

	m.Handle("GET /api/integrations/scm", auth(a.listSCM))
	m.Handle("POST /api/integrations/scm", auth(a.createSCM))
	m.Handle("DELETE /api/integrations/scm/{id}", auth(a.deleteSCM))
	m.Handle("GET /api/integrations/review-settings", auth(a.getReviewSettings))
	m.Handle("PUT /api/integrations/review-settings", auth(a.putReviewSettings))
	m.Handle("GET /api/suppressions", auth(a.listSuppressions))
	m.Handle("DELETE /api/suppressions/{id}", auth(a.deleteSuppression))

	m.Handle("GET /api/team", auth(a.listMembers))
	m.Handle("POST /api/team/invites", auth(a.createInvite))
	m.Handle("POST /api/team/invites/{id}/resend", auth(a.resendInvite))
	m.Handle("DELETE /api/team/invites/{id}", auth(a.revokeInvite))
	m.Handle("PUT /api/team/members/{id}", auth(a.updateMember))
	m.Handle("DELETE /api/team/members/{id}", auth(a.removeMember))

	admin := func(h http.HandlerFunc) http.Handler { return a.requireAdmin(h) }
	m.Handle("GET /api/admin/overview", admin(a.adminOverview))
	m.Handle("GET /api/admin/orgs", admin(a.adminOrgs))
	m.Handle("PUT /api/admin/orgs/{id}/subscription", admin(a.adminUpdateSubscription))
	m.Handle("GET /api/admin/users", admin(a.adminUsers))
	m.Handle("GET /api/admin/leads", admin(a.adminLeads))
	m.Handle("GET /api/admin/usage", admin(a.adminUsage))
	m.Handle("GET /api/admin/invoices", admin(a.adminInvoices))

	return logRequests(limitBody(m))
}

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := int64(2 << 20)
		if strings.HasSuffix(r.URL.Path, "/upload") || strings.HasSuffix(r.URL.Path, "/files") || r.URL.Path == "/api/cli/scan" || r.URL.Path == "/api/changes/scan" {
			limit = 60 << 20
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (s *statusWriter) WriteHeader(c int) { s.code = c; s.ResponseWriter.WriteHeader(c) }

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: 200}
		next.ServeHTTP(sw, r)
		log.Printf("%s %s %d %s", r.Method, r.URL.Path, sw.code, time.Since(start).Round(time.Millisecond))
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return errors.New("request body too large")
		}
		return errors.New("invalid JSON body: " + err.Error())
	}
	return nil
}

func userFrom(r *http.Request) *store.User {
	u, _ := r.Context().Value(userKey).(*store.User)
	return u
}

// writeJSONBody writes v as JSON with status 200, keeping a Content-Type the caller set.
func writeJSONBody(w http.ResponseWriter, v any) {
	w.WriteHeader(200)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
