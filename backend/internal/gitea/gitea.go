// Package gitea is a minimal Gitea / Forgejo REST v1 client for pull-request
// reviews, authenticated with an access token. Forgejo (and Codeberg) keep
// Gitea's API, so the same client serves both.
package gitea

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Client talks to one repository.
type Client struct {
	BaseURL string // e.g. https://gitea.example.com (no /api/v1 suffix)
	Token   string
	Owner   string
	Repo    string
	HTTP    *http.Client
}

// APIError is a non-2xx response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("gitea: %d %s", e.Status, e.Message) }

func (c *Client) api() string { return strings.TrimRight(c.BaseURL, "/") + "/api/v1" }

func (c *Client) repoPath() string {
	return c.api() + "/repos/" + url.PathEscape(c.Owner) + "/" + url.PathEscape(c.Repo)
}

func (c *Client) do(ctx context.Context, method, fullURL string, body any) ([]byte, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, fullURL, rdr)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "token "+c.Token)
	r.Header.Set("User-Agent", "BugSentry")
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(r)
	if err != nil {
		return nil, fmt.Errorf("gitea: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Message == "" {
			e.Message = http.StatusText(res.StatusCode)
		}
		return nil, &APIError{res.StatusCode, e.Message}
	}
	return raw, nil
}

