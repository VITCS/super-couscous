package api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/engine"
	"github.com/VITCS/super-couscous/backend/internal/report"
	"github.com/VITCS/super-couscous/backend/internal/scm"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

const (
	maxPRFiles      = 300
	maxFetchedFiles = 150
)

var providerTitle = map[string]string{"github": "GitHub", "gitlab": "GitLab", "bitbucket": "Bitbucket", provBBServer: "Bitbucket Data Center", provGitea: "Gitea"}

// suggestion builds a suggested-change block for single-line fixes.
func suggestion(provider, content string, f engine.RawFinding) string {
	if f.Fix == nil || f.Line != f.EndLine {
		return ""
	}
	lines := strings.Split(content, "\n")
	if f.Line < 1 || f.Line > len(lines) || !strings.Contains(lines[f.Line-1], f.Fix.Original) {
		return ""
	}
	fence := "```suggestion"
	if provider == "gitlab" {
		fence = "```suggestion:-0+0"
	}
	return fence + "\n" + strings.Replace(lines[f.Line-1], f.Fix.Original, f.Fix.Replacement, 1) + "\n```"
}

// ---------------- suppressions (dismissals fed back to triage) ----------------

func suppressedMap(db *store.DB, orgID string) map[string]*store.Suppression {
	out := map[string]*store.Suppression{}
	now := time.Now()
	for _, s := range db.Suppressions {
		if s.OrgID == orgID && !expired(s.Expires, now) {
			out[s.Fingerprint] = s
		}
	}
	return out
}

func suppressionReason(s *store.Suppression) string {
	r := fmt.Sprintf("Dismissed on %s by %s", providerTitle[s.Source], s.By)
	if s.Reason != "" {
		r += ": " + s.Reason
	}
	return r
}

// addSuppression records a dismissal and ignores matching open findings. Caller holds the write lock.
func addSuppression(db *store.DB, s store.Suppression) bool {
	for _, x := range db.Suppressions {
		if x.OrgID == s.OrgID && x.Fingerprint == s.Fingerprint {
			return false
		}
	}
	s.ID, s.CreatedAt = store.NewID("sup"), time.Now()
	if s.RuleID == "" || s.Path == "" {
		if it := findPRItem(db, s.OrgID, s.Fingerprint); it != nil {
			s.RuleID, s.Path = it.RuleID, it.Path
		}
	}
	db.Suppressions = append(db.Suppressions, &s)
	for _, f := range db.Findings {
		if f.OrgID == s.OrgID && f.Fingerprint == s.Fingerprint && f.Status == "open" {
			setResolution(f, "ignored", s.Resolution, s.Expires, suppressionReason(&s), s.By+" ("+providerTitle[s.Source]+")")
		}
	}
	return true
}

// removeSuppression reopens a dismissed finding. Caller holds the write lock.
func removeSuppression(db *store.DB, orgID, fp string) bool {
	removed := false
	kept := db.Suppressions[:0]
	for _, x := range db.Suppressions {
		if x.OrgID == orgID && x.Fingerprint == fp {
			removed = true
			continue
		}
		kept = append(kept, x)
	}
	db.Suppressions = kept
	for _, f := range db.Findings {
		if f.OrgID == orgID && f.Fingerprint == fp && f.Status == "ignored" && strings.HasPrefix(f.TriageReason, "Dismissed on ") {
			clearResolution(f, "open", "Reopened from a code review")
		}
	}
	return removed
}

func findPRItem(db *store.DB, orgID, fp string) *store.PRFinding {
	for i := len(db.PRScans) - 1; i >= 0; i-- {
		s := db.PRScans[i]
		if s.OrgID != orgID {
			continue
		}
		for j := range s.Items {
			if s.Items[j].Fingerprint == fp {
				return &s.Items[j]
			}
		}
	}
	return nil
}

