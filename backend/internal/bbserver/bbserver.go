// Package bbserver is a minimal Bitbucket Server / Data Center REST client
// (api 1.0 and build-status 1.0) for pull-request reviews, authenticated with
// an HTTP access token or personal access token (Bearer).
package bbserver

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

// Client talks to one repository on a Bitbucket Data Center server.
type Client struct {
	BaseURL string // e.g. https://bitbucket.corp.example (no /rest suffix)
	Token   string
	Project string // project key, or ~username for a personal repository
	Repo    string // repository slug
	HTTP    *http.Client
}

// APIError is a non-2xx response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("bitbucket server: %d %s", e.Status, e.Message) }

func (c *Client) root() string { return strings.TrimRight(c.BaseURL, "/") }

func (c *Client) repoPath() string {
	return c.root() + "/rest/api/1.0/projects/" + url.PathEscape(c.Project) + "/repos/" + url.PathEscape(c.Repo)
}

func (c *Client) do(ctx context.Context, method, fullURL string, body any) ([]byte, http.Header, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		rdr = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, fullURL, rdr)
	if err != nil {
		return nil, nil, err
	}
	r.Header.Set("Authorization", "Bearer "+c.Token)
	r.Header.Set("User-Agent", "BugSentry")
	r.Header.Set("Accept", "application/json")
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(r)
	if err != nil {
		return nil, nil, fmt.Errorf("bitbucket server: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var e struct {
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		_ = json.Unmarshal(raw, &e)
		msg := http.StatusText(res.StatusCode)
		if len(e.Errors) > 0 {
			msg = e.Errors[0].Message
		}
		return nil, nil, &APIError{res.StatusCode, msg}
	}
	return raw, res.Header, nil
}

func (c *Client) json(ctx context.Context, method, fullURL string, body, out any) (http.Header, error) {
	raw, h, err := c.do(ctx, method, fullURL, body)
	if err != nil {
		return nil, err
	}
	if out != nil && len(raw) > 0 {
		return h, json.Unmarshal(raw, out)
	}
	return h, nil
}

// User is a Bitbucket Data Center user.
type User struct {
	Name        string `json:"name"` // login name
	Slug        string `json:"slug"`
	DisplayName string `json:"displayName"`
}

type link struct {
	Href string `json:"href"`
}

// Repository is a repository's metadata.
type Repository struct {
	Slug    string `json:"slug"`
	Name    string `json:"name"`
	ID      int64  `json:"id"`
	Public  bool   `json:"public"`
	Project struct {
		Key    string `json:"key"`
		Public bool   `json:"public"`
	} `json:"project"`
	Links struct {
		Self []link `json:"self"`
	} `json:"links"`
}

// WebURL returns the repository's browse link.
func (r Repository) WebURL() string {
	if len(r.Links.Self) > 0 {
		return r.Links.Self[0].Href
	}
	return ""
}

// GetRepo fetches the repository and the token's username (X-AUSERNAME).
func (c *Client) GetRepo(ctx context.Context) (Repository, string, error) {
	var r Repository
	h, err := c.json(ctx, http.MethodGet, c.repoPath(), nil, &r)
	if err != nil {
		return r, "", err
	}
	return r, h.Get("X-AUSERNAME"), nil
}

// CreateHook registers a repository webhook for pull-request events.
func (c *Client) CreateHook(ctx context.Context, hookURL, secret string) (string, error) {
	var out struct {
		ID int64 `json:"id"`
	}
	_, err := c.json(ctx, http.MethodPost, c.repoPath()+"/webhooks", map[string]any{
		"name": "BugSentry", "url": hookURL, "active": true,
		"events":        []string{"pr:opened", "pr:from_ref_updated", "pr:reviewer:updated", "pr:comment:added"},
		"configuration": map[string]string{"secret": secret},
	}, &out)
	return strconv.FormatInt(out.ID, 10), err
}

// DeleteHook removes a webhook.
func (c *Client) DeleteHook(ctx context.Context, id string) error {
	_, _, err := c.do(ctx, http.MethodDelete, c.repoPath()+"/webhooks/"+url.PathEscape(id), nil)
	return err
}

