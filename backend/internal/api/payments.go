package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/dodo"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

// PaymentsConfig enables Dodo Payments. When Dodo is nil, billing runs in
// "manual" mode: plan changes apply immediately and invoices are recorded
// without charging anyone (useful for local development and tests).
type PaymentsConfig struct {
	Dodo              *dodo.Client
	WebhookSecret     string
	ProductTeamMonth  string // Dodo product id for Team, billed monthly (price per seat)
	ProductTeamAnnual string // Dodo product id for Team, billed yearly (price per seat)
	AppURL            string // public URL of the web app, for checkout/portal return links
}

// WithPayments attaches a payment provider configuration.
func (a *API) WithPayments(cfg PaymentsConfig) *API {
	cfg.AppURL = strings.TrimRight(cfg.AppURL, "/")
	a.pay = cfg
	return a
}

func (a *API) dodoEnabled() bool { return a.pay.Dodo != nil }

func (a *API) productFor(interval string) string {
	if interval == "year" {
		return a.pay.ProductTeamAnnual
	}
	return a.pay.ProductTeamMonth
}

func (a *API) intervalForProduct(productID string) string {
	switch productID {
	case a.pay.ProductTeamAnnual:
		return "year"
	case a.pay.ProductTeamMonth:
		return "month"
	}
	return ""
}

func dodoErr(w http.ResponseWriter, err error) {
	var ae *dodo.APIError
	if errors.As(err, &ae) {
		log.Printf("dodo error: %v", err)
		writeErr(w, http.StatusBadGateway, "The payment provider rejected the request: "+ae.Message)
		return
	}
	log.Printf("dodo error: %v", err)
	writeErr(w, http.StatusBadGateway, "Couldn't reach the payment provider. Please try again.")
}

