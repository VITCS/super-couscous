package api

import (
	"fmt"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/store"
)

// Why a finding was dismissed. Teams report on these separately: a false
// positive is noise to tune away, "by design" is intended behaviour, and an
// accepted risk is a real issue someone chose to live with until a review date.
const (
	resFalsePositive = "false_positive"
	resByDesign      = "by_design"
	resAcceptedRisk  = "accepted_risk"
)

var resolutionTitle = map[string]string{
	resFalsePositive: "False positive",
	resByDesign:      "By design",
	resAcceptedRisk:  "Accepted risk",
}

func validResolution(r string) bool { _, ok := resolutionTitle[r]; return ok }

// Review periods offered for accepted risks (days; 0 = no review date).
var reviewPeriods = map[int]bool{0: true, 30: true, 90: true, 180: true, 365: true}

const defaultRiskReviewDays = 90

// riskExpiry returns the review date for an accepted risk.
func riskExpiry(resolution string, days int, now time.Time) time.Time {
	if resolution != resAcceptedRisk || days <= 0 {
		return time.Time{}
	}
	return now.AddDate(0, 0, days)
}

// expired reports whether a review date has passed.
func expired(t, now time.Time) bool { return !t.IsZero() && now.After(t) }

// setResolution marks a finding dismissed with a label. Caller holds the write lock.
func setResolution(f *store.Finding, status, resolution string, expires time.Time, reason, by string) {
	f.Status, f.Resolution, f.ResolutionExpires, f.TriageReason, f.TriagedBy = status, resolution, expires, reason, by
}

// clearResolution reopens or fixes a finding. Caller holds the write lock.
func clearResolution(f *store.Finding, status, reason string) {
	f.Status, f.Resolution, f.ResolutionExpires, f.TriageReason = status, "", time.Time{}, reason
}

// reopenExpiredRisks reopens findings whose accepted-risk review date has
// passed, and drops expired code-review dismissals. Caller holds the write lock.
func reopenExpiredRisks(db *store.DB, orgID string, now time.Time) int {
	n := 0
	for _, f := range db.Findings {
		if f.OrgID == orgID && (f.Status == "ignored" || f.Status == "provisionally_ignored") && expired(f.ResolutionExpires, now) {
			clearResolution(f, "open", fmt.Sprintf("Accepted risk expired on %s: review it again", f.ResolutionExpires.Format("Jan 2, 2006")))
			n++
		}
	}
	kept := db.Suppressions[:0]
	for _, s := range db.Suppressions {
		if s.OrgID == orgID && expired(s.Expires, now) {
			continue
		}
		kept = append(kept, s)
	}
	db.Suppressions = kept
	return n
}

// expireRisks reopens findings whose accepted-risk review date has passed.
// It only takes the write lock when something actually expired.
func (a *API) expireRisks(orgID string) {
	now := time.Now()
	due := false
	a.st.Read(func(db *store.DB) {
		for _, f := range db.Findings {
			if f.OrgID == orgID && (f.Status == "ignored" || f.Status == "provisionally_ignored") && expired(f.ResolutionExpires, now) {
				due = true
				return
			}
		}
		for _, s := range db.Suppressions {
			if s.OrgID == orgID && expired(s.Expires, now) {
				due = true
				return
			}
		}
	})
	if due {
		_ = a.st.Write(func(db *store.DB) error { reopenExpiredRisks(db, orgID, now); return nil })
	}
}
