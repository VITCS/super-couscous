// Package github is a minimal GitHub App client for BugSentry's pull-request
// integration: app JWTs, installation tokens, PR files, file contents,
// check runs, review comments and webhook signature verification.
package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultAPI is GitHub.com's REST API.
const DefaultAPI = "https://api.github.com"

// App authenticates as a GitHub App.
type App struct {
	ID      int64
	Key     *rsa.PrivateKey
	BaseURL string
	HTTP    *http.Client

	mu     sync.Mutex
	tokens map[int64]cachedToken
}

type cachedToken struct {
	token   string
	expires time.Time
}

// ParsePrivateKey reads a PEM RSA key (PKCS#1 as GitHub issues, or PKCS#8).
func ParsePrivateKey(pemData []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemData)
	if block == nil {
		return nil, errors.New("github app private key: no PEM block found")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("github app private key: %w", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("github app private key is not RSA")
	}
	return rk, nil
}

// NewApp builds an App client.
func NewApp(id int64, key *rsa.PrivateKey, baseURL string) *App {
	if baseURL == "" {
		baseURL = DefaultAPI
	}
	return &App{ID: id, Key: key, BaseURL: strings.TrimRight(baseURL, "/"), HTTP: &http.Client{Timeout: 30 * time.Second}, tokens: map[int64]cachedToken{}}
}

// JWT returns a short-lived RS256 app token (iat backdated 60s for clock skew).
func (a *App) JWT(now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{"iat": now.Add(-60 * time.Second).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": strconv.FormatInt(a.ID, 10)})
	signing := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

// APIError is a non-2xx GitHub response.
type APIError struct {
	Status  int
	Message string `json:"message"`
}

func (e *APIError) Error() string { return fmt.Sprintf("github: %d %s", e.Status, e.Message) }

func (a *App) do(ctx context.Context, method, path, auth string, body, out any, accept string) ([]byte, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.BaseURL+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "BugSentry")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := a.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		e := &APIError{Status: res.StatusCode}
		_ = json.Unmarshal(raw, e)
		return nil, e
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return nil, err
		}
	}
	return raw, nil
}