// changePlanDodo handles plan changes when Dodo Payments is enabled.
// New paid subscriptions go through hosted checkout; existing ones are
// changed or cancelled through the Dodo API and confirmed by webhooks.
func (a *API) changePlanDodo(w http.ResponseWriter, r *http.Request, p Plan, seats int, interval string) {
	u := userFrom(r)
	var sub store.Subscription
	hadTrial := false
	_ = a.st.Write(func(db *store.DB) error {
		sub = *ensureSub(db, u.OrgID, time.Now())
		for _, inv := range db.Invoices {
			if inv.OrgID == u.OrgID && inv.Plan == p.ID {
				hadTrial = true
			}
		}
		for _, c := range db.Checkouts {
			if c.OrgID == u.OrgID && c.Plan == p.ID && c.Trial {
				hadTrial = true
			}
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	hasDodoSub := sub.Provider == "dodo" && sub.ProviderSubscriptionID != ""

	// Downgrade to Free = cancel at the end of the paid period.
	if p.ID == "free" {
		if !hasDodoSub {
			writeLimitOr500(w, &LimitError{"You're already on the Free plan."})
			return
		}
		if err := a.pay.Dodo.SetCancelAtPeriodEnd(ctx, sub.ProviderSubscriptionID, true); err != nil {
			dodoErr(w, err)
			return
		}
		a.updateSub(u.OrgID, func(s *store.Subscription) { s.CancelAtPeriodEnd = true })
		a.writeBilling(w, u.OrgID)
		return
	}

	product := a.productFor(interval)
	if product == "" {
		writeErr(w, 500, "Dodo product for this billing interval isn't configured")
		return
	}

	// Existing Dodo subscription: change seats/interval with proration.
	if hasDodoSub && sub.Plan == p.ID {
		if err := a.pay.Dodo.ChangePlan(ctx, sub.ProviderSubscriptionID, product, seats); err != nil {
			dodoErr(w, err)
			return
		}
		a.updateSub(u.OrgID, func(s *store.Subscription) {
			s.Seats, s.Interval, s.ProductID, s.CancelAtPeriodEnd = seats, interval, product, false
		})
		a.writeBilling(w, u.OrgID)
		return
	}

	// New subscription: hosted checkout. The webhook activates the plan.
	req := dodo.CheckoutRequest{
		ProductCart: []dodo.CartItem{{ProductID: product, Quantity: seats}},
		ReturnURL:   a.pay.AppURL + "/billing?checkout=success",
		CancelURL:   a.pay.AppURL + "/billing?checkout=cancelled",
		Metadata:    map[string]string{"org_id": u.OrgID, "user_id": u.ID, "plan": p.ID, "interval": interval},
	}
	trial := 0
	if !hadTrial {
		trial = p.TrialDays
	}
	req.SubscriptionData = &dodo.SubscriptionData{TrialPeriodDays: trial}
	if sub.ProviderCustomerID != "" {
		req.Customer = &dodo.Customer{CustomerID: sub.ProviderCustomerID}
	} else {
		req.Customer = &dodo.Customer{Email: u.Email, Name: u.Name}
	}
	res, err := a.pay.Dodo.CreateCheckout(ctx, req)
	if err != nil {
		dodoErr(w, err)
		return
	}
	_ = a.st.Write(func(db *store.DB) error {
		db.Checkouts = append(db.Checkouts, &store.Checkout{ID: res.SessionID, OrgID: u.OrgID, UserID: u.ID, Plan: p.ID,
			Interval: interval, Seats: seats, Trial: trial > 0, URL: res.CheckoutURL, CreatedAt: time.Now()})
		return nil
	})
	writeJSON(w, 200, map[string]string{"checkoutUrl": res.CheckoutURL, "sessionId": res.SessionID})
}

func (a *API) updateSub(orgID string, fn func(*store.Subscription)) {
	_ = a.st.Write(func(db *store.DB) error {
		s := ensureSub(db, orgID, time.Now())
		fn(s)
		s.UpdatedAt = time.Now()
		return nil
	})
}

func (a *API) writeBilling(w http.ResponseWriter, orgID string) {
	var out map[string]any
	_ = a.st.Write(func(db *store.DB) error { out = billingView(db, orgID); return nil })
	out["paymentsProvider"] = map[bool]string{true: "dodo", false: "manual"}[a.dodoEnabled()]
	writeJSON(w, 200, out)
}

// billingPortal returns a Dodo customer-portal link (payment method, invoices).
func (a *API) billingPortal(w http.ResponseWriter, r *http.Request) {
	if !a.dodoEnabled() {
		writeErr(w, 400, "Payments aren't connected, so there is no billing portal.")
		return
	}
	u, ok := a.requireManager(w, r)
	if !ok {
		return
	}
	var customerID string
	a.st.Read(func(db *store.DB) {
		for _, s := range db.Subscriptions {
			if s.OrgID == u.OrgID {
				customerID = s.ProviderCustomerID
			}
		}
	})
	if customerID == "" {
		writeErr(w, 400, "No payment details on file yet. Upgrade to a paid plan first.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	link, err := a.pay.Dodo.PortalLink(ctx, customerID, a.pay.AppURL+"/billing")
	if err != nil {
		dodoErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"url": link})
}

// ---------------- webhook ----------------

func mapDodoStatus(eventType, status string) string {
	switch eventType {
	case "subscription.on_hold", "subscription.past_due", "subscription.paused":
		return "past_due"
	}
	switch status {
	case "on_hold", "past_due", "paused":
		return "past_due"
	}
	return "active"
}

// dodoWebhook receives Dodo Payments events. It verifies the Standard
// Webhooks signature on the raw body, de-duplicates by webhook-id, and
// updates subscriptions and invoices. Always responds quickly.
func (a *API) dodoWebhook(w http.ResponseWriter, r *http.Request) {
	if !a.dodoEnabled() || a.pay.WebhookSecret == "" {
		writeErr(w, 503, "payments webhook not configured")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, 400, "could not read body")
		return
	}
	id := r.Header.Get("webhook-id")
	if err := dodo.VerifyWebhook(a.pay.WebhookSecret, id, r.Header.Get("webhook-timestamp"), r.Header.Get("webhook-signature"), body, time.Now()); err != nil {
		log.Printf("dodo webhook rejected: %v", err)
		writeErr(w, 401, "invalid signature")
		return
	}
	var ev dodo.Event
	var data dodo.EventData
	if json.Unmarshal(body, &ev) != nil || json.Unmarshal(ev.Data, &data) != nil {
		writeErr(w, 400, "invalid payload")
		return
	}
	result := "ignored"
	_ = a.st.Write(func(db *store.DB) error {
		for _, seen := range db.WebhookIDs {
			if seen == id {
				result = "duplicate"
				return nil
			}
		}
		db.WebhookIDs = append(db.WebhookIDs, id)
		if len(db.WebhookIDs) > 2000 {
			db.WebhookIDs = db.WebhookIDs[len(db.WebhookIDs)-2000:]
		}
		result = a.applyDodoEvent(db, ev.Type, data)
		return nil
	})
	log.Printf("dodo webhook %s %s sub=%s pay=%s -> %s", id, ev.Type, data.SubscriptionID, data.PaymentID, result)
	writeJSON(w, 200, map[string]string{"result": result})
}

// orgForEvent finds the org via checkout metadata or a known subscription id.
func orgForEvent(db *store.DB, d dodo.EventData) string {
	if org := d.MetaString("org_id"); org != "" {
		for _, o := range db.Orgs {
			if o.ID == org {
				return org
			}
		}
	}
	if d.SubscriptionID != "" {
		for _, s := range db.Subscriptions {
			if s.ProviderSubscriptionID == d.SubscriptionID {
				return s.OrgID
			}
		}
	}
	if d.Customer.CustomerID != "" {
		for _, s := range db.Subscriptions {
			if s.ProviderCustomerID == d.Customer.CustomerID {
				return s.OrgID
			}
		}
	}
	return ""
}

func (a *API) applyDodoEvent(db *store.DB, eventType string, d dodo.EventData) string {
	orgID := orgForEvent(db, d)
	if orgID == "" {
		return "unknown org"
	}
	now := time.Now()
	sub := ensureSub(db, orgID, now)

	switch {
	case strings.HasPrefix(eventType, "subscription."):
		switch eventType {
		case "subscription.cancelled", "subscription.expired", "subscription.failed":
			if sub.ProviderSubscriptionID != "" && d.SubscriptionID != "" && sub.ProviderSubscriptionID != d.SubscriptionID {
				return "stale subscription"
			}
			sub.Plan, sub.Status, sub.Interval, sub.Seats = "free", "active", "month", 1
			sub.ProviderSubscriptionID, sub.ProductID, sub.CancelAtPeriodEnd = "", "", false
			// Free is billed by BugSentry itself again, so its monthly period (and
			// scan allowance) keeps rolling. The Dodo customer id is kept for re-subscribing.
			sub.Provider = "manual"
			sub.TrialEndsAt = time.Time{}
			sub.CurrentPeriodStart, sub.CurrentPeriodEnd = now, addPeriod(now, "month")
			sub.UpdatedAt = now
			return "downgraded to free"
		}
		interval := a.intervalForProduct(d.ProductID)
		if interval == "" {
			interval = d.MetaString("interval")
		}
		plan := d.MetaString("plan")
		if plan == "" {
			plan = "team"
		}
		sub.Provider = "dodo"
		sub.Plan = plan
		if interval != "" {
			sub.Interval = interval
		}
		if d.SubscriptionID != "" {
			sub.ProviderSubscriptionID = d.SubscriptionID
		}
		if d.Customer.CustomerID != "" {
			sub.ProviderCustomerID = d.Customer.CustomerID
		}
		if d.ProductID != "" {
			sub.ProductID = d.ProductID
		}
		if d.Quantity > 0 {
			sub.Seats = d.Quantity
		}
		if t := dodo.ParseTime(d.PreviousBillingDate); !t.IsZero() {
			sub.CurrentPeriodStart = t
		}
		if t := dodo.ParseTime(d.NextBillingDate); !t.IsZero() {
			sub.CurrentPeriodEnd = t
		}
		sub.CancelAtPeriodEnd = d.CancelAtNextBillingDate
		sub.Status = mapDodoStatus(eventType, d.Status)
		// During a trial, Dodo's first billing date is the trial end.
		if sub.Status == "active" && d.TrialPeriodDays > 0 && eventType == "subscription.active" &&
			sub.CurrentPeriodEnd.Sub(now) <= time.Duration(d.TrialPeriodDays+1)*24*time.Hour {
			sub.Status = "trialing"
			sub.TrialEndsAt = sub.CurrentPeriodEnd
			addInvoiceRef(db, sub, 0, "usd", "paid", fmt.Sprintf("Team plan · %d-day free trial", d.TrialPeriodDays), d.SubscriptionID+":trial")
		}
		sub.UpdatedAt = now
		return "subscription " + sub.Status

	case eventType == "payment.succeeded" || eventType == "payment.failed":
		if d.SubscriptionID != "" && sub.ProviderSubscriptionID == "" {
			sub.ProviderSubscriptionID = d.SubscriptionID
		}
		if d.Customer.CustomerID != "" && sub.ProviderCustomerID == "" {
			sub.ProviderCustomerID = d.Customer.CustomerID
		}
		status := "paid"
		if eventType == "payment.failed" {
			status = "failed"
		}
		p, _ := planByID(sub.Plan)
		desc := fmt.Sprintf("%s plan · %d seat(s)", p.Name, sub.Seats)
		if status == "failed" {
			desc += " · payment failed"
		}
		cur := strings.ToLower(d.Currency)
		if cur == "" {
			cur = "usd"
		}
		if !addInvoiceRef(db, sub, d.TotalAmount, cur, status, desc, d.PaymentID) {
			return "duplicate payment"
		}
		return "invoice " + status
	}
	return "ignored"
}

// addInvoiceRef records a provider invoice once per provider reference.
func addInvoiceRef(db *store.DB, sub *store.Subscription, amount int, currency, status, desc, ref string) bool {
	if ref != "" {
		for _, inv := range db.Invoices {
			if inv.ProviderRef == ref {
				inv.Status = status
				return false
			}
		}
	}
	db.Invoices = append(db.Invoices, &store.Invoice{
		ID: store.NewID("inv"), OrgID: sub.OrgID, Plan: sub.Plan, Interval: sub.Interval, Seats: sub.Seats,
		AmountCents: amount, Currency: currency, Status: status, PeriodStart: sub.CurrentPeriodStart, PeriodEnd: sub.CurrentPeriodEnd,
		Description: desc, Provider: "dodo", ProviderRef: ref, CreatedAt: time.Now(),
	})
	return true
}