func (c *Client) json(ctx context.Context, method, fullURL string, body, out any) error {
	raw, err := c.do(ctx, method, fullURL, body)
	if err != nil {
		return err
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// User is a Gitea user.
type User struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

// CurrentUser returns the token's user.
func (c *Client) CurrentUser(ctx context.Context) (User, error) {
	var u User
	err := c.json(ctx, http.MethodGet, c.api()+"/user", nil, &u)
	return u, err
}

// Repository is a repository's metadata.
type Repository struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
	HTMLURL  string `json:"html_url"`
	Private  bool   `json:"private"`
}

// GetRepo fetches the repository.
func (c *Client) GetRepo(ctx context.Context) (Repository, error) {
	var r Repository
	err := c.json(ctx, http.MethodGet, c.repoPath(), nil, &r)
	return r, err
}

// CreateHook registers a webhook for pull-request events.
func (c *Client) CreateHook(ctx context.Context, hookURL, secret string) (string, error) {
	var out struct {
		ID int64 `json:"id"`
	}
	err := c.json(ctx, http.MethodPost, c.repoPath()+"/hooks", map[string]any{
		"type": "gitea", "active": true,
		"config": map[string]string{"url": hookURL, "content_type": "json", "secret": secret},
		"events": []string{"pull_request", "pull_request_sync", "pull_request_comment", "pull_request_review_request"},
	}, &out)
	return strconv.FormatInt(out.ID, 10), err
}

// DeleteHook removes a webhook.
func (c *Client) DeleteHook(ctx context.Context, id string) error {
	_, err := c.do(ctx, http.MethodDelete, c.repoPath()+"/hooks/"+url.PathEscape(id), nil)
	return err
}

// PullRequest is a pull request's metadata.
type PullRequest struct {
	Number             int    `json:"number"`
	Title              string `json:"title"`
	HTMLURL            string `json:"html_url"`
	State              string `json:"state"` // open | closed
	User               User   `json:"user"`
	RequestedReviewers []User `json:"requested_reviewers"`
	Head               struct {
		SHA string `json:"sha"`
	} `json:"head"`
}

// HasReviewer reports whether a user was requested as a reviewer.
func (p PullRequest) HasReviewer(login string) bool {
	for _, r := range p.RequestedReviewers {
		if login != "" && strings.EqualFold(r.Login, login) {
			return true
		}
	}
	return false
}

// GetPR fetches a pull request.
func (c *Client) GetPR(ctx context.Context, n int) (PullRequest, error) {
	var p PullRequest
	err := c.json(ctx, http.MethodGet, fmt.Sprintf("%s/pulls/%d", c.repoPath(), n), nil, &p)
	return p, err
}

// Diff returns the pull request's unified diff.
func (c *Client) Diff(ctx context.Context, n int) (string, error) {
	raw, err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/pulls/%d.diff", c.repoPath(), n), nil)
	return string(raw), err
}

// Raw returns a file's content at a ref.
func (c *Client) Raw(ctx context.Context, ref, path string) (string, error) {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	raw, err := c.do(ctx, http.MethodGet, c.repoPath()+"/raw/"+strings.Join(segs, "/")+"?ref="+url.QueryEscape(ref), nil)
	return string(raw), err
}

// SetStatus sets a commit status (pending | success | failure | error).
func (c *Client) SetStatus(ctx context.Context, sha, state, context_, description, target string) error {
	if len(description) > 255 {
		description = description[:255]
	}
	_, err := c.do(ctx, http.MethodPost, c.repoPath()+"/statuses/"+url.PathEscape(sha), map[string]string{
		"state": state, "context": context_, "description": description, "target_url": target,
	})
	return err
}

// ReviewComment is an inline comment to add with a review.
type ReviewComment struct {
	Path        string `json:"path"`
	Body        string `json:"body"`
	NewPosition int    `json:"new_position"`
}

// CreateReview posts a review (event COMMENT) with inline comments.
func (c *Client) CreateReview(ctx context.Context, n int, commitID, body string, comments []ReviewComment) error {
	_, err := c.do(ctx, http.MethodPost, fmt.Sprintf("%s/pulls/%d/reviews", c.repoPath(), n), map[string]any{
		"commit_id": commitID, "body": body, "event": "COMMENT", "comments": comments,
	})
	return err
}

// Comment is an inline review comment.
type Comment struct {
	ID       int64  `json:"id"`
	Body     string `json:"body"`
	Path     string `json:"path"`
	User     User   `json:"user"`
	Resolver *User  `json:"resolver"`
}

// ReviewComments lists inline comments across the pull request's reviews.
func (c *Client) ReviewComments(ctx context.Context, n int) ([]Comment, error) {
	var reviews []struct {
		ID int64 `json:"id"`
	}
	if err := c.json(ctx, http.MethodGet, fmt.Sprintf("%s/pulls/%d/reviews?limit=50", c.repoPath(), n), nil, &reviews); err != nil {
		return nil, err
	}
	var out []Comment
	for _, r := range reviews {
		var cs []Comment
		if err := c.json(ctx, http.MethodGet, fmt.Sprintf("%s/pulls/%d/reviews/%d/comments", c.repoPath(), n, r.ID), nil, &cs); err != nil {
			return nil, err
		}
		out = append(out, cs...)
	}
	return out, nil
}

// CreateIssueComment posts on the pull request's conversation.
func (c *Client) CreateIssueComment(ctx context.Context, n int, body string) error {
	_, err := c.do(ctx, http.MethodPost, fmt.Sprintf("%s/issues/%d/comments", c.repoPath(), n), map[string]string{"body": body})
	return err
}

// IssueComment is a comment on the pull request's conversation.
type IssueComment struct {
	ID   int64  `json:"id"`
	Body string `json:"body"`
	User User   `json:"user"`
}

// IssueComments lists the pull request's conversation comments.
func (c *Client) IssueComments(ctx context.Context, n int) ([]IssueComment, error) {
	var out []IssueComment
	for page := 1; page <= 20; page++ {
		var batch []IssueComment
		if err := c.json(ctx, http.MethodGet, fmt.Sprintf("%s/issues/%d/comments?page=%d&limit=50", c.repoPath(), n, page), nil, &batch); err != nil {
			return nil, err
		}
		out = append(out, batch...)
		if len(batch) < 50 {
			break
		}
	}
	return out, nil
}

// CanWrite reports whether a user has write access to the repository.
func (c *Client) CanWrite(ctx context.Context, login string) bool {
	var out struct {
		Permission string `json:"permission"`
	}
	if err := c.json(ctx, http.MethodGet, c.repoPath()+"/collaborators/"+url.PathEscape(login)+"/permission", nil, &out); err != nil {
		return false
	}
	switch out.Permission {
	case "write", "admin", "owner":
		return true
	}
	return false
}

// ErrBadSignature means signature verification failed.
var ErrBadSignature = errors.New("invalid gitea webhook signature")

// VerifySignature checks X-Gitea-Signature / X-Forgejo-Signature (hex HMAC-SHA256 of the body).
func VerifySignature(secret string, body []byte, header string) error {
	header = strings.TrimPrefix(header, "sha256=")
	if header == "" || secret == "" {
		return ErrBadSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	if !hmac.Equal([]byte(strings.ToLower(header)), []byte(hex.EncodeToString(mac.Sum(nil)))) {
		return ErrBadSignature
	}
	return nil
}

// Sign returns a signature header value (tests and tooling).
func Sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}
