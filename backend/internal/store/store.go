// Package store persists BugSentry data as a JSON document on disk.
// It is intentionally simple (single process, one mutex) and suitable for
// development and small deployments; swap for Postgres behind the same API later.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/engine"
)

type User struct {
	ID          string    `json:"id"`
	Email       string    `json:"email"`
	Name        string    `json:"name"`
	OrgID       string    `json:"orgId"`
	Salt        string    `json:"salt"`
	PassHash    string    `json:"passHash"`
	APIToken    string    `json:"apiTokenHash"`
	IsAdmin     bool      `json:"isAdmin"`
	Role        string    `json:"role"` // owner | admin | member (within the org)
	LastLoginAt time.Time `json:"lastLoginAt,omitzero"`
	LoginCount  int       `json:"loginCount"`
	// EmailVerifiedAt is set once the user proves they control the inbox.
	EmailVerifiedAt time.Time `json:"emailVerifiedAt,omitzero"`
	// SessionVersion is embedded in session tokens; bumping it signs out every session.
	SessionVersion int       `json:"sessionVersion"`
	CreatedAt      time.Time `json:"createdAt"`
}

// Subscription is an org's plan. Every org has exactly one (Free by default).
type Subscription struct {
	OrgID              string    `json:"orgId"`
	Plan               string    `json:"plan"`     // free | team | enterprise
	Status             string    `json:"status"`   // active | trialing | canceled | past_due
	Interval           string    `json:"interval"` // month | year
	Seats              int       `json:"seats"`
	CurrentPeriodStart time.Time `json:"currentPeriodStart"`
	CurrentPeriodEnd   time.Time `json:"currentPeriodEnd"`
	TrialEndsAt        time.Time `json:"trialEndsAt,omitzero"`
	CancelAtPeriodEnd  bool      `json:"cancelAtPeriodEnd"`
	Provider           string    `json:"provider"` // manual | dodo
	// Dodo Payments identifiers when Provider == "dodo"
	ProviderCustomerID     string    `json:"providerCustomerId,omitempty"`
	ProviderSubscriptionID string    `json:"providerSubscriptionId,omitempty"`
	ProductID              string    `json:"productId,omitempty"`
	UpdatedAt              time.Time `json:"updatedAt"`
	CreatedAt              time.Time `json:"createdAt"`
}

// Invoice records what an org owes for a period.
type Invoice struct {
	ID          string    `json:"id"`
	OrgID       string    `json:"orgId"`
	Plan        string    `json:"plan"`
	Interval    string    `json:"interval"`
	Seats       int       `json:"seats"`
	AmountCents int       `json:"amountCents"`
	Currency    string    `json:"currency"`
	Status      string    `json:"status"` // paid | failed | open | void
	Provider    string    `json:"provider,omitempty"`
	ProviderRef string    `json:"providerRef,omitempty"` // Dodo payment_id
	PeriodStart time.Time `json:"periodStart"`
	PeriodEnd   time.Time `json:"periodEnd"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"createdAt"`
}

// UsageEvent is one metered action, used for plan limits and reporting.
type UsageEvent struct {
	ID        string    `json:"id"`
	OrgID     string    `json:"orgId"`
	UserID    string    `json:"userId,omitempty"`
	Kind      string    `json:"kind"` // scan | project_created | rule_created | autofix | api_token
	ProjectID string    `json:"projectId,omitempty"`
	Trigger   string    `json:"trigger,omitempty"`
	Files     int       `json:"files,omitempty"`
	Lines     int       `json:"lines,omitempty"`
	At        time.Time `json:"at"`
}

type Org struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	ReviewMode string    `json:"reviewMode,omitempty"` // "" or auto: every PR; on_demand: only when asked
	CreatedAt  time.Time `json:"createdAt"`
}

type Project struct {
	ID         string    `json:"id"`
	OrgID      string    `json:"orgId"`
	Name       string    `json:"name"`
	Source     string    `json:"source"` // upload | paste | sample | cli
	FileCount  int       `json:"fileCount"`
	CreatedAt  time.Time `json:"createdAt"`
	LastScanID string    `json:"lastScanId,omitempty"`
	LastScanAt time.Time `json:"lastScanAt,omitzero"`
}

type Scan struct {
	ID           string              `json:"id"`
	OrgID        string              `json:"orgId"`
	ProjectID    string              `json:"projectId"`
	Status       string              `json:"status"` // completed | failed
	Trigger      string              `json:"trigger"`
	Stats        engine.Stats        `json:"stats"`
	Counts       map[string]int      `json:"counts"`
	New          int                 `json:"new"`
	Fixed        int                 `json:"fixed"`
	Blocking     int                 `json:"blocking"`
	Dependencies []engine.Dependency `json:"dependencies"`
	CreatedAt    time.Time           `json:"createdAt"`
}

