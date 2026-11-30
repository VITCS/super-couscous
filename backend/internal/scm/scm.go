// Package scm holds what BugSentry's pull/merge-request reviewers share
// across GitHub, GitLab and Bitbucket: provider-neutral types, comment
// markers and commands, unified-diff helpers, and an SSRF-safe HTTP client
// for user-supplied server URLs.
package scm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ChangedFile is one file changed by a pull/merge request.
type ChangedFile struct {
	Path    string
	Patch   string // unified diff hunks for this file
	Removed bool
}

// Comment is an inline comment to post on a new-file line.
type Comment struct {
	Path string
	Line int
	Body string
}

// Annotation is a status/check line annotation (GitHub only renders these).
type Annotation struct {
	Path      string
	StartLine int
	EndLine   int
	Level     string // notice | warning | failure
	Title     string
	Message   string
}

// Thread is a BugSentry-authored review thread already on the PR/MR.
type Thread struct {
	ID              string // provider id used to reply/resolve
	CommentID       string // id of the first comment (for replies)
	Fingerprint     string
	Resolved        bool
	ResolvedByHuman bool   // resolved by a trusted person (write access): counts as a dismissal
	ResolvedByBot   bool   // resolved by BugSentry itself (the issue was fixed)
	ResolvedBy      string // login of whoever resolved it, if known
}

// Provider is one code host's view of a single pull/merge request.
type Provider interface {
	Name() string // github | gitlab | bitbucket
	ChangedFiles(ctx context.Context) ([]ChangedFile, error)
	FileContent(ctx context.Context, path string) (string, error)
	StartStatus(ctx context.Context) error
	FinishStatus(ctx context.Context, conclusion, title, summary string, anns []Annotation) error
	Threads(ctx context.Context) ([]Thread, error)
	PostComments(ctx context.Context, summary string, comments []Comment) error
	Reply(ctx context.Context, t Thread, body string) error
	Resolve(ctx context.Context, t Thread) error
}

// ---------------- markers ----------------

var markerRe = regexp.MustCompile(`<!-- bugsentry:([0-9a-f]{8,64}) -->`)

// Marker is the hidden fingerprint tag appended to every BugSentry comment.
func Marker(fingerprint string) string { return "<!-- bugsentry:" + fingerprint + " -->" }

// FingerprintOf extracts the fingerprint from a comment body, or "".
func FingerprintOf(body string) string {
	if m := markerRe.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	return ""
}

// ---------------- commands ----------------

// Command is a "/bugsentry …" instruction left in a reply.
type Command struct {
	Action string // ignore | ignore-file | reopen
	Reason string
}

var cmdRe = regexp.MustCompile(`(?im)^\s*/bugsentry\s+(ignore-file|ignore|reopen)\b[ \t]*(.*)$`)

// ParseCommand finds the first /bugsentry command in a comment.
func ParseCommand(body string) (Command, bool) {
	m := cmdRe.FindStringSubmatch(body)
	if m == nil {
		return Command{}, false
	}
	return Command{Action: strings.ToLower(m[1]), Reason: strings.TrimSpace(m[2])}, true
}

// ---------------- diffs ----------------

// AddedLines returns new-file line numbers added by a unified-diff patch.
func AddedLines(patch string) map[int]bool {
	out := map[int]bool{}
	line := 0
	for _, l := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(l, "@@"):
			if i := strings.Index(l, "+"); i >= 0 {
				rest := l[i+1:]
				if j := strings.IndexAny(rest, ", "); j >= 0 {
					rest = rest[:j]
				}
				line, _ = strconv.Atoi(rest)
			}
		case strings.HasPrefix(l, "+++") || strings.HasPrefix(l, "---"):
			// file headers (only present in full diffs)
		case strings.HasPrefix(l, "+"):
			out[line] = true
			line++
		case strings.HasPrefix(l, "-"), strings.HasPrefix(l, `\`):
		default:
			line++
		}
	}
	return out
}

// SplitUnifiedDiff splits a multi-file `git diff` into per-file changes.
func SplitUnifiedDiff(diff string) []ChangedFile {
	var out []ChangedFile
	var cur *ChangedFile
	var hunks strings.Builder
	flush := func() {
		if cur != nil {
			cur.Patch = hunks.String()
			out = append(out, *cur)
		}
		hunks.Reset()
	}
	inHunks := false
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			flush()
			cur = &ChangedFile{}
			inHunks = false
			// diff --git a/x b/x : default path from the b/ side
			if i := strings.LastIndex(l, " b/"); i >= 0 {
				cur.Path = l[i+3:]
			}
		case cur == nil:
		case !inHunks && strings.HasPrefix(l, "+++ "):
			p := strings.TrimPrefix(l, "+++ ")
			if p == "/dev/null" {
				cur.Removed = true
			} else {
				cur.Path = strings.TrimPrefix(p, "b/")
			}
		case !inHunks && strings.HasPrefix(l, "deleted file"):
			cur.Removed = true
		case strings.HasPrefix(l, "@@"):
			inHunks = true
			hunks.WriteString(l + "\n")
		case inHunks:
			hunks.WriteString(l + "\n")
		}
	}
	flush()
	return out
}

// ---------------- safe HTTP for user-supplied hosts ----------------

// ErrPrivateAddress is returned when a user-supplied URL resolves to an internal address.
var ErrPrivateAddress = errors.New("refusing to connect to a private or local network address")

func isPrivate(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() || ip.Equal(net.ParseIP("169.254.169.254"))
}

// SafeClient returns an HTTP client for user-supplied server URLs. Unless
// allowPrivate is set (local development and tests), it refuses connections
// to loopback, private, link-local and metadata addresses, even after DNS
// resolution or redirects.
func SafeClient(allowPrivate bool) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second}
	if !allowPrivate {
		d.Control = func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip == nil || isPrivate(ip) {
				return ErrPrivateAddress
			}
			return nil
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = d.DialContext
	tr.Proxy = nil
	return &http.Client{Timeout: 30 * time.Second, Transport: tr}
}

// ValidateBaseURL checks a user-supplied server URL.
func ValidateBaseURL(raw string, allowInsecure bool) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("enter a full URL like https://gitlab.example.com")
	}
	if u.Scheme != "https" && !(allowInsecure && u.Scheme == "http") {
		return "", fmt.Errorf("the server URL must use https")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("the server URL must not contain credentials, a query or a fragment")
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}
