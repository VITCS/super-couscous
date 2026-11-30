package api

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/store"
)

// requireAdmin wraps an authenticated handler and allows platform admins only.
// Admins are the emails listed in BUGSENTRY_ADMIN_EMAILS.
func (a *API) requireAdmin(next http.HandlerFunc) http.Handler {
	return a.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if !userFrom(r).IsAdmin {
			writeErr(w, http.StatusForbidden, "admin access required")
			return
		}
		next(w, r)
	})
}

func (a *API) isAdminEmail(email string) bool {
	_, ok := a.admins[strings.ToLower(strings.TrimSpace(email))]
	return ok
}

func monthStart(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
}

// mrrCents is monthly recurring revenue from paying subscriptions.
func mrrCents(sub *store.Subscription) int {
	p, _ := planByID(sub.Plan)
	if sub.Status != "active" || sub.CancelAtPeriodEnd || p.ContactSales {
		return 0
	}
	if sub.Interval == "year" {
		return p.SeatPriceAnnual * sub.Seats
	}
	return p.SeatPriceMonthly * sub.Seats
}

func (a *API) adminOverview(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{}
	_ = a.st.Write(func(db *store.DB) error {
		now := time.Now()
		ms := monthStart(now)
		byPlan := map[string]int{}
		byStatus := map[string]int{}
		mrr := 0
		for _, o := range db.Orgs {
			s := ensureSub(db, o.ID, now)
			byPlan[s.Plan]++
			byStatus[s.Status]++
			mrr += mrrCents(s)
		}
		usage := map[string]int{}
		lines := 0
		for _, e := range db.Usage {
			if !e.At.Before(ms) {
				usage[e.Kind]++
				if e.Kind == "scan" {
					lines += e.Lines
				}
			}
		}
		revenue := 0
		for _, inv := range db.Invoices {
			if inv.Status == "paid" && !inv.CreatedAt.Before(ms) {
				revenue += inv.AmountCents
			}
		}
		active := 0
		for _, u := range db.Users {
			if now.Sub(u.LastLoginAt) < 30*24*time.Hour {
				active++
			}
		}
		leads := map[string]int{}
		for _, l := range db.Leads {
			leads[l.Kind]++
		}
		openFindings := 0
		for _, f := range db.Findings {
			if f.Status == "open" {
				openFindings++
			}
		}
		out["users"] = len(db.Users)
		out["activeUsers30d"] = active
		out["orgs"] = len(db.Orgs)
		out["projects"] = len(db.Projects)
		out["byPlan"] = byPlan
		out["byStatus"] = byStatus
		out["mrrCents"] = mrr
		out["revenueThisMonthCents"] = revenue
		out["usageThisMonth"] = usage
		out["linesScannedThisMonth"] = lines
		out["leads"] = leads
		out["openFindings"] = openFindings
		return nil
	})
	writeJSON(w, 200, out)
}

type adminOrgRow struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	CreatedAt    time.Time          `json:"createdAt"`
	Subscription store.Subscription `json:"subscription"`
	Members      []string           `json:"members"`
	Projects     int                `json:"projects"`
	ScansPeriod  int                `json:"scansThisPeriod"`
	ScanLimit    int                `json:"scanLimit"`
	OpenFindings int                `json:"openFindings"`
	MRRCents     int                `json:"mrrCents"`
}

func (a *API) adminOrgs(w http.ResponseWriter, r *http.Request) {
	rows := []adminOrgRow{}
	q := strings.ToLower(r.URL.Query().Get("q"))
	_ = a.st.Write(func(db *store.DB) error {
		now := time.Now()
		for _, o := range db.Orgs {
			s := ensureSub(db, o.ID, now)
			p, _ := planByID(s.Plan)
			row := adminOrgRow{ID: o.ID, Name: o.Name, CreatedAt: o.CreatedAt, Subscription: *s, Members: []string{},
				ScansPeriod: countUsage(db, o.ID, "scan", s.CurrentPeriodStart), ScanLimit: p.MaxScansPerPeriod, MRRCents: mrrCents(s)}
			for _, u := range db.Users {
				if u.OrgID == o.ID {
					row.Members = append(row.Members, u.Email)
				}
			}
			for _, x := range db.Projects {
				if x.OrgID == o.ID {
					row.Projects++
				}
			}
			for _, f := range db.Findings {
				if f.OrgID == o.ID && f.Status == "open" {
					row.OpenFindings++
				}
			}
			if q != "" && !strings.Contains(strings.ToLower(o.Name+" "+strings.Join(row.Members, " ")), q) {
				continue
			}
			rows = append(rows, row)
		}
		return nil
	})
	sort.Slice(rows, func(i, j int) bool { return rows[i].CreatedAt.After(rows[j].CreatedAt) })
	writeJSON(w, 200, rows)
}