// applyCommand runs a /bugsentry command from a review reply and returns the reply text.
func (a *API) applyCommand(orgID, source, fp string, cmd scm.Command, by, link string) string {
	var reply string
	_ = a.st.Write(func(db *store.DB) error {
		switch cmd.Action {
		case "ignore":
			label := resolutionTitle[cmd.Resolution]
			if cmd.Resolution == resAcceptedRisk && cmd.Reason == "" {
				reply = "An accepted risk needs a reason, e.g. `/bugsentry accepted-risk 90d internal only, behind the VPN`."
				return nil
			}
			now := time.Now()
			expires := riskExpiry(cmd.Resolution, cmd.ReviewDays, now)
			if addSuppression(db, store.Suppression{OrgID: orgID, Fingerprint: fp, Reason: cmd.Reason, Source: source, By: by, Link: link,
				Resolution: cmd.Resolution, Expires: expires}) {
				reply = fmt.Sprintf("✓ Marked as **%s** in BugSentry. Future scans won't report this finding", strings.ToLower(label))
				if !expires.IsZero() {
					reply += fmt.Sprintf(" until %s, when it reopens for review", expires.Format("Jan 2, 2006"))
				}
				reply += "."
			} else {
				reply = "This finding is already dismissed in BugSentry. Reply `/bugsentry reopen` first to change the label."
			}
			if cmd.Reason == "" {
				reply += " Tip: add a reason, e.g. `/bugsentry false-positive input is validated upstream`."
			}
		case "ignore-file":
			it := findPRItem(db, orgID, fp)
			if it == nil {
				reply = "BugSentry couldn't find this finding's rule. Use `/bugsentry ignore` instead."
				return nil
			}
			reason := cmd.Reason
			if reason == "" {
				reason = "Ignored for this file from a code review"
			}
			db.Memories = append(db.Memories, &store.Memory{ID: store.NewID("mem"), OrgID: orgID, RuleID: it.RuleID, PathGlob: it.Path,
				Reason: reason, CreatedBy: by + " (" + providerTitle[source] + ")", CreatedAt: time.Now(), Resolution: resFalsePositive})
			addSuppression(db, store.Suppression{OrgID: orgID, Fingerprint: fp, Reason: reason, Source: source, By: by, Link: link, Resolution: resFalsePositive})
			reply = fmt.Sprintf("✓ BugSentry will ignore `%s` in `%s` from now on (saved as a team memory).", it.RuleID, it.Path)
		case "reopen":
			if removeSuppression(db, orgID, fp) {
				reply = "✓ Reopened. BugSentry will report this finding again."
			} else {
				reply = "This finding isn't ignored."
			}
		}
		return nil
	})
	return reply
}

// ---------------- the shared review ----------------

func (a *API) finishPRScan(id string, fn func(s *store.PRScan)) {
	_ = a.st.Write(func(db *store.DB) error {
		for _, s := range db.PRScans {
			if s.ID == id {
				fn(s)
				s.CompletedAt = time.Now()
			}
		}
		return nil
	})
}

