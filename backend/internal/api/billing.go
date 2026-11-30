package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/store"
)

// Plan describes a price point and its limits. -1 means unlimited.
type Plan struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Tagline           string   `json:"tagline"`
	SeatPriceMonthly  int      `json:"seatPriceMonthlyCents"` // per seat, billed monthly
	SeatPriceAnnual   int      `json:"seatPriceAnnualCents"`  // per seat per month, billed yearly
	ContactSales      bool     `json:"contactSales"`
	MaxProjects       int      `json:"maxProjects"`
	MaxScansPerPeriod int      `json:"maxScansPerPeriod"`
	MaxCustomRules    int      `json:"maxCustomRules"`
	MaxSeats          int      `json:"maxSeats"`
	CLIUpload         bool     `json:"cliUpload"`
	TrialDays         int      `json:"trialDays"`
	Features          []string `json:"features"`
}

// Plans is the price list shown on /pricing and enforced by the API.
var Plans = []Plan{
	{ID: "free", Name: "Free", Tagline: "For open source and small teams getting started",
		MaxProjects: 3, MaxScansPerPeriod: 50, MaxCustomRules: 3, MaxSeats: 10,
		Features: []string{"3 projects", "50 scans per month", "Code, dependency and secrets scanning", "Autofix and triage memories", "Up to 3 custom rules", "Rule playground"}},
	{ID: "team", Name: "Team", Tagline: "For teams shipping to production every day",
		SeatPriceMonthly: 4000, SeatPriceAnnual: 3200, MaxProjects: -1, MaxScansPerPeriod: 2000, MaxCustomRules: -1, MaxSeats: 250, CLIUpload: true, TrialDays: 14,
		Features: []string{"Unlimited projects", "2,000 scans per month", "Unlimited custom rules", "CLI and CI uploads with org policies", "Block-mode policies in CI", "14-day free trial"}},
	{ID: "enterprise", Name: "Enterprise", Tagline: "For organizations with compliance and scale needs",
		ContactSales: true, MaxProjects: -1, MaxScansPerPeriod: -1, MaxCustomRules: -1, MaxSeats: -1, CLIUpload: true,
		Features: []string{"Everything in Team", "Unlimited scans", "Unlimited seats", "SSO and audit exports (roadmap)", "Dedicated support"}},
}

func planByID(id string) (Plan, bool) {
	for _, p := range Plans {
		if p.ID == id {
			return p, true
		}
	}
	return Plan{}, false
}

// LimitError is returned when an action exceeds the org's plan.
type LimitError struct{ Msg string }

func (e *LimitError) Error() string { return e.Msg }

func writeLimitOr500(w http.ResponseWriter, err error) {
	var le *LimitError
	if errors.As(err, &le) {
		writeJSON(w, http.StatusPaymentRequired, map[string]string{"error": le.Msg, "code": "plan_limit"})
		return
	}
	writeErr(w, 500, err.Error())
}

func addPeriod(t time.Time, interval string) time.Time {
	if interval == "year" {
		return t.AddDate(1, 0, 0)
	}
	return t.AddDate(0, 1, 0)
}

func priceCents(p Plan, interval string, seats int) int {
	if interval == "year" {
		return p.SeatPriceAnnual * 12 * seats
	}
	return p.SeatPriceMonthly * seats
}

func addInvoice(db *store.DB, sub *store.Subscription, amount int, desc string, start, end time.Time) {
	db.Invoices = append(db.Invoices, &store.Invoice{
		ID: store.NewID("inv"), OrgID: sub.OrgID, Plan: sub.Plan, Interval: sub.Interval, Seats: sub.Seats,
		AmountCents: amount, Currency: "usd", Status: "paid", PeriodStart: start, PeriodEnd: end,
		Description: desc, CreatedAt: time.Now(),
	})
}

// ensureSub returns the org's subscription, creating a Free one and rolling
// expired periods forward (trial end, renewal, scheduled cancellation).
// Caller must hold the write lock.
func ensureSub(db *store.DB, orgID string, now time.Time) *store.Subscription {
	var sub *store.Subscription
	for _, s := range db.Subscriptions {
		if s.OrgID == orgID {
			sub = s
		}
	}
	if sub == nil {
		sub = &store.Subscription{OrgID: orgID, Plan: "free", Status: "active", Interval: "month", Seats: 1, Provider: "manual",
			CurrentPeriodStart: now, CurrentPeriodEnd: addPeriod(now, "month"), CreatedAt: now, UpdatedAt: now}
		db.Subscriptions = append(db.Subscriptions, sub)
	}
	// Provider-managed subscriptions are renewed and cancelled by webhooks.
	for i := 0; i < 36 && sub.Provider != "dodo" && !now.Before(sub.CurrentPeriodEnd); i++ {
		start := sub.CurrentPeriodEnd
		switch {
		case sub.CancelAtPeriodEnd || sub.Status == "canceled":
			sub.Plan, sub.Status, sub.Interval, sub.Seats, sub.CancelAtPeriodEnd = "free", "active", "month", 1, false
			sub.TrialEndsAt = time.Time{}
		case sub.Status == "trialing":
			sub.Status = "active"
		}
		sub.CurrentPeriodStart, sub.CurrentPeriodEnd = start, addPeriod(start, sub.Interval)
		sub.UpdatedAt = now
		if p, _ := planByID(sub.Plan); !p.ContactSales && p.SeatPriceMonthly > 0 {
			addInvoice(db, sub, priceCents(p, sub.Interval, sub.Seats), fmt.Sprintf("%s plan · %d seat(s) · renewal", p.Name, sub.Seats), sub.CurrentPeriodStart, sub.CurrentPeriodEnd)
		}
	}
	return sub
}