// Token returns a cached installation access token.
func (a *App) Token(ctx context.Context, installationID int64) (string, error) {
	a.mu.Lock()
	if t, ok := a.tokens[installationID]; ok && time.Until(t.expires) > 5*time.Minute {
		a.mu.Unlock()
		return t.token, nil
	}
	a.mu.Unlock()
	jwt, err := a.JWT(time.Now())
	if err != nil {
		return "", err
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if _, err := a.do(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", installationID), "Bearer "+jwt, nil, &out, ""); err != nil {
		return "", err
	}
	if out.ExpiresAt.IsZero() {
		out.ExpiresAt = time.Now().Add(time.Hour)
	}
	a.mu.Lock()
	a.tokens[installationID] = cachedToken{out.Token, out.ExpiresAt}
	a.mu.Unlock()
	return out.Token, nil
}

// Installation describes an app installation.
type Installation struct {
	ID      int64 `json:"id"`
	Account struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"account"`
	CreatedAt time.Time `json:"created_at"`
}

// GetInstallation fetches an installation of this app (proves it exists and belongs to the app).
func (a *App) GetInstallation(ctx context.Context, id int64) (*Installation, error) {
	jwt, err := a.JWT(time.Now())
	if err != nil {
		return nil, err
	}
	var out Installation
	if _, err := a.do(ctx, http.MethodGet, fmt.Sprintf("/app/installations/%d", id), "Bearer "+jwt, nil, &out, ""); err != nil {
		return nil, err
	}
	return &out, nil
}

// Repo is "owner/name".
type Repo struct{ Owner, Name string }

// ParseRepo splits "owner/name".
func ParseRepo(full string) (Repo, error) {
	o, n, ok := strings.Cut(full, "/")
	if !ok || o == "" || n == "" || strings.Contains(n, "/") {
		return Repo{}, fmt.Errorf("invalid repository %q", full)
	}
	return Repo{o, n}, nil
}

func (r Repo) path() string {
	return "/repos/" + url.PathEscape(r.Owner) + "/" + url.PathEscape(r.Name)
}

// Inst is an installation-scoped client.
type Inst struct {
	app   *App
	token string
}

// Installation returns a client authenticated as the installation.
func (a *App) Installation(ctx context.Context, id int64) (*Inst, error) {
	t, err := a.Token(ctx, id)
	if err != nil {
		return nil, err
	}
	return &Inst{app: a, token: t}, nil
}

func (c *Inst) do(ctx context.Context, method, path string, body, out any) error {
	_, err := c.app.do(ctx, method, path, "token "+c.token, body, out, "")
	return err
}

// Repos lists repositories the installation can access ("owner/name").
func (c *Inst) Repos(ctx context.Context) ([]string, error) {
	var names []string
	for page := 1; page < 20; page++ {
		var out struct {
			Repositories []struct {
				FullName string `json:"full_name"`
			} `json:"repositories"`
		}
		if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/installation/repositories?per_page=100&page=%d", page), nil, &out); err != nil {
			return nil, err
		}
		for _, r := range out.Repositories {
			names = append(names, r.FullName)
		}
		if len(out.Repositories) < 100 {
			break
		}
	}
	return names, nil
}

// Pull is a pull request's metadata.
type Pull struct {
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
}

// GetPull fetches a pull request.
func (c *Inst) GetPull(ctx context.Context, r Repo, number int) (Pull, error) {
	var p Pull
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/pulls/%d", r.path(), number), nil, &p)
	return p, err
}

// CreateIssueComment posts a comment on a pull request's conversation.
func (c *Inst) CreateIssueComment(ctx context.Context, r Repo, number int, body string) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("%s/issues/%d/comments", r.path(), number), map[string]string{"body": body}, nil)
}

// React adds a reaction (e.g. "eyes") to a conversation comment.
func (c *Inst) React(ctx context.Context, r Repo, commentID int64, content string) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("%s/issues/comments/%d/reactions", r.path(), commentID), map[string]string{"content": content}, nil)
}

// PRFile is one changed file in a pull request.
type PRFile struct {
	Filename string `json:"filename"`
	Status   string `json:"status"` // added | modified | removed | renamed | ...
	Patch    string `json:"patch"`
	Changes  int    `json:"changes"`
}

// PullFiles lists changed files (paginated, up to maxFiles).
func (c *Inst) PullFiles(ctx context.Context, r Repo, number, maxFiles int) ([]PRFile, error) {
	var all []PRFile
	for page := 1; len(all) < maxFiles; page++ {
		var batch []PRFile
		if err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/pulls/%d/files?per_page=100&page=%d", r.path(), number, page), nil, &batch); err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < 100 {
			break
		}
	}
	if len(all) > maxFiles {
		all = all[:maxFiles]
	}
	return all, nil
}

// FileContent returns a file's raw content at ref.
func (c *Inst) FileContent(ctx context.Context, r Repo, path, ref string) (string, error) {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	raw, err := c.app.do(ctx, http.MethodGet, r.path()+"/contents/"+strings.Join(segs, "/")+"?ref="+url.QueryEscape(ref), "token "+c.token, nil, nil, "application/vnd.github.raw+json")
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// Annotation is a check-run line annotation.
type Annotation struct {
	Path            string `json:"path"`
	StartLine       int    `json:"start_line"`
	EndLine         int    `json:"end_line"`
	AnnotationLevel string `json:"annotation_level"` // notice | warning | failure
	Title           string `json:"title"`
	Message         string `json:"message"`
}

// CreateCheckRun starts an in-progress check run and returns its id.
func (c *Inst) CreateCheckRun(ctx context.Context, r Repo, name, headSHA, detailsURL string) (int64, error) {
	body := map[string]any{"name": name, "head_sha": headSHA, "status": "in_progress", "started_at": time.Now().UTC().Format(time.RFC3339)}
	if detailsURL != "" {
		body["details_url"] = detailsURL
	}
	var out struct {
		ID int64 `json:"id"`
	}
	err := c.do(ctx, http.MethodPost, r.path()+"/check-runs", body, &out)
	return out.ID, err
}

// CompleteCheckRun finishes a check run; annotations are sent 50 per request (GitHub's limit).
func (c *Inst) CompleteCheckRun(ctx context.Context, r Repo, id int64, conclusion, title, summary string, anns []Annotation) error {
	path := fmt.Sprintf("%s/check-runs/%d", r.path(), id)
	for i := 0; ; i += 50 {
		end := min(i+50, len(anns))
		batch := []Annotation{}
		if i < len(anns) {
			batch = anns[i:end]
		}
		body := map[string]any{"output": map[string]any{"title": title, "summary": summary, "annotations": batch}}
		last := end >= len(anns)
		if last {
			body["status"] = "completed"
			body["conclusion"] = conclusion
			body["completed_at"] = time.Now().UTC().Format(time.RFC3339)
		}
		if err := c.do(ctx, http.MethodPatch, path, body, nil); err != nil {
			return err
		}
		if last {
			return nil
		}
	}
}

// ReviewComment is an inline comment in a review.
type ReviewComment struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Side string `json:"side"`
	Body string `json:"body"`
}

// ExistingComments returns the bodies of review comments already on the PR.
func (c *Inst) ExistingComments(ctx context.Context, r Repo, number int) ([]string, error) {
	var bodies []string
	for page := 1; page < 20; page++ {
		var batch []struct {
			Body string `json:"body"`
		}
		if err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/pulls/%d/comments?per_page=100&page=%d", r.path(), number, page), nil, &batch); err != nil {
			return nil, err
		}
		for _, b := range batch {
			bodies = append(bodies, b.Body)
		}
		if len(batch) < 100 {
			break
		}
	}
	return bodies, nil
}

// CreateReview posts a COMMENT review with inline comments.
func (c *Inst) CreateReview(ctx context.Context, r Repo, number int, commitID, body string, comments []ReviewComment) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("%s/pulls/%d/reviews", r.path(), number),
		map[string]any{"commit_id": commitID, "body": body, "event": "COMMENT", "comments": comments}, nil)
}

// ---------------- webhooks ----------------

// ErrBadSignature means a webhook failed X-Hub-Signature-256 verification.
var ErrBadSignature = errors.New("invalid github webhook signature")

// VerifySignature checks X-Hub-Signature-256 ("sha256=<hex hmac>").
func VerifySignature(secret string, body []byte, header string) error {
	got, ok := strings.CutPrefix(header, "sha256=")
	if !ok || secret == "" {
		return ErrBadSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(got), []byte(want)) {
		return ErrBadSignature
	}
	return nil
}

// Sign returns the X-Hub-Signature-256 header value for body (tests and tooling).
func Sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// ---------------- diffs ----------------

// AddedLines returns the new-file line numbers added by a unified-diff patch.
// Review comments and findings are limited to these lines.
func AddedLines(patch string) map[int]bool {
	out := map[int]bool{}
	line := 0
	for _, l := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(l, "@@"):
			// @@ -a,b +c,d @@
			if i := strings.Index(l, "+"); i >= 0 {
				rest := l[i+1:]
				if j := strings.IndexAny(rest, ", "); j >= 0 {
					rest = rest[:j]
				}
				n, _ := strconv.Atoi(rest)
				line = n
			}
		case strings.HasPrefix(l, "+"):
			out[line] = true
			line++
		case strings.HasPrefix(l, "-"):
			// removed line: not in the new file
		case strings.HasPrefix(l, `\`):
			// "\ No newline at end of file"
		default:
			line++
		}
	}
	return out
}

// ---------------- review threads (GraphQL) ----------------

func (a *App) graphqlURL() string {
	if strings.HasSuffix(a.BaseURL, "/api/v3") { // GitHub Enterprise Server
		return strings.TrimSuffix(a.BaseURL, "/v3") + "/graphql"
	}
	return a.BaseURL + "/graphql"
}

func (c *Inst) graphql(ctx context.Context, query string, vars map[string]any, out any) error {
	var env struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	path := strings.TrimPrefix(c.app.graphqlURL(), c.app.BaseURL)
	if _, err := c.app.do(ctx, http.MethodPost, path, "token "+c.token, map[string]any{"query": query, "variables": vars}, &env, ""); err != nil {
		return err
	}
	if len(env.Errors) > 0 {
		return fmt.Errorf("github graphql: %s", env.Errors[0].Message)
	}
	return json.Unmarshal(env.Data, out)
}

// ReviewThread is a pull-request review thread.
type ReviewThread struct {
	ID         string
	Resolved   bool
	ResolvedBy string
	CommentID  int64
	Body       string
	Author     string
}

const threadsQuery = `query($owner:String!,$name:String!,$number:Int!,$after:String){repository(owner:$owner,name:$name){pullRequest(number:$number){reviewThreads(first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{id isResolved resolvedBy{login} comments(first:1){nodes{databaseId body author{login}}}}}}}}`

// ReviewThreads lists the PR's review threads with their first comment.
func (c *Inst) ReviewThreads(ctx context.Context, r Repo, number int) ([]ReviewThread, error) {
	var out []ReviewThread
	var after any
	for page := 0; page < 20; page++ {
		var res struct {
			Repository struct {
				PullRequest struct {
					ReviewThreads struct {
						PageInfo struct {
							HasNextPage bool   `json:"hasNextPage"`
							EndCursor   string `json:"endCursor"`
						} `json:"pageInfo"`
						Nodes []struct {
							ID         string `json:"id"`
							IsResolved bool   `json:"isResolved"`
							ResolvedBy *struct {
								Login string `json:"login"`
							} `json:"resolvedBy"`
							Comments struct {
								Nodes []struct {
									DatabaseID int64  `json:"databaseId"`
									Body       string `json:"body"`
									Author     *struct {
										Login string `json:"login"`
									} `json:"author"`
								} `json:"nodes"`
							} `json:"comments"`
						} `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		}
		if err := c.graphql(ctx, threadsQuery, map[string]any{"owner": r.Owner, "name": r.Name, "number": number, "after": after}, &res); err != nil {
			return nil, err
		}
		rt := res.Repository.PullRequest.ReviewThreads
		for _, n := range rt.Nodes {
			t := ReviewThread{ID: n.ID, Resolved: n.IsResolved}
			if n.ResolvedBy != nil {
				t.ResolvedBy = n.ResolvedBy.Login
			}
			if len(n.Comments.Nodes) > 0 {
				first := n.Comments.Nodes[0]
				t.CommentID, t.Body = first.DatabaseID, first.Body
				if first.Author != nil {
					t.Author = first.Author.Login
				}
			}
			out = append(out, t)
		}
		if !rt.PageInfo.HasNextPage {
			break
		}
		after = rt.PageInfo.EndCursor
	}
	return out, nil
}