// runReview scans a pull/merge request through any provider.
func (a *API) runReview(p scm.Provider, s store.PRScan) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	fail := func(stage string, err error) {
		log.Printf("%s review %s %s#%d %s: %v", p.Name(), s.ID, s.Repo, s.Number, stage, err)
		a.finishPRScan(s.ID, func(x *store.PRScan) { x.Status, x.Error = "failed", stage+": "+err.Error() })
	}
	if err := p.StartStatus(ctx); err != nil {
		fail("start status", err)
		return
	}
	finish := func(conclusion, title, summary string, anns []scm.Annotation) {
		if err := p.FinishStatus(ctx, conclusion, title, summary, anns); err != nil {
			log.Printf("%s finish status %s: %v", p.Name(), s.ID, err)
		}
	}
	if err := a.st.Write(func(db *store.DB) error { return checkLimit(db, s.OrgID, "scan") }); err != nil {
		finish("neutral", "Scan limit reached", err.Error(), nil)
		a.finishPRScan(s.ID, func(x *store.PRScan) { x.Status, x.Conclusion, x.Error = "skipped", "neutral", err.Error() })
		return
	}

	changed, err := p.ChangedFiles(ctx)
	if err != nil {
		finish("neutral", "BugSentry couldn't read the changes", err.Error(), nil)
		fail("list changes", err)
		return
	}
	var files []engine.File
	added := map[string]map[int]bool{}
	for _, cf := range changed {
		if cf.Removed || engine.Skip(cf.Path) || len(files) >= maxFetchedFiles {
			continue
		}
		content, err := p.FileContent(ctx, cf.Path)
		if err != nil || len(content) > 1<<20 || strings.ContainsRune(content, 0) {
			continue
		}
		files = append(files, engine.File{Path: cf.Path, Content: content})
		added[cf.Path] = scm.AddedLines(cf.Patch)
	}
	content := map[string]string{}
	for _, f := range files {
		content[f.Path] = f.Content
	}

	// existing BugSentry threads; people resolving them = dismissals
	threads, err := p.Threads(ctx)
	if err != nil {
		log.Printf("%s list threads %s: %v", p.Name(), s.ID, err)
	}
	dismissed := 0
	_ = a.st.Write(func(db *store.DB) error {
		sup := suppressedMap(db, s.OrgID)
		for _, t := range threads {
			if t.ResolvedByHuman && t.Fingerprint != "" && sup[t.Fingerprint] == nil {
				if addSuppression(db, store.Suppression{OrgID: s.OrgID, Fingerprint: t.Fingerprint, Reason: "thread resolved", Source: p.Name(), By: t.ResolvedBy, Link: s.URL}) {
					dismissed++
				}
			}
		}
		return nil
	})

	ca := a.analyzeChange(s.OrgID, files, added)
	hits, excluded, memHits := ca.Items, ca.Excluded, ca.MemoryHits

	// status / check
	var anns []scm.Annotation
	items := []store.PRFinding{}
	current := map[string]bool{}
	for _, h := range hits {
		current[h.Fingerprint] = true
		anns = append(anns, scm.Annotation{Path: h.Path, StartLine: h.Line, EndLine: max(h.Line, h.EndLine), Level: h.Level,
			Title: fmt.Sprintf("[%s] %s", h.Severity, h.Title), Message: h.Message + "\n\nRule: " + h.RuleID})
		items = append(items, store.PRFinding{RuleID: h.RuleID, Title: h.Title, Severity: h.Severity, Product: h.Product,
			Path: h.Path, Line: h.Line, Mode: h.Mode, HasFix: h.Fix != nil, Fingerprint: h.Fingerprint})
	}
	conclusion, title, blocking := report.Verdict(hits)
	summary := report.Markdown(len(files), ca.Rules, hits, len(excluded))
	finish(conclusion, title, summary, anns)

	// new inline comments (dedupe against open threads)
	// don't re-post where a thread already exists, unless BugSentry itself closed
	// it as fixed and the issue came back
	open := map[string]bool{}
	for _, t := range threads {
		if t.Fingerprint != "" && !t.ResolvedByBot {
			open[t.Fingerprint] = true
		}
	}
	var comments []scm.Comment
	for _, h := range hits {
		if (h.Mode != "comment" && h.Mode != "block") || open[h.Fingerprint] {
			continue
		}
		sev := strings.ToUpper(h.Severity[:1]) + h.Severity[1:]
		body := fmt.Sprintf("**%s · %s** (`%s`)\n\n%s", sev, h.Title, h.RuleID, h.Message)
		if h.CWE != "" {
			body += " " + h.CWE + "."
		}
		if sg := suggestion(p.Name(), content[h.Path], h.RawFinding); sg != "" {
			body += "\n\nSuggested fix:\n" + sg
		}
		if h.Mode == "block" {
			body += "\n\n_This rule blocks merging until fixed or triaged._"
		}
		body += "\n\nNot a real issue? Reply `/bugsentry false-positive <reason>`, `/bugsentry by-design <reason>` or " +
			"`/bugsentry accepted-risk 90d <reason>`, or resolve this thread, and BugSentry will remember."
		comments = append(comments, scm.Comment{Path: h.Path, Line: h.Line, Body: body + "\n\n" + scm.Marker(h.Fingerprint)})
	}
	posted := 0
	if len(comments) > 0 {
		summary := fmt.Sprintf("BugSentry found %d issue(s) on lines changed here.", len(comments))
		if err := p.PostComments(ctx, summary, comments); err != nil {
			log.Printf("%s post comments %s: %v", p.Name(), s.ID, err)
		} else {
			posted = len(comments)
		}
	}

	// auto-resolve threads whose issue is gone (fixed) or was triaged in BugSentry
	resolved := 0
	short := s.HeadSHA
	if len(short) > 7 {
		short = short[:7]
	}
	for _, t := range threads {
		if t.Resolved || t.Fingerprint == "" || current[t.Fingerprint] {
			continue
		}
		msg := "✓ Fixed in " + short + ". Resolving."
		if excluded[t.Fingerprint] {
			msg = "✓ Triaged in BugSentry, so this is no longer reported. Resolving."
		}
		if err := p.Reply(ctx, t, msg); err != nil {
			log.Printf("%s reply %s: %v", p.Name(), s.ID, err)
		}
		if err := p.Resolve(ctx, t); err != nil {
			log.Printf("%s resolve %s: %v", p.Name(), s.ID, err)
			continue
		}
		resolved++
	}

	_ = a.st.Write(func(db *store.DB) error {
		recordUsage(db, store.UsageEvent{OrgID: s.OrgID, Kind: "scan", Trigger: p.Name() + "_pr", Files: ca.Stats.Files, Lines: ca.Stats.Lines})
		for _, id := range memHits {
			for _, m := range db.Memories {
				if m.ID == id {
					m.Hits++
				}
			}
		}
		return nil
	})
	a.finishPRScan(s.ID, func(x *store.PRScan) {
		x.Status, x.Conclusion, x.FilesScanned, x.Comments, x.Blocking, x.Items = "completed", conclusion, len(files), posted, blocking, items
		x.Resolved, x.Dismissed = resolved, dismissed
	})
}