func countUsage(db *store.DB, orgID, kind string, since time.Time) int {
	n := 0
	for _, e := range db.Usage {
		if e.OrgID == orgID && e.Kind == kind && !e.At.Before(since) {
			n++
		}
	}
	return n
}

func recordUsage(db *store.DB, e store.UsageEvent) {
	e.ID = store.NewID("use")
	if e.At.IsZero() {
		e.At = time.Now()
	}
	db.Usage = append(db.Usage, &e)
}

// checkLimit enforces plan limits. Caller holds the write lock.
func checkLimit(db *store.DB, orgID, what string) error {
	sub := ensureSub(db, orgID, time.Now())
	p, _ := planByID(sub.Plan)
	upgrade := " Upgrade your plan on the Billing page."
	switch what {
	case "project":
		n := 0
		for _, x := range db.Projects {
			if x.OrgID == orgID {
				n++
			}
		}
		if p.MaxProjects >= 0 && n >= p.MaxProjects {
			return &LimitError{fmt.Sprintf("The %s plan includes %d projects and you have %d.%s", p.Name, p.MaxProjects, n, upgrade)}
		}
	case "scan":
		n := countUsage(db, orgID, "scan", sub.CurrentPeriodStart)
		if p.MaxScansPerPeriod >= 0 && n >= p.MaxScansPerPeriod {
			return &LimitError{fmt.Sprintf("You've used all %d scans in this billing period (resets %s).%s", p.MaxScansPerPeriod, sub.CurrentPeriodEnd.Format("Jan 2"), upgrade)}
		}
	case "rule":
		n := 0
		for _, r := range db.Rules {
			if r.OrgID == orgID {
				n++
			}
		}
		if p.MaxCustomRules >= 0 && n >= p.MaxCustomRules {
			return &LimitError{fmt.Sprintf("The %s plan includes %d custom rules.%s", p.Name, p.MaxCustomRules, upgrade)}
		}
	case "cli":
		if !p.CLIUpload {
			return &LimitError{"Uploading scans from the CLI or CI needs the Team plan." + upgrade}
		}
	}
	return nil
}

// -------- handlers --------

func (a *API) listPlans(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, Plans) }

type usageSummary struct {
	Scans       int `json:"scans"`
	Projects    int `json:"projects"`
	CustomRules int `json:"customRules"`
	Members     int `json:"members"`
	LinesThis   int `json:"linesScanned"`
}

func billingView(db *store.DB, orgID string) map[string]any {
	sub := ensureSub(db, orgID, time.Now())
	p, _ := planByID(sub.Plan)
	u := usageSummary{Scans: countUsage(db, orgID, "scan", sub.CurrentPeriodStart)}
	for _, x := range db.Projects {
		if x.OrgID == orgID {
			u.Projects++
		}
	}
	for _, x := range db.Rules {
		if x.OrgID == orgID {
			u.CustomRules++
		}
	}
	for _, x := range db.Users {
		if x.OrgID == orgID {
			u.Members++
		}
	}
	for _, e := range db.Usage {
		if e.OrgID == orgID && e.Kind == "scan" && !e.At.Before(sub.CurrentPeriodStart) {
			u.LinesThis += e.Lines
		}
	}
	invoices := []store.Invoice{}
	for i := len(db.Invoices) - 1; i >= 0; i-- {
		if db.Invoices[i].OrgID == orgID {
			invoices = append(invoices, *db.Invoices[i])
		}
	}
	cp := *sub
	members, pending, seatLimit := seatInfo(db, orgID, time.Now())
	return map[string]any{"subscription": cp, "plan": p, "usage": u, "invoices": invoices,
		"seats":            map[string]int{"members": members, "pending": pending, "limit": seatLimit},
		"nextInvoiceCents": map[bool]int{true: 0, false: priceCents(p, sub.Interval, sub.Seats)}[sub.CancelAtPeriodEnd || p.ContactSales]}
}

func (a *API) getBilling(w http.ResponseWriter, r *http.Request) {
	a.writeBilling(w, userFrom(r).OrgID)
}

