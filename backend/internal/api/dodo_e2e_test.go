package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/VITCS/super-couscous/backend/internal/dodo"
	"github.com/VITCS/super-couscous/backend/internal/store"
)

// fakeDodo records requests and answers like the Dodo Payments API.
type fakeDodo struct {
	mu   sync.Mutex
	reqs []recorded
}

type recorded struct {
	Method, Path, Query, Auth string
	Body                      map[string]any
}

func (f *fakeDodo) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.mu.Lock()
		f.reqs = append(f.reqs, recorded{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), body})
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == "/checkouts":
			_, _ = w.Write([]byte(`{"session_id":"cks_test_1","checkout_url":"https://test.checkout.dodopayments.com/session/cks_test_1"}`))
		case r.Method == "POST" && r.URL.Path == "/subscriptions/sub_1/change-plan":
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "PATCH" && r.URL.Path == "/subscriptions/sub_1":
			_, _ = w.Write([]byte(`{"subscription_id":"sub_1"}`))
		case r.Method == "POST" && r.URL.Path == "/customers/cus_1/customer-portal/session":
			_, _ = w.Write([]byte(`{"link":"https://customer.dodopayments.com/portal/abc"}`))
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"code":"NOT_FOUND","message":"no route"}`))
		}
	})
}

func (f *fakeDodo) last() recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[len(f.reqs)-1]
}

func TestDodoPayments(t *testing.T) {
	fd := &fakeDodo{}
	dodoSrv := httptest.NewServer(fd.handler(t))
	defer dodoSrv.Close()

	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("dodo-webhook-test-secret-0123456"))
	st, _ := store.Open(t.TempDir())
	client := &dodo.Client{BaseURL: dodoSrv.URL, APIKey: "dodo_test_key", HTTP: dodoSrv.Client()}
	mb := &mailbox{}
	app := New(st, []byte("test-secret-test-secret-test-secret"), nil).WithMail(mb).WithPayments(PaymentsConfig{
		Dodo: client, WebhookSecret: secret, ProductTeamMonth: "pdt_team_month", ProductTeamAnnual: "pdt_team_year", AppURL: "http://app.test",
	})
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()

	u := newClient(t, srv.URL)
	me, _ := u.must(201, "POST", "/api/auth/signup", map[string]string{"email": "pay@bugsentry.test", "password": "password-123", "name": "Payer"})
	orgID := me["user"].(map[string]any)["orgId"].(string)
	verifyEmail(t, u, mb, "pay@bugsentry.test")

	// 1. Upgrade -> hosted checkout (plan not active until webhook)
	co, _ := u.must(200, "POST", "/api/billing/change", map[string]any{"plan": "team", "seats": 4, "interval": "month"})
	if co["checkoutUrl"] != "https://test.checkout.dodopayments.com/session/cks_test_1" {
		t.Fatalf("expected checkout url, got %v", co)
	}
	req := fd.last()
	cart := req.Body["product_cart"].([]any)[0].(map[string]any)
	meta := req.Body["metadata"].(map[string]any)
	if req.Auth != "Bearer dodo_test_key" || cart["product_id"] != "pdt_team_month" || num(cart["quantity"]) != 4 ||
		meta["org_id"] != orgID || num(req.Body["subscription_data"].(map[string]any)["trial_period_days"]) != 14 ||
		req.Body["customer"].(map[string]any)["email"] != "pay@bugsentry.test" || req.Body["return_url"] != "http://app.test/billing?checkout=success" {
		t.Fatalf("unexpected checkout request: %+v", req)
	}
	if me2, _ := u.must(200, "GET", "/api/me", nil); me2["plan"] != "free" {
		t.Fatal("plan must not activate before the webhook")
	}

	// webhook helper
	send := func(id string, ev map[string]any, tamper bool) (int, map[string]any) {
		body, _ := json.Marshal(ev)
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		sig := dodo.Sign(secret, id, ts, body)
		if tamper {
			body = append(body, ' ')
		}
		r, _ := http.NewRequest("POST", srv.URL+"/api/webhooks/dodo", bytes.NewReader(body))
		r.Header.Set("webhook-id", id)
		r.Header.Set("webhook-timestamp", ts)
		r.Header.Set("webhook-signature", sig)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	trialEnd := time.Now().Add(14 * 24 * time.Hour).UTC().Format(time.RFC3339)
	subData := func(qty int, extra map[string]any) map[string]any {
		d := map[string]any{"payload_type": "Subscription", "subscription_id": "sub_1", "product_id": "pdt_team_month", "quantity": qty,
			"status": "active", "customer": map[string]any{"customer_id": "cus_1", "email": "pay@bugsentry.test"},
			"metadata":              map[string]any{"org_id": orgID, "plan": "team", "interval": "month"},
			"previous_billing_date": time.Now().UTC().Format(time.RFC3339), "next_billing_date": trialEnd, "trial_period_days": 14}
		for k, v := range extra {
			d[k] = v
		}
		return d
	}

	// 2. Bad signature rejected, nothing changes
	if code, _ := send("msg_bad", map[string]any{"type": "subscription.active", "data": subData(4, nil)}, true); code != 401 {
		t.Fatalf("tampered webhook should be 401, got %d", code)
	}

	// 3. subscription.active -> Team, trialing, 4 seats
	if code, out := send("msg_1", map[string]any{"business_id": "bus_1", "type": "subscription.active", "timestamp": time.Now().Format(time.RFC3339), "data": subData(4, nil)}, false); code != 200 || out["result"] != "subscription trialing" {
		t.Fatalf("activation: %d %v", code, out)
	}
	if code, out := send("msg_1", map[string]any{"type": "subscription.active", "data": subData(4, nil)}, false); code != 200 || out["result"] != "duplicate" {
		t.Fatalf("replayed webhook should be a duplicate: %d %v", code, out)
	}
	b, _ := u.must(200, "GET", "/api/billing", nil)
	sub := b["subscription"].(map[string]any)
	if sub["plan"] != "team" || sub["status"] != "trialing" || num(sub["seats"]) != 4 || sub["provider"] != "dodo" || b["paymentsProvider"] != "dodo" {
		t.Fatalf("unexpected subscription after activation: %v", sub)
	}

	// 4. Seat change -> change-plan with proration
	u.must(200, "POST", "/api/billing/change", map[string]any{"plan": "team", "seats": 6, "interval": "month"})
	req = fd.last()
	if req.Path != "/subscriptions/sub_1/change-plan" || num(req.Body["quantity"]) != 6 || req.Body["proration_billing_mode"] != "prorated_immediately" {
		t.Fatalf("unexpected change-plan request: %+v", req)
	}

	// 5. Payment succeeded -> invoice (idempotent by payment_id)
	pay := map[string]any{"type": "payment.succeeded", "data": map[string]any{"payload_type": "Payment", "payment_id": "pay_1", "subscription_id": "sub_1",
		"total_amount": 24000, "currency": "USD", "status": "succeeded", "metadata": map[string]any{"org_id": orgID}}}
	if _, out := send("msg_2", pay, false); out["result"] != "invoice paid" {
		t.Fatalf("payment: %v", out)
	}
	if _, out := send("msg_3", pay, false); out["result"] != "duplicate payment" {
		t.Fatalf("same payment id must not double-invoice: %v", out)
	}
	b, _ = u.must(200, "GET", "/api/billing", nil)
	found := false
	for _, inv := range b["invoices"].([]any) {
		m := inv.(map[string]any)
		if m["providerRef"] == "pay_1" && num(m["amountCents"]) == 24000 && m["status"] == "paid" {
			found = true
		}
	}
	if !found {
		t.Fatalf("paid invoice missing: %v", b["invoices"])
	}

	// 6. Portal link
	portal, _ := u.must(200, "POST", "/api/billing/portal", nil)
	if portal["url"] != "https://customer.dodopayments.com/portal/abc" || fd.last().Query != "return_url=http%3A%2F%2Fapp.test%2Fbilling" {
		t.Fatalf("portal: %v %+v", portal, fd.last())
	}

	// 7. Cancel at period end -> PATCH, then resume
	u.must(200, "POST", "/api/billing/change", map[string]any{"plan": "free"})
	if req = fd.last(); req.Method != "PATCH" || req.Body["cancel_at_next_billing_date"] != true {
		t.Fatalf("cancel request: %+v", req)
	}
	u.must(200, "POST", "/api/billing/resume", nil)
	if req = fd.last(); req.Body["cancel_at_next_billing_date"] != false {
		t.Fatalf("resume request: %+v", req)
	}

	// 8. on_hold -> past_due; renewed -> active again
	send("msg_4", map[string]any{"type": "subscription.on_hold", "data": subData(6, map[string]any{"status": "on_hold"})}, false)
	if b, _ = u.must(200, "GET", "/api/billing", nil); b["subscription"].(map[string]any)["status"] != "past_due" {
		t.Fatal("on_hold should map to past_due")
	}
	send("msg_5", map[string]any{"type": "subscription.renewed", "data": subData(6, map[string]any{"next_billing_date": time.Now().AddDate(0, 1, 0).UTC().Format(time.RFC3339)})}, false)
	if b, _ = u.must(200, "GET", "/api/billing", nil); b["subscription"].(map[string]any)["status"] != "active" || num(b["subscription"].(map[string]any)["seats"]) != 6 {
		t.Fatalf("renewed should be active with 6 seats: %v", b["subscription"])
	}

	// 9. cancelled -> Free; CLI upload no longer allowed
	send("msg_6", map[string]any{"type": "subscription.cancelled", "data": subData(6, map[string]any{"status": "cancelled"})}, false)
	if me3, _ := u.must(200, "GET", "/api/me", nil); me3["plan"] != "free" {
		t.Fatalf("cancelled should downgrade to free, got %v", me3["plan"])
	}
	if b, _ := u.must(200, "GET", "/api/billing", nil); b["subscription"].(map[string]any)["provider"] != "manual" || b["subscription"].(map[string]any)["providerCustomerId"] != "cus_1" {
		t.Fatalf("after cancellation Free must be self-billed but keep the Dodo customer: %v", b["subscription"])
	}

	// 10. Second upgrade: no second trial
	u.must(200, "POST", "/api/billing/change", map[string]any{"plan": "team", "seats": 2, "interval": "year"})
	req = fd.last()
	if num(req.Body["subscription_data"].(map[string]any)["trial_period_days"]) != 0 || req.Body["product_cart"].([]any)[0].(map[string]any)["product_id"] != "pdt_team_year" ||
		req.Body["customer"].(map[string]any)["customer_id"] != "cus_1" {
		t.Fatalf("re-upgrade should reuse customer, use annual product, skip trial: %+v", req.Body)
	}

	// 11. Unknown org events are acknowledged but ignored
	if _, out := send("msg_7", map[string]any{"type": "subscription.active", "data": map[string]any{"subscription_id": "sub_unknown"}}, false); out["result"] != "unknown org" {
		t.Fatalf("unknown org: %v", out)
	}
}