type Finding struct {
	engine.RawFinding
	ID           string `json:"id"`
	OrgID        string `json:"orgId"`
	ProjectID    string `json:"projectId"`
	ScanID       string `json:"scanId"`
	Status       string `json:"status"` // open | ignored | fixed | provisionally_ignored
	TriageReason string `json:"triageReason,omitempty"`
	TriagedBy    string `json:"triagedBy,omitempty"`
	// Why it was dismissed: false_positive | by_design | accepted_risk ("" = not labelled)
	Resolution        string    `json:"resolution,omitempty"`
	ResolutionExpires time.Time `json:"resolutionExpires,omitzero"` // accepted risk: reopens after this date
	Mode              string    `json:"mode"`                       // policy mode at scan time
	FirstSeen         time.Time `json:"firstSeen"`
	LastSeen          time.Time `json:"lastSeen"`
	SnippetStart      int       `json:"snippetStart"`
}

// Memory is a remembered triage decision applied to future scans.
type Memory struct {
	ID        string    `json:"id"`
	OrgID     string    `json:"orgId"`
	RuleID    string    `json:"ruleId"`
	PathGlob  string    `json:"pathGlob"`
	Reason    string    `json:"reason"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	Hits      int       `json:"hits"`
	// label applied to findings it matches; an accepted risk stops matching after Expires
	Resolution string    `json:"resolution,omitempty"`
	Expires    time.Time `json:"expires,omitzero"`
}

type Lead struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind"` // demo | newsletter
	Email     string            `json:"email"`
	Fields    map[string]string `json:"fields,omitempty"`
	CreatedAt time.Time         `json:"createdAt"`
}

// DB is the whole persisted document.
type DB struct {
	Users    []*User                      `json:"users"`
	Orgs     []*Org                       `json:"orgs"`
	Projects []*Project                   `json:"projects"`
	Scans    []*Scan                      `json:"scans"`
	Findings []*Finding                   `json:"findings"`
	Rules    []*engine.Rule               `json:"customRules"`
	Policies map[string]map[string]string `json:"policies"` // org -> rule -> mode
	Memories []*Memory                    `json:"memories"`
	Leads    []*Lead                      `json:"leads"`

	Subscriptions  []*Subscription       `json:"subscriptions"`
	Invoices       []*Invoice            `json:"invoices"`
	Usage          []*UsageEvent         `json:"usage"`
	Checkouts      []*Checkout           `json:"checkouts"`
	WebhookIDs     []string              `json:"webhookIds"` // processed webhook-id values (dedupe)
	Invites        []*Invite             `json:"invites"`
	EmailTokens    []*EmailToken         `json:"emailTokens"`
	GitHubInstalls []*GitHubInstallation `json:"githubInstallations"`
	PRScans        []*PRScan             `json:"prScans"`
	SCMConnections []*SCMConnection      `json:"scmConnections"`
	Suppressions   []*Suppression        `json:"suppressions"`
	SchemaVersion  int                   `json:"schemaVersion"`
}

// GitHubInstallation is an installation of the BugSentry GitHub App, linked to an org.
type GitHubInstallation struct {
	ID          int64     `json:"id"`
	Account     string    `json:"account"`
	AccountType string    `json:"accountType"`
	OrgID       string    `json:"orgId,omitempty"`
	Repos       []string  `json:"repos"`
	LinkedBy    string    `json:"linkedBy,omitempty"`
	LinkedAt    time.Time `json:"linkedAt,omitzero"`
	CreatedAt   time.Time `json:"createdAt"`
}

// PRFinding is one finding reported on a pull request.
type PRFinding struct {
	RuleID      string `json:"ruleId"`
	Title       string `json:"title"`
	Severity    string `json:"severity"`
	Product     string `json:"product"`
	Path        string `json:"path"`
	Line        int    `json:"line"`
	Mode        string `json:"mode"`
	HasFix      bool   `json:"hasFix"`
	Fingerprint string `json:"fingerprint"`
}

// PRScan records one scan of a pull request head commit.
type PRScan struct {
	ID             string      `json:"id"`
	Provider       string      `json:"provider"`          // github | gitlab | bitbucket | api
	Source         string      `json:"source,omitempty"`  // api: the CI system or tool that sent it
	Ref            string      `json:"ref,omitempty"`     // api: branch or ref being changed
	Trigger        string      `json:"trigger,omitempty"` // auto | command | rerun | reviewer | api
	RequestedBy    string      `json:"requestedBy,omitempty"`
	ConnectionID   string      `json:"connectionId,omitempty"`
	OrgID          string      `json:"orgId"`
	InstallationID int64       `json:"installationId"`
	Repo           string      `json:"repo"`
	Number         int         `json:"number"`
	Title          string      `json:"title"`
	Author         string      `json:"author"`
	URL            string      `json:"url"`
	HeadSHA        string      `json:"headSha"`
	Status         string      `json:"status"` // running | completed | failed | skipped
	Conclusion     string      `json:"conclusion,omitempty"`
	FilesScanned   int         `json:"filesScanned"`
	Comments       int         `json:"comments"`
	Resolved       int         `json:"resolved"`  // threads auto-resolved because the issue is gone
	Dismissed      int         `json:"dismissed"` // threads resolved by a person, fed back to triage
	Blocking       int         `json:"blocking"`
	Items          []PRFinding `json:"items"`
	Error          string      `json:"error,omitempty"`
	CreatedAt      time.Time   `json:"createdAt"`
	CompletedAt    time.Time   `json:"completedAt,omitzero"`
}

