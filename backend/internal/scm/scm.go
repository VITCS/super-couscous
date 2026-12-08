// Package scm holds what BugSentry's pull/merge-request reviewers share
// across GitHub, GitLab and Bitbucket: provider-neutral types, comment
// markers and commands, unified-diff helpers, and an SSRF-safe HTTP client
// for user-supplied server URLs.
package scm

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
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
	Action     string // ignore | ignore-file | reopen
	Reason     string
	Resolution string // false_positive | by_design | accepted_risk (for ignore and ignore-file)
	ReviewDays int    // accepted_risk: days until it's reviewed again (0 = no review date)
}

var cmdRe = regexp.MustCompile(`(?im)^\s*/bugsentry\s+(ignore-file|ignore|reopen|false-positive|fp|by-design|accepted-risk|accept-risk)\b[ \t]*(.*)$`)

// review period at the start of an accepted-risk reason: "90d", "6m", "1y", "no-review"
var periodRe = regexp.MustCompile(`(?i)^(?:(\d{1,3})\s*(d|days?|m|months?|y|years?)|no-review|never)\b[ \t:,-]*`)

// DefaultRiskReviewDays is used when an accepted-risk command gives no period.
const DefaultRiskReviewDays = 90

// ParseCommand finds the first /bugsentry command in a comment.
//
//	/bugsentry ignore <reason>                     false positive
//	/bugsentry false-positive <reason>             (alias: fp)
//	/bugsentry by-design <reason>
//	/bugsentry accepted-risk [90d|6m|1y|no-review] <reason>
//	/bugsentry ignore-file <reason>                false positive, remembered for the file
//	/bugsentry reopen
func ParseCommand(body string) (Command, bool) {
	m := cmdRe.FindStringSubmatch(body)
	if m == nil {
		return Command{}, false
	}
	verb, rest := strings.ToLower(m[1]), strings.TrimSpace(m[2])
	c := Command{Action: verb, Reason: rest}
	switch verb {
	case "ignore", "false-positive", "fp":
		c.Action, c.Resolution = "ignore", "false_positive"
	case "ignore-file":
		c.Resolution = "false_positive"
	case "by-design":
		c.Action, c.Resolution = "ignore", "by_design"
	case "accepted-risk", "accept-risk":
		c.Action, c.Resolution, c.ReviewDays = "ignore", "accepted_risk", DefaultRiskReviewDays
		if p := periodRe.FindStringSubmatch(rest); p != nil {
			c.ReviewDays = 0 // no-review / never
			if p[1] != "" {
				n, _ := strconv.Atoi(p[1])
				switch strings.ToLower(p[2])[0] {
				case 'm':
					n *= 30
				case 'y':
					n *= 365
				}
				c.ReviewDays = min(n, 3650)
			}
			c.Reason = strings.TrimSpace(rest[len(p[0]):])
		}
	}
	return c, true
}

var reviewRe = regexp.MustCompile(`(?im)^\s*/bugsentry\s+review\b`)

// IsReviewRequest reports whether a comment asks for a BugSentry review
// ("/bugsentry review" on a line of its own).
func IsReviewRequest(body string) bool { return reviewRe.MatchString(body) }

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

// NetPolicy decides which servers BugSentry may connect to for user-supplied
// code-host URLs. By default only public addresses are allowed, so a team
// can't point BugSentry at internal services (SSRF). An administrator can
// trust specific internal code hosts by name or network.
type NetPolicy struct {
	AllowAll  bool           // local development and tests only: any host, http allowed
	Hosts     []string       // trusted host names; ".corp.example" trusts every subdomain
	Nets      []*net.IPNet   // trusted private networks, e.g. 10.20.0.0/16
	AllowHTTP bool           // permit http:// for trusted hosts (default: https only)
	RootCAs   *x509.CertPool // extra certificate authorities (nil: system roots)
}