// changePlan is the self-serve checkout. Provider "manual" activates the plan
// and records invoices without charging a card; swap in Stripe Checkout here.
func (a *API) changePlan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Plan     string `json:"plan"`
		Seats    int    `json:"seats"`
		Interval string `json:"interval"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	p, ok := planByID(in.Plan)
	if !ok {
		writeErr(w, 400, "unknown plan")
		return
	}
	if p.ContactSales {
		writeErr(w, 400, "Enterprise is set up by our sales team. Use the contact form and we'll be in touch.")
		return
	}
	if in.Interval == "" {
		in.Interval = "month"
	}
	if in.Interval != "month" && in.Interval != "year" {
		writeErr(w, 400, "interval must be month or year")
		return
	}
	if in.Seats < 1 {
		in.Seats = 1
	}
	if p.MaxSeats > 0 && in.Seats > p.MaxSeats {
		writeErr(w, 400, fmt.Sprintf("the %s plan allows up to %d seats", p.Name, p.MaxSeats))
		return
	}
	u0, okm := a.requireManager(w, r)
	if !okm {
		return
	}
	if p.SeatPriceMonthly > 0 {
		var members int
		a.st.Read(func(db *store.DB) {
			for _, x := range db.Users {
				if x.OrgID == u0.OrgID {
					members++
				}
			}
		})
		if in.Seats < members {
			writeErr(w, 400, fmt.Sprintf("Your team has %d members, so you need at least %d seats. Remove people on the Team page first.", members, members))
			return
		}
	}
	if a.dodoEnabled() {
		a.changePlanDodo(w, r, p, in.Seats, in.Interval)
		return
	}
	u := userFrom(r)
	var out map[string]any
	err := a.st.Write(func(db *store.DB) error {
		now := time.Now()
		sub := ensureSub(db, u.OrgID, now)
		switch {
		case p.ID == "free":
			if sub.Plan == "free" {
				return &LimitError{"You're already on the Free plan."}
			}
			// downgrade happens at period end so paid time isn't lost
			sub.CancelAtPeriodEnd = true
		case sub.Plan == p.ID && sub.Interval == in.Interval:
			// seat change within the same plan, prorated
			if in.Seats > sub.Seats && sub.Status == "active" {
				frac := float64(sub.CurrentPeriodEnd.Sub(now)) / float64(sub.CurrentPeriodEnd.Sub(sub.CurrentPeriodStart))
				added := in.Seats - sub.Seats
				extra := int(float64(priceCents(p, sub.Interval, added)) * frac)
				sub.Seats = in.Seats
				addInvoice(db, sub, extra, fmt.Sprintf("%s plan · +%d seat(s) · prorated", p.Name, added), now, sub.CurrentPeriodEnd)
			} else {
				sub.Seats = in.Seats
			}
			sub.CancelAtPeriodEnd = false
		default:
			hadTrial := false
			for _, inv := range db.Invoices {
				if inv.OrgID == u.OrgID && inv.Plan == p.ID {
					hadTrial = true
				}
			}
			sub.Plan, sub.Interval, sub.Seats, sub.CancelAtPeriodEnd = p.ID, in.Interval, in.Seats, false
			sub.CurrentPeriodStart = now
			if p.TrialDays > 0 && !hadTrial {
				sub.Status = "trialing"
				sub.TrialEndsAt = now.AddDate(0, 0, p.TrialDays)
				sub.CurrentPeriodEnd = sub.TrialEndsAt
				addInvoice(db, sub, 0, fmt.Sprintf("%s plan · %d-day free trial", p.Name, p.TrialDays), now, sub.CurrentPeriodEnd)
			} else {
				sub.Status = "active"
				sub.CurrentPeriodEnd = addPeriod(now, in.Interval)
				addInvoice(db, sub, priceCents(p, in.Interval, in.Seats), fmt.Sprintf("%s plan · %d seat(s) · %sly", p.Name, in.Seats, in.Interval), now, sub.CurrentPeriodEnd)
			}
		}
		sub.UpdatedAt = now
		out = billingView(db, u.OrgID)
		return nil
	})
	if err != nil {
		writeLimitOr500(w, err)
		return
	}
	out["paymentsProvider"] = "manual"
	writeJSON(w, 200, out)
}

func (a *API) resumePlan(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireManager(w, r)
	if !ok {
		return
	}
	var sub store.Subscription
	_ = a.st.Write(func(db *store.DB) error { sub = *ensureSub(db, u.OrgID, time.Now()); return nil })
	if a.dodoEnabled() && sub.Provider == "dodo" && sub.ProviderSubscriptionID != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := a.pay.Dodo.SetCancelAtPeriodEnd(ctx, sub.ProviderSubscriptionID, false); err != nil {
			dodoErr(w, err)
			return
		}
	}
	a.updateSub(u.OrgID, func(s *store.Subscription) { s.CancelAtPeriodEnd = false })
	a.writeBilling(w, u.OrgID)
}
