package api

import (
	"errors"
	"path"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/engine"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

var (
	errConflict = errors.New("conflict")
	errNotFound = errors.New("not found")
)

// Policy modes, mirroring rule boards: what happens when a rule fires.
var validModes = map[string]bool{"monitor": true, "comment": true, "block": true, "disabled": true}

func defaultMode(sev string) string {
	if sev == engine.SevCritical {
		return "block"
	}
	if sev == engine.SevHigh {
		return "comment"
	}
	return "monitor"
}

// modeFor returns the effective policy mode for a rule in an org. Caller holds a lock.
func modeFor(db *store.DB, orgID, ruleID, sev string) string {
	if m, ok := db.Policies[orgID][ruleID]; ok {
		return m
	}
	// dependency/malware findings inherit from their product
	if strings.HasPrefix(ruleID, "malware.") {
		return "block"
	}
	return defaultMode(sev)
}

// orgRules returns builtin + custom rules for an org with their modes. Caller holds a lock.
func orgRules(db *store.DB, orgID string) []engine.Rule {
	rules := engine.Builtin()
	for _, r := range db.Rules {
		if r.OrgID == orgID {
			rules = append(rules, *r)
		}
	}
	return rules
}

func compileEnabled(db *store.DB, orgID string) []*engine.Compiled {
	var out []*engine.Compiled
	for _, r := range orgRules(db, orgID) {
		if modeFor(db, orgID, r.ID, r.Severity) == "disabled" {
			continue
		}
		c, err := engine.Compile(r)
		if err == nil {
			out = append(out, c)
		}
	}
	return out
}

func memoryMatches(m *store.Memory, f engine.RawFinding) bool {
	if expired(m.Expires, time.Now()) {
		return false
	}
	if m.RuleID != "*" && m.RuleID != f.RuleID {
		return false
	}
	if m.PathGlob == "" || m.PathGlob == "**" {
		return true
	}
	if strings.HasSuffix(m.PathGlob, "/**") {
		return strings.HasPrefix(f.Path, strings.TrimSuffix(m.PathGlob, "**"))
	}
	ok, _ := path.Match(m.PathGlob, f.Path)
	return ok
}

// runScan scans a project's working copy and reconciles findings.
func (a *API) runScan(orgID, projectID, trigger string) (*store.Scan, error) {
	if err := a.st.Write(func(db *store.DB) error { return checkLimit(db, orgID, "scan") }); err != nil {
		return nil, err
	}
	files, err := a.st.LoadFiles(projectID)
	if err != nil {
		return nil, err
	}
	var rules []*engine.Compiled
	a.st.Read(func(db *store.DB) { rules = compileEnabled(db, orgID) })
	res := engine.Scan(files, rules)

	now := time.Now()
	scan := &store.Scan{ID: store.NewID("scn"), OrgID: orgID, ProjectID: projectID, Status: "completed", Trigger: trigger,
		Stats: res.Stats, Counts: map[string]int{}, Dependencies: res.Dependencies, CreatedAt: now}

	err = a.st.Write(func(db *store.DB) error {
		reopenExpiredRisks(db, orgID, now)
		var project *store.Project
		for _, p := range db.Projects {
			if p.ID == projectID && p.OrgID == orgID {
				project = p
			}
		}
		if project == nil {
			return errNotFound
		}
		existing := map[string]*store.Finding{}
		for _, f := range db.Findings {
			if f.ProjectID == projectID {
				existing[f.Fingerprint] = f
			}
		}
		seen := map[string]bool{}
		sup := suppressedMap(db, orgID)
		for _, raw := range res.Findings {
			if seen[raw.Fingerprint] {
				continue
			}
			seen[raw.Fingerprint] = true
			mode := modeFor(db, orgID, raw.RuleID, raw.Severity)
			if f, ok := existing[raw.Fingerprint]; ok {
				f.RawFinding = raw
				f.ScanID, f.LastSeen, f.Mode = scan.ID, now, mode
				f.SnippetStart = engine.SnippetStart(raw.Line)
				if f.Status == "fixed" {
					f.Status, f.TriageReason = "open", "Reintroduced after being fixed"
				}
				continue
			}
			nf := &store.Finding{RawFinding: raw, ID: store.NewID("fnd"), OrgID: orgID, ProjectID: projectID, ScanID: scan.ID,
				Status: "open", Mode: mode, FirstSeen: now, LastSeen: now, SnippetStart: engine.SnippetStart(raw.Line)}
			if sp := sup[raw.Fingerprint]; sp != nil {
				setResolution(nf, "ignored", sp.Resolution, sp.Expires, suppressionReason(sp), sp.By+" ("+providerTitle[sp.Source]+")")
			}
			for _, m := range db.Memories {
				if nf.Status == "open" && m.OrgID == orgID && memoryMatches(m, raw) {
					setResolution(nf, "provisionally_ignored", m.Resolution, m.Expires, "Memory: "+m.Reason, "BugSentry memory")
					m.Hits++
					break
				}
			}
			db.Findings = append(db.Findings, nf)
			scan.New++
		}
		for fp, f := range existing {
			if !seen[fp] && f.Status != "fixed" {
				if f.Status == "open" {
					scan.Fixed++
				}
				f.Status, f.TriageReason, f.LastSeen = "fixed", "No longer detected", now
			}
		}
		for _, f := range db.Findings {
			if f.ProjectID == projectID && f.Status == "open" {
				scan.Counts[f.Severity]++
				scan.Counts["open"]++
				if f.Mode == "block" {
					scan.Blocking++
				}
			}
		}
		db.Scans = append(db.Scans, scan)
		recordUsage(db, store.UsageEvent{OrgID: orgID, Kind: "scan", ProjectID: projectID, Trigger: trigger, Files: res.Stats.Files, Lines: res.Stats.Lines, At: now})
		project.LastScanID, project.LastScanAt = scan.ID, now
		project.FileCount = res.Stats.Files
		return nil
	})
	if err != nil {
		return nil, err
	}
	return scan, nil
}