// ParseTrusted reads a comma-separated list of host names, ".suffix"
// patterns, IP addresses and CIDR networks.
func ParseTrusted(spec string) (hosts []string, nets []*net.IPNet, err error) {
	for _, item := range strings.FieldsFunc(spec, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		item = strings.ToLower(strings.TrimSpace(item))
		item = strings.TrimPrefix(item, "*")
		switch {
		case item == "":
		case strings.Contains(item, "/"):
			_, n, perr := net.ParseCIDR(item)
			if perr != nil {
				return nil, nil, fmt.Errorf("trusted host %q: %v", item, perr)
			}
			nets = append(nets, n)
		case net.ParseIP(item) != nil:
			ip := net.ParseIP(item)
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
		default:
			if strings.ContainsAny(item, ":@?#") {
				return nil, nil, fmt.Errorf("trusted host %q: give a host name, not a URL", item)
			}
			hosts = append(hosts, item)
		}
	}
	return hosts, nets, nil
}

// LoadCAs reads a PEM bundle and adds it to the system roots.
func LoadCAs(pemData []byte) (*x509.CertPool, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pemData) {
		return nil, errors.New("no certificates found in the CA file")
	}
	return pool, nil
}

// HostTrusted reports whether a host name was trusted by name.
func (p NetPolicy) HostTrusted(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, h := range p.Hosts {
		if strings.HasPrefix(h, ".") {
			if strings.HasSuffix(host, h) {
				return true
			}
		} else if host == h {
			return true
		}
	}
	return false
}

func (p NetPolicy) ipAllowed(ip net.IP, trustedName bool) bool {
	if p.AllowAll {
		return true
	}
	if ip.Equal(net.ParseIP("169.254.169.254")) || ip.IsUnspecified() || ip.IsMulticast() {
		return false // cloud metadata and nonsense addresses are never reachable
	}
	if !isPrivate(ip) || trustedName {
		return true
	}
	for _, n := range p.Nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// Describe lists the trusted hosts and networks for display.
func (p NetPolicy) Describe() []string {
	out := append([]string{}, p.Hosts...)
	for _, n := range p.Nets {
		out = append(out, n.String())
	}
	return out
}

// Client returns an HTTP client that enforces the policy on every connection,
// including after DNS resolution and redirects. It dials the checked IP
// itself, so DNS can't change between the check and the connection.
func (p NetPolicy) Client() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	if p.RootCAs != nil {
		tr.TLSClientConfig = &tls.Config{RootCAs: p.RootCAs, MinVersion: tls.VersionTLS12}
	}
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		trusted := p.HostTrusted(host)
		var ips []net.IP
		if ip := net.ParseIP(host); ip != nil {
			ips = []net.IP{ip}
		} else {
			addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, a := range addrs {
				ips = append(ips, a.IP)
			}
		}
		var lastErr error = ErrPrivateAddress
		for _, ip := range ips {
			if !p.ipAllowed(ip, trusted) {
				continue
			}
			c, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return c, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
	return &http.Client{Timeout: 30 * time.Second, Transport: tr}
}

// SafeClient is NetPolicy{AllowAll: allowPrivate}.Client().
func SafeClient(allowPrivate bool) *http.Client { return NetPolicy{AllowAll: allowPrivate}.Client() }

// ValidateBaseURL checks a user-supplied server URL.
func ValidateBaseURL(raw string, allowInsecure bool) (string, error) {
	return NetPolicy{AllowAll: allowInsecure}.ValidateBaseURL(raw)
}

// ValidateBaseURL checks a user-supplied server URL: https (or http for a
// trusted host when AllowHTTP is set), with no credentials, query or fragment.
func (p NetPolicy) ValidateBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("enter a full URL like https://gitlab.example.com")
	}
	httpOK := p.AllowAll || (p.AllowHTTP && p.HostTrusted(u.Hostname()))
	if u.Scheme != "https" && !(httpOK && u.Scheme == "http") {
		return "", fmt.Errorf("the server URL must use https")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("the server URL must not contain credentials, a query or a fragment")
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}