// newPRScan records a running scan and returns a copy.
func (a *API) newPRScan(s store.PRScan) store.PRScan {
	s.ID, s.Status, s.Items, s.CreatedAt = store.NewID("prs"), "running", []store.PRFinding{}, time.Now()
	_ = a.st.Write(func(db *store.DB) error {
		cp := s
		db.PRScans = append(db.PRScans, &cp)
		if len(db.PRScans) > 2000 {
			db.PRScans = db.PRScans[len(db.PRScans)-2000:]
		}
		return nil
	})
	return s
}

// startReview runs a review in the background.
func (a *API) startReview(p scm.Provider, s store.PRScan) {
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		a.runReview(p, s)
	}()
}

// GET /api/suppressions — findings dismissed from code reviews
func (a *API) listSuppressions(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	out := []store.Suppression{}
	a.st.Read(func(db *store.DB) {
		for i := len(db.Suppressions) - 1; i >= 0; i-- {
			if db.Suppressions[i].OrgID == u.OrgID {
				out = append(out, *db.Suppressions[i])
			}
		}
	})
	writeJSON(w, 200, out)
}

// DELETE /api/suppressions/{id} — reopen a dismissed finding
func (a *API) deleteSuppression(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	found := false
	_ = a.st.Write(func(db *store.DB) error {
		for _, s := range db.Suppressions {
			if s.ID == r.PathValue("id") && s.OrgID == u.OrgID {
				found = removeSuppression(db, u.OrgID, s.Fingerprint)
				break
			}
		}
		return nil
	})
	if !found {
		writeErr(w, 404, "not found")
		return
	}
	w.WriteHeader(204)
}

// changeAnalysis is what a scan of a change found on its added lines.
type changeAnalysis struct {
	Items      []report.Item   // on added lines, not triaged away, most severe first
	Excluded   map[string]bool // fingerprints on added lines that the team triaged away
	MemoryHits []string        // memory ids that matched (counted by the caller)
	Rules      int
	Stats      engine.Stats
}

// analyzeChange scans the new versions of changed files with the org's rules
// and keeps findings on added lines, minus anything already ignored,
// dismissed on a PR, or matched by a triage memory. added maps a path to its
// added line numbers; PR reviews and the change-scan API both use it.
func (a *API) analyzeChange(orgID string, files []engine.File, added map[string]map[int]bool) changeAnalysis {
	var rules []*engine.Compiled
	ignored := map[string]bool{}
	var memories []*store.Memory
	a.st.Read(func(db *store.DB) {
		rules = compileEnabled(db, orgID)
		for _, f := range db.Findings {
			if f.OrgID == orgID && (f.Status == "ignored" || f.Status == "provisionally_ignored") {
				ignored[f.Fingerprint] = true
			}
		}
		for fp := range suppressedMap(db, orgID) {
			ignored[fp] = true
		}
		for _, m := range db.Memories {
			if m.OrgID == orgID {
				cp := *m
				memories = append(memories, &cp)
			}
		}
	})
	res := engine.Scan(files, rules)
	out := changeAnalysis{Items: []report.Item{}, Excluded: map[string]bool{}, Rules: len(rules), Stats: res.Stats}
	seen := map[string]bool{}
	a.st.Read(func(db *store.DB) {
	next:
		for _, f := range res.Findings {
			onChanged := false
			for l := f.Line; l <= max(f.Line, f.EndLine); l++ {
				if added[f.Path][l] {
					onChanged = true
				}
			}
			if !onChanged || seen[f.Fingerprint] {
				continue
			}
			seen[f.Fingerprint] = true
			if ignored[f.Fingerprint] {
				out.Excluded[f.Fingerprint] = true
				continue
			}
			for _, m := range memories {
				if memoryMatches(m, f) {
					out.MemoryHits = append(out.MemoryHits, m.ID)
					out.Excluded[f.Fingerprint] = true
					continue next
				}
			}
			out.Items = append(out.Items, report.NewItem(f, modeFor(db, orgID, f.RuleID, f.Severity)))
		}
	})
	report.Sort(out.Items)
	return out
}
