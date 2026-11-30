// Package bitbucket is a minimal Bitbucket Cloud REST 2.0 client for
// pull-request reviews, authenticated with a repository/workspace access token.
package bitbucket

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
	"strings"
)

// DefaultAPI is Bitbucket Cloud's API base.
const DefaultAPI = "https://api.bitbucket.org/2.0"

// Client talks to one repository.
type Client struct {
	BaseURL   string
	Token     string
	Workspace string
	Repo      string
	HTTP      *http.Client
}

// APIError is a non-2xx response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("bitbucket: %d %s", e.Status, e.Message) }

func (c *Client) base() string {
	return strings.TrimRight(c.BaseURL, "/") + "/repositories/" + url.PathEscape(c.Workspace) + "/" + url.PathEscape(c.Repo)
}

func (c *Client) req(ctx context.Context, method, fullURL string, body any) ([]byte, error) {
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
	r.Header.Set("Authorization", "Bearer "+c.Token)
	r.Header.Set("User-Agent", "BugSentry")
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(r)
	if err != nil {
		return nil, fmt.Errorf("bitbucket: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		return nil, &APIError{res.StatusCode, e.Error.Message}
	}
	return raw, nil
}

func (c *Client) json(ctx context.Context, method, fullURL string, body, out any) error {
	raw, err := c.req(ctx, method, fullURL, body)
	if err != nil {
		return err
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// Account is a Bitbucket user or bot.
type Account struct {
	UUID        string `json:"uuid"`
	DisplayName string `json:"display_name"`
	Nickname    string `json:"nickname"`
}

// CurrentUser returns the token's account, when the token type allows it.
func (c *Client) CurrentUser(ctx context.Context) (Account, error) {
	var a Account
	err := c.json(ctx, http.MethodGet, strings.TrimRight(c.BaseURL, "/")+"/user", nil, &a)
	return a, err
}

// Repository describes the repository.
type Repository struct {
	UUID      string `json:"uuid"`
	FullName  string `json:"full_name"`
	IsPrivate bool   `json:"is_private"`
	Links     struct {
		HTML struct {
			Href string `json:"href"`
		} `json:"html"`
	} `json:"links"`
}

// GetRepo fetches the repository (validates the token).
func (c *Client) GetRepo(ctx context.Context) (Repository, error) {
	var r Repository
	err := c.json(ctx, http.MethodGet, c.base(), nil, &r)
	return r, err
}

// HookEvents are the webhook events BugSentry needs.
var HookEvents = []string{"pullrequest:created", "pullrequest:updated", "pullrequest:comment_created", "pullrequest:comment_resolved", "pullrequest:comment_reopened"}

// CreateHook registers a repository webhook with a signing secret.
func (c *Client) CreateHook(ctx context.Context, hookURL, secret string) (string, error) {
	var h struct {
		UUID string `json:"uuid"`
	}
	err := c.json(ctx, http.MethodPost, c.base()+"/hooks", map[string]any{
		"description": "BugSentry pull request reviews", "url": hookURL, "active": true, "secret": secret, "events": HookEvents,
	}, &h)
	return h.UUID, err
}

// DeleteHook removes a webhook.
func (c *Client) DeleteHook(ctx context.Context, uuid string) error {
	return c.json(ctx, http.MethodDelete, c.base()+"/hooks/"+url.PathEscape(uuid), nil, nil)
}

// PR is a pull request.
type PR struct {
	ID     int     `json:"id"`
	Title  string  `json:"title"`
	State  string  `json:"state"`
	Author Account `json:"author"`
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
}

// Diff returns the pull request's unified diff.
func (c *Client) Diff(ctx context.Context, id int) (string, error) {
	raw, err := c.req(ctx, http.MethodGet, fmt.Sprintf("%s/pullrequests/%d/diff", c.base(), id), nil)
	return string(raw), err
}

// Src returns a file's content at a commit.
func (c *Client) Src(ctx context.Context, commit, path string) (string, error) {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	raw, err := c.req(ctx, http.MethodGet, c.base()+"/src/"+url.PathEscape(commit)+"/"+strings.Join(segs, "/"), nil)
	return string(raw), err
}

// SetBuildStatus reports INPROGRESS, SUCCESSFUL, FAILED or STOPPED on a commit.
func (c *Client) SetBuildStatus(ctx context.Context, commit, state, key, name, description, link string) error {
	if len(description) > 250 {
		description = description[:249] + "…"
	}
	body := map[string]any{"state": state, "key": key, "name": name, "description": description}
	if link != "" {
		body["url"] = link
	}
	return c.json(ctx, http.MethodPost, c.base()+"/commit/"+url.PathEscape(commit)+"/statuses/build", body, nil)
}

// Comment is a pull-request comment.
type Comment struct {
	ID      int64 `json:"id"`
	Deleted bool  `json:"deleted"`
	Content struct {
		Raw string `json:"raw"`
	} `json:"content"`
	User   Account `json:"user"`
	Inline *struct {
		Path string `json:"path"`
		To   *int   `json:"to"`
	} `json:"inline"`
	Parent *struct {
		ID int64 `json:"id"`
	} `json:"parent"`
	Resolution *struct {
		User Account `json:"user"`
	} `json:"resolution"`
}

// Comments lists a pull request's comments (paginated via "next").
func (c *Client) Comments(ctx context.Context, id int) ([]Comment, error) {
	var all []Comment
	next := fmt.Sprintf("%s/pullrequests/%d/comments?pagelen=100", c.base(), id)
	for i := 0; next != "" && i < 50; i++ {
		var page struct {
			Values []Comment `json:"values"`
			Next   string    `json:"next"`
		}
		if err := c.json(ctx, http.MethodGet, next, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Values...)
		// only follow "next" links on the same host
		if page.Next != "" && !strings.HasPrefix(page.Next, strings.TrimRight(c.BaseURL, "/")) {
			break
		}
		next = page.Next
	}
	return all, nil
}

// GetComment fetches one comment.
func (c *Client) GetComment(ctx context.Context, prID int, commentID int64) (Comment, error) {
	var cm Comment
	err := c.json(ctx, http.MethodGet, fmt.Sprintf("%s/pullrequests/%d/comments/%d", c.base(), prID, commentID), nil, &cm)
	return cm, err
}

// PostComment adds an inline comment (path/line), a reply (parent), or a general comment.
func (c *Client) PostComment(ctx context.Context, prID int, raw, path string, line int, parent int64) (Comment, error) {
	body := map[string]any{"content": map[string]any{"raw": raw}}
	if path != "" {
		body["inline"] = map[string]any{"path": path, "to": line}
	}
	if parent != 0 {
		body["parent"] = map[string]any{"id": parent}
	}
	var out Comment
	err := c.json(ctx, http.MethodPost, fmt.Sprintf("%s/pullrequests/%d/comments", c.base(), prID), body, &out)
	return out, err
}

// Resolve marks a comment thread resolved.
func (c *Client) Resolve(ctx context.Context, prID int, commentID int64) error {
	return c.json(ctx, http.MethodPost, fmt.Sprintf("%s/pullrequests/%d/comments/%d/resolve", c.base(), prID, commentID), nil, nil)
}

// ErrBadSignature means X-Hub-Signature verification failed.
var ErrBadSignature = errors.New("invalid bitbucket webhook signature")

// VerifySignature checks X-Hub-Signature ("sha256=<hex hmac>").
func VerifySignature(secret string, body []byte, header string) error {
	got, ok := strings.CutPrefix(header, "sha256=")
	if !ok || secret == "" {
		return ErrBadSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	if !hmac.Equal([]byte(got), []byte(hex.EncodeToString(mac.Sum(nil)))) {
		return ErrBadSignature
	}
	return nil
}

// Sign returns an X-Hub-Signature value (tests and tooling).
func Sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}