// SCMConnection links a GitLab project or Bitbucket repository to an org.
// Secrets are stored encrypted (AES-GCM, key derived from the server secret).
type SCMConnection struct {
	ID          string    `json:"id"`
	OrgID       string    `json:"orgId"`
	Provider    string    `json:"provider"` // gitlab | bitbucket | bitbucket-server | gitea
	BaseURL     string    `json:"baseUrl"`
	Repo        string    `json:"repo"` // gitlab: group/project; bitbucket: workspace/repo; bitbucket-server: PROJECT/repo; gitea: owner/repo
	RepoID      string    `json:"repoId,omitempty"`
	WebURL      string    `json:"webUrl,omitempty"`
	TokenEnc    string    `json:"tokenEnc"`
	SecretEnc   string    `json:"webhookSecretEnc"`
	BotID       string    `json:"botId,omitempty"`
	BotName     string    `json:"botName,omitempty"`
	Private     bool      `json:"private"`
	HookID      string    `json:"hookId,omitempty"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	LastEventAt time.Time `json:"lastEventAt,omitzero"`
}

// Suppression hides one finding (by fingerprint) after someone dismissed it
// on a code host. PR scans and project scans both respect it.
type Suppression struct {
	ID          string    `json:"id"`
	OrgID       string    `json:"orgId"`
	Fingerprint string    `json:"fingerprint"`
	RuleID      string    `json:"ruleId,omitempty"`
	Path        string    `json:"path,omitempty"`
	Reason      string    `json:"reason"`
	Source      string    `json:"source"` // github | gitlab | bitbucket
	By          string    `json:"by"`
	Link        string    `json:"link,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	Resolution  string    `json:"resolution,omitempty"` // "" when dismissed by resolving a thread
	Expires     time.Time `json:"expires,omitzero"`
}

// EmailToken is a single-use link for email verification or password reset.
// Only the SHA-256 of the token is stored.
type EmailToken struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	Kind      string    `json:"kind"` // verify | reset
	Email     string    `json:"email"`
	TokenHash string    `json:"tokenHash"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	UsedAt    time.Time `json:"usedAt,omitzero"`
}

// Invite asks someone to join an org. Only the token's SHA-256 is stored.
type Invite struct {
	ID         string    `json:"id"`
	OrgID      string    `json:"orgId"`
	Email      string    `json:"email"`
	Role       string    `json:"role"` // admin | member
	TokenHash  string    `json:"tokenHash"`
	InvitedBy  string    `json:"invitedBy"`
	CreatedAt  time.Time `json:"createdAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
	AcceptedAt time.Time `json:"acceptedAt,omitzero"`
	RevokedAt  time.Time `json:"revokedAt,omitzero"`
	EmailSent  bool      `json:"emailSent"`
}

// Pending reports whether the invite can still be accepted.
func (i *Invite) Pending(now time.Time) bool {
	return i.AcceptedAt.IsZero() && i.RevokedAt.IsZero() && now.Before(i.ExpiresAt)
}

// Checkout is a hosted checkout session started with the payment provider.
type Checkout struct {
	ID        string    `json:"id"` // provider session id
	OrgID     string    `json:"orgId"`
	UserID    string    `json:"userId"`
	Plan      string    `json:"plan"`
	Interval  string    `json:"interval"`
	Seats     int       `json:"seats"`
	Trial     bool      `json:"trial"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"createdAt"`
}

// Store guards the DB and writes it to disk.
type Store struct {
	mu   sync.RWMutex
	dir  string
	path string
	db   DB
}

// Open loads (or creates) the store under dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "projects"), 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, path: filepath.Join(dir, "db.json")}
	b, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(b, &s.db); err != nil {
			return nil, err
		}
	}
	if s.db.Policies == nil {
		s.db.Policies = map[string]map[string]string{}
	}
	// Migration: users created before roles existed own their (single-user) org.
	for _, u := range s.db.Users {
		if u.Role == "" {
			u.Role = "owner"
		}
	}
	// Migration v2: accounts created before email verification existed are grandfathered in.
	if s.db.SchemaVersion < 2 {
		for _, u := range s.db.Users {
			if u.EmailVerifiedAt.IsZero() {
				u.EmailVerifiedAt = u.CreatedAt
			}
		}
		s.db.SchemaVersion = 2
	}
	return s, nil
}

// Dir is the data directory.
func (s *Store) Dir() string { return s.dir }

// Read runs fn under a read lock.
func (s *Store) Read(fn func(db *DB)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(&s.db)
}

// Write runs fn under a write lock and persists if fn returns nil.
func (s *Store) Write(fn func(db *DB) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(&s.db); err != nil {
		return err
	}
	return s.flush()
}

func (s *Store) flush() error {
	b, err := json.Marshal(&s.db)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// NewID returns a short random id with a prefix.
func NewID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