// Ref is one side of a pull request.
type Ref struct {
	ID           string `json:"id"`
	LatestCommit string `json:"latestCommit"`
}

// Participant is an author or reviewer.
type Participant struct {
	User User `json:"user"`
}

// PullRequest is a pull request's metadata.
type PullRequest struct {
	ID        int           `json:"id"`
	Version   int           `json:"version"`
	Title     string        `json:"title"`
	State     string        `json:"state"` // OPEN | MERGED | DECLINED
	FromRef   Ref           `json:"fromRef"`
	ToRef     Ref           `json:"toRef"`
	Author    Participant   `json:"author"`
	Reviewers []Participant `json:"reviewers"`
	Links     struct {
		Self []link `json:"self"`
	} `json:"links"`
}

// WebURL returns the pull request's browse link.
func (p PullRequest) WebURL() string {
	if len(p.Links.Self) > 0 {
		return p.Links.Self[0].Href
	}
	return ""
}

// HasReviewer reports whether a user is a reviewer.
func (p PullRequest) HasReviewer(name string) bool {
	for _, r := range p.Reviewers {
		if name != "" && strings.EqualFold(r.User.Name, name) {
			return true
		}
	}
	return false
}

// GetPR fetches a pull request.
func (c *Client) GetPR(ctx context.Context, id int) (PullRequest, error) {
	var p PullRequest
	_, err := c.json(ctx, http.MethodGet, fmt.Sprintf("%s/pull-requests/%d", c.repoPath(), id), nil, &p)
	return p, err
}

// diff is the JSON diff the REST API returns for a pull request.
type diff struct {
	Diffs []struct {
		Source      *struct{ ToString string } `json:"source"`
		Destination *struct{ ToString string } `json:"destination"`
		Binary      bool                       `json:"binary"`
		Hunks       []struct {
			SourceLine      int `json:"sourceLine"`
			SourceSpan      int `json:"sourceSpan"`
			DestinationLine int `json:"destinationLine"`
			DestinationSpan int `json:"destinationSpan"`
			Segments        []struct {
				Type  string `json:"type"` // ADDED | REMOVED | CONTEXT
				Lines []struct {
					Line string `json:"line"`
				} `json:"lines"`
			} `json:"segments"`
		} `json:"hunks"`
	} `json:"diffs"`
}

// FileDiff is one changed file, with its hunks rendered as a unified diff.
type FileDiff struct {
	Path    string
	Patch   string
	Removed bool
}

// Diff returns the pull request's changed files. The JSON diff is turned into
// unified-diff hunks so the shared review code can read added lines.
func (c *Client) Diff(ctx context.Context, id int) ([]FileDiff, error) {
	var d diff
	if _, err := c.json(ctx, http.MethodGet, fmt.Sprintf("%s/pull-requests/%d/diff?contextLines=0&whitespace=show", c.repoPath(), id), nil, &d); err != nil {
		return nil, err
	}
	var out []FileDiff
	for _, f := range d.Diffs {
		if f.Destination == nil {
			if f.Source != nil {
				out = append(out, FileDiff{Path: f.Source.ToString, Removed: true})
			}
			continue
		}
		if f.Binary {
			continue
		}
		var b strings.Builder
		for _, h := range f.Hunks {
			fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", h.SourceLine, h.SourceSpan, h.DestinationLine, h.DestinationSpan)
			for _, s := range h.Segments {
				prefix := " "
				switch s.Type {
				case "ADDED":
					prefix = "+"
				case "REMOVED":
					prefix = "-"
				}
				for _, l := range s.Lines {
					b.WriteString(prefix + l.Line + "\n")
				}
			}
		}
		out = append(out, FileDiff{Path: f.Destination.ToString, Patch: b.String()})
	}
	return out, nil
}

// Raw returns a file's content at a commit.
func (c *Client) Raw(ctx context.Context, commit, path string) (string, error) {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	raw, _, err := c.do(ctx, http.MethodGet, c.repoPath()+"/raw/"+strings.Join(segs, "/")+"?at="+url.QueryEscape(commit), nil)
	return string(raw), err
}