// adminUpdateSubscription lets an admin comp a plan, change seats/status, or
// end the current period immediately (to test renewals and cancellations).
func (a *API) adminUpdateSubscription(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Plan      string `json:"plan"`
		Seats     int    `json:"seats"`
		Status    string `json:"status"`
		Interval  string `json:"interval"`
		EndPeriod bool   `json:"endPeriodNow"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	id := r.PathValue("id")
	var out *store.Subscription
	err := a.st.Write(func(db *store.DB) error {
		found := false
		for _, o := range db.Orgs {
			if o.ID == id {
				found = true
			}
		}
		if !found {
			return errNotFound
		}
		now := time.Now()
		s := ensureSub(db, id, now)
		if in.Plan != "" {
			if _, ok := planByID(in.Plan); !ok {
				return &LimitError{"unknown plan"}
			}
			if in.Plan != s.Plan {
				s.Plan, s.CurrentPeriodStart, s.CancelAtPeriodEnd = in.Plan, now, false
				s.CurrentPeriodEnd = addPeriod(now, s.Interval)
				s.TrialEndsAt = time.Time{}
				if s.Status == "trialing" {
					s.Status = "active"
				}
			}
		}
		if in.Interval == "month" || in.Interval == "year" {
			s.Interval = in.Interval
		}
		if in.Seats > 0 {
			s.Seats = in.Seats
		}
		switch in.Status {
		case "":
		case "active", "trialing", "past_due", "canceled":
			s.Status = in.Status
		default:
			return &LimitError{"status must be active, trialing, past_due or canceled"}
		}
		if in.EndPeriod {
			s.CurrentPeriodEnd = now.Add(-time.Second)
			ensureSub(db, id, now)
		}
		s.UpdatedAt = now
		cp := *s
		out = &cp
		return nil
	})
	if err == errNotFound {
		writeErr(w, 404, "org not found")
		return
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, out)
}

func (a *API) adminUsers(w http.ResponseWriter, r *http.Request) {
	type row struct {
		ID          string    `json:"id"`
		Email       string    `json:"email"`
		Name        string    `json:"name"`
		OrgID       string    `json:"orgId"`
		OrgName     string    `json:"orgName"`
		IsAdmin     bool      `json:"isAdmin"`
		HasAPIToken bool      `json:"hasApiToken"`
		LoginCount  int       `json:"loginCount"`
		LastLoginAt time.Time `json:"lastLoginAt,omitzero"`
		CreatedAt   time.Time `json:"createdAt"`
	}
	out := []row{}
	a.st.Read(func(db *store.DB) {
		names := map[string]string{}
		for _, o := range db.Orgs {
			names[o.ID] = o.Name
		}
		for _, u := range db.Users {
			out = append(out, row{u.ID, u.Email, u.Name, u.OrgID, names[u.OrgID], u.IsAdmin, u.APIToken != "", u.LoginCount, u.LastLoginAt, u.CreatedAt})
		}
	})
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	writeJSON(w, 200, out)
}

func (a *API) adminLeads(w http.ResponseWriter, r *http.Request) {
	out := []store.Lead{}
	a.st.Read(func(db *store.DB) {
		for i := len(db.Leads) - 1; i >= 0; i-- {
			out = append(out, *db.Leads[i])
		}
	})
	writeJSON(w, 200, out)
}

func (a *API) adminUsage(w http.ResponseWriter, r *http.Request) {
	type row struct {
		store.UsageEvent
		OrgName string `json:"orgName"`
	}
	out := []row{}
	org := r.URL.Query().Get("org")
	a.st.Read(func(db *store.DB) {
		names := map[string]string{}
		for _, o := range db.Orgs {
			names[o.ID] = o.Name
		}
		for i := len(db.Usage) - 1; i >= 0 && len(out) < 300; i-- {
			e := db.Usage[i]
			if org != "" && e.OrgID != org {
				continue
			}
			out = append(out, row{UsageEvent: *e, OrgName: names[e.OrgID]})
		}
	})
	writeJSON(w, 200, out)
}

func (a *API) adminInvoices(w http.ResponseWriter, r *http.Request) {
	type row struct {
		store.Invoice
		OrgName string `json:"orgName"`
	}
	out := []row{}
	a.st.Read(func(db *store.DB) {
		names := map[string]string{}
		for _, o := range db.Orgs {
			names[o.ID] = o.Name
		}
		for i := len(db.Invoices) - 1; i >= 0; i-- {
			out = append(out, row{Invoice: *db.Invoices[i], OrgName: names[db.Invoices[i].OrgID]})
		}
	})
	writeJSON(w, 200, out)
}