// ResolveThread marks a review thread resolved.
func (c *Inst) ResolveThread(ctx context.Context, threadID string) error {
	var out any
	return c.graphql(ctx, `mutation($id:ID!){resolveReviewThread(input:{threadId:$id}){thread{id}}}`, map[string]any{"id": threadID}, &out)
}

// ReplyToComment replies in a review comment's thread.
func (c *Inst) ReplyToComment(ctx context.Context, r Repo, number int, commentID int64, body string) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("%s/pulls/%d/comments/%d/replies", r.path(), number, commentID), map[string]any{"body": body}, nil)
}

// GetComment returns a pull-request review comment's body.
func (c *Inst) GetComment(ctx context.Context, r Repo, id int64) (string, error) {
	var out struct {
		Body string `json:"body"`
	}
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/pulls/comments/%d", r.path(), id), nil, &out)
	return out.Body, err
}

// CanWrite reports whether a user has write (or higher) permission on the repo.
func (c *Inst) CanWrite(ctx context.Context, r Repo, user string) bool {
	var out struct {
		Permission string `json:"permission"`
	}
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/collaborators/%s/permission", r.path(), url.PathEscape(user)), nil, &out); err != nil {
		return false
	}
	switch out.Permission {
	case "admin", "maintain", "write":
		return true
	}
	return false
}
