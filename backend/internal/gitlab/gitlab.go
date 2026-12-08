// Package gitlab is a minimal GitLab REST v4 client for merge-request reviews.
package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Client talks to one GitLab instance with a project/group access token.
type Client struct {
	BaseURL string // e.g. https://gitlab.com
	Token   string
	HTTP    *http.Client
}

// APIError is a non-2xx response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("gitlab: %d %s", e.Status, e.Message) }

func (c *Client) req(ctx context.Context, method, path string, body any) ([]byte, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+"/api/v4"+path, rdr)
	if err != nil {
		return nil, err
	}
	r.Header.Set("PRIVATE-TOKEN", c.Token)
	r.Header.Set("User-Agent", "BugSentry")
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(r)
	if err != nil {
		return nil, fmt.Errorf("gitlab: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var e struct {
			Message any    `json:"message"`
			Error   string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		msg := e.Error
		if msg == "" && e.Message != nil {
			msg = fmt.Sprint(e.Message)
		}
		return nil, &APIError{res.StatusCode, msg}
	}
	return raw, nil
}

func (c *Client) json(ctx context.Context, method, path string, body, out any) error {
	raw, err := c.req(ctx, method, path, body)
	if err != nil {
		return err
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func pid(project string) string { return url.PathEscape(project) }

// User is a GitLab user.
type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

// CurrentUser returns the token's user (the bot account for access tokens).
func (c *Client) CurrentUser(ctx context.Context) (User, error) {
	var u User
	err := c.json(ctx, http.MethodGet, "/user", nil, &u)
	return u, err
}

// Project describes a project.
type Project struct {
	ID                int64  `json:"id"`
	PathWithNamespace string `json:"path_with_namespace"`
	WebURL            string `json:"web_url"`
	Visibility        string `json:"visibility"`
}

// GetProject fetches a project by "group/name" or numeric id.
func (c *Client) GetProject(ctx context.Context, project string) (Project, error) {
	var p Project
	err := c.json(ctx, http.MethodGet, "/projects/"+pid(project), nil, &p)
	return p, err
}

// AccessLevel returns a user's effective access level on a project (0 if none).
func (c *Client) AccessLevel(ctx context.Context, project string, userID int64) (int, error) {
	var m struct {
		AccessLevel int `json:"access_level"`
	}
	err := c.json(ctx, http.MethodGet, fmt.Sprintf("/projects/%s/members/all/%d", pid(project), userID), nil, &m)
	var ae *APIError
	if err != nil && errors.As(err, &ae) && ae.Status == 404 {
		return 0, nil
	}
	return m.AccessLevel, err
}

// CreateHook registers a project webhook for merge requests and comments.
func (c *Client) CreateHook(ctx context.Context, project, hookURL, secret string) (int64, error) {
	var h struct {
		ID int64 `json:"id"`
	}
	err := c.json(ctx, http.MethodPost, "/projects/"+pid(project)+"/hooks", map[string]any{
		"url": hookURL, "token": secret, "merge_requests_events": true, "note_events": true, "push_events": false,
		"enable_ssl_verification": strings.HasPrefix(hookURL, "https://"),
	}, &h)
	return h.ID, err
}

// DeleteHook removes a project webhook.
func (c *Client) DeleteHook(ctx context.Context, project, hookID string) error {
	return c.json(ctx, http.MethodDelete, "/projects/"+pid(project)+"/hooks/"+url.PathEscape(hookID), nil, nil)
}

// MR is a merge request.
type MR struct {
	IID       int    `json:"iid"`
	Title     string `json:"title"`
	WebURL    string `json:"web_url"`
	SHA       string `json:"sha"`
	State     string `json:"state"`
	Author    User   `json:"author"`
	Reviewers []User `json:"reviewers"`
	DiffRefs  struct {
		BaseSHA  string `json:"base_sha"`
		HeadSHA  string `json:"head_sha"`
		StartSHA string `json:"start_sha"`
	} `json:"diff_refs"`
}

// GetMR fetches a merge request.
func (c *Client) GetMR(ctx context.Context, project string, iid int) (MR, error) {
	var m MR
	err := c.json(ctx, http.MethodGet, fmt.Sprintf("/projects/%s/merge_requests/%d", pid(project), iid), nil, &m)
	return m, err
}

// Diff is one file in a merge request.
type Diff struct {
	OldPath     string `json:"old_path"`
	NewPath     string `json:"new_path"`
	Diff        string `json:"diff"`
	DeletedFile bool   `json:"deleted_file"`
}

// MRDiffs lists a merge request's file diffs (paginated).
func (c *Client) MRDiffs(ctx context.Context, project string, iid, max int) ([]Diff, error) {
	var all []Diff
	for page := 1; len(all) < max; page++ {
		var batch []Diff
		if err := c.json(ctx, http.MethodGet, fmt.Sprintf("/projects/%s/merge_requests/%d/diffs?per_page=100&page=%d", pid(project), iid, page), nil, &batch); err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < 100 {
			break
		}
	}
	if len(all) > max {
		all = all[:max]
	}
	return all, nil
}

// RawFile returns a file's content at ref.
func (c *Client) RawFile(ctx context.Context, project, path, ref string) (string, error) {
	raw, err := c.req(ctx, http.MethodGet, fmt.Sprintf("/projects/%s/repository/files/%s/raw?ref=%s", pid(project), url.PathEscape(path), url.QueryEscape(ref)), nil)
	return string(raw), err
}

// SetStatus sets a commit status (pending, running, success, failed, canceled).
func (c *Client) SetStatus(ctx context.Context, project, sha, state, name, description, targetURL string) error {
	body := map[string]any{"state": state, "name": name, "description": truncate(description, 250)}
	if targetURL != "" {
		body["target_url"] = targetURL
	}
	return c.json(ctx, http.MethodPost, fmt.Sprintf("/projects/%s/statuses/%s", pid(project), url.PathEscape(sha)), body, nil)
}

// Note is a comment in a discussion.
type Note struct {
	ID         int64  `json:"id"`
	Body       string `json:"body"`
	Author     User   `json:"author"`
	Resolvable bool   `json:"resolvable"`
	Resolved   bool   `json:"resolved"`
	ResolvedBy *User  `json:"resolved_by"`
}

// Discussion is a merge-request thread.
type Discussion struct {
	ID    string `json:"id"`
	Notes []Note `json:"notes"`
}

// Discussions lists merge-request discussions.
func (c *Client) Discussions(ctx context.Context, project string, iid int) ([]Discussion, error) {
	var all []Discussion
	for page := 1; page < 50; page++ {
		var batch []Discussion
		if err := c.json(ctx, http.MethodGet, fmt.Sprintf("/projects/%s/merge_requests/%d/discussions?per_page=100&page=%d", pid(project), iid, page), nil, &batch); err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < 100 {
			break
		}
	}
	return all, nil
}

// GetDiscussion fetches one discussion.
func (c *Client) GetDiscussion(ctx context.Context, project string, iid int, id string) (Discussion, error) {
	var d Discussion
	err := c.json(ctx, http.MethodGet, fmt.Sprintf("/projects/%s/merge_requests/%d/discussions/%s", pid(project), iid, url.PathEscape(id)), nil, &d)
	return d, err
}

// CreateDiffDiscussion starts a thread on a new-file line.
func (c *Client) CreateDiffDiscussion(ctx context.Context, project string, iid int, mr MR, path string, line int, body string) error {
	return c.json(ctx, http.MethodPost, fmt.Sprintf("/projects/%s/merge_requests/%d/discussions", pid(project), iid), map[string]any{
		"body": body,
		"position": map[string]any{"position_type": "text", "base_sha": mr.DiffRefs.BaseSHA, "start_sha": mr.DiffRefs.StartSHA,
			"head_sha": mr.DiffRefs.HeadSHA, "new_path": path, "old_path": path, "new_line": line},
	}, nil)
}

// CreateNote posts a top-level merge-request comment.
func (c *Client) CreateNote(ctx context.Context, project string, iid int, body string) error {
	return c.json(ctx, http.MethodPost, fmt.Sprintf("/projects/%s/merge_requests/%d/notes", pid(project), iid), map[string]any{"body": body}, nil)
}

// Reply adds a note to a discussion.
func (c *Client) Reply(ctx context.Context, project string, iid int, discussionID, body string) error {
	return c.json(ctx, http.MethodPost, fmt.Sprintf("/projects/%s/merge_requests/%d/discussions/%s/notes", pid(project), iid, url.PathEscape(discussionID)), map[string]any{"body": body}, nil)
}

// SetResolved resolves or unresolves a discussion.
func (c *Client) SetResolved(ctx context.Context, project string, iid int, discussionID string, resolved bool) error {
	return c.json(ctx, http.MethodPut, fmt.Sprintf("/projects/%s/merge_requests/%d/discussions/%s?resolved=%t", pid(project), iid, url.PathEscape(discussionID), resolved), nil, nil)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