// SetBuildStatus reports a build status on a commit (INPROGRESS | SUCCESSFUL | FAILED).
func (c *Client) SetBuildStatus(ctx context.Context, commit, state, key, name, description, link string) error {
	if len(description) > 255 {
		description = description[:255]
	}
	_, _, err := c.do(ctx, http.MethodPost, c.root()+"/rest/build-status/1.0/commits/"+url.PathEscape(commit), map[string]string{
		"state": state, "key": key, "name": name, "url": link, "description": description,
	})
	return err
}

// Comment is a pull-request comment with its replies.
type Comment struct {
	ID             int64     `json:"id"`
	Version        int       `json:"version"`
	Text           string    `json:"text"`
	Author         User      `json:"author"`
	State          string    `json:"state"` // OPEN | RESOLVED (tasks / older servers)
	ThreadResolved bool      `json:"threadResolved"`
	ThreadResolver *User     `json:"threadResolver"`
	Resolver       *User     `json:"resolver"`
	Comments       []Comment `json:"comments"`
}

// Resolved reports whether the thread is resolved, and by whom.
func (c Comment) Resolved() (bool, string) {
	switch {
	case c.ThreadResolved && c.ThreadResolver != nil:
		return true, c.ThreadResolver.Name
	case c.ThreadResolved:
		return true, ""
	case c.State == "RESOLVED" && c.Resolver != nil:
		return true, c.Resolver.Name
	case c.State == "RESOLVED":
		return true, ""
	}
	return false, ""
}

// Comments lists a pull request's top-level comments (with replies) from its activity stream.
func (c *Client) Comments(ctx context.Context, id int) ([]Comment, error) {
	var out []Comment
	seen := map[int64]bool{}
	start := 0
	for page := 0; page < 50; page++ {
		var res struct {
			Values []struct {
				Action        string   `json:"action"`
				CommentAction string   `json:"commentAction"`
				Comment       *Comment `json:"comment"`
			} `json:"values"`
			IsLastPage    bool `json:"isLastPage"`
			NextPageStart int  `json:"nextPageStart"`
		}
		if _, err := c.json(ctx, http.MethodGet, fmt.Sprintf("%s/pull-requests/%d/activities?start=%d&limit=100", c.repoPath(), id, start), nil, &res); err != nil {
			return nil, err
		}
		for _, v := range res.Values {
			if v.Action == "COMMENTED" && v.Comment != nil && !seen[v.Comment.ID] {
				seen[v.Comment.ID] = true
				out = append(out, *v.Comment)
			}
		}
		if res.IsLastPage || len(res.Values) == 0 {
			break
		}
		start = res.NextPageStart
	}
	return out, nil
}

// GetComment fetches one comment.
func (c *Client) GetComment(ctx context.Context, prID int, commentID int64) (Comment, error) {
	var cm Comment
	_, err := c.json(ctx, http.MethodGet, fmt.Sprintf("%s/pull-requests/%d/comments/%d", c.repoPath(), prID, commentID), nil, &cm)
	return cm, err
}

// PostComment adds a comment: inline on an added line (path/line), a reply
// (parent), or a general comment.
func (c *Client) PostComment(ctx context.Context, prID int, text, path string, line int, parent int64) (Comment, error) {
	body := map[string]any{"text": text}
	if path != "" {
		body["anchor"] = map[string]any{"path": path, "line": line, "lineType": "ADDED", "fileType": "TO", "diffType": "EFFECTIVE"}
	}
	if parent != 0 {
		body["parent"] = map[string]any{"id": parent}
	}
	var out Comment
	_, err := c.json(ctx, http.MethodPost, fmt.Sprintf("%s/pull-requests/%d/comments", c.repoPath(), prID), body, &out)
	return out, err
}

// Resolve resolves a comment thread (Data Center 7.x+).
func (c *Client) Resolve(ctx context.Context, prID int, commentID int64) error {
	cm, err := c.GetComment(ctx, prID, commentID)
	if err != nil {
		return err
	}
	_, _, err = c.do(ctx, http.MethodPut, fmt.Sprintf("%s/pull-requests/%d/comments/%d", c.repoPath(), prID, commentID),
		map[string]any{"version": cm.Version, "threadResolved": true})
	return err
}

// ErrBadSignature means X-Hub-Signature verification failed.
var ErrBadSignature = errors.New("invalid bitbucket server webhook signature")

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
