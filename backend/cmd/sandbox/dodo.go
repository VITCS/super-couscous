package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Dodo emulates Dodo Payments: hosted checkout, subscriptions, the customer
// portal, and Standard-Webhooks-signed events back to BugSentry.
type Dodo struct {
	s        *Sandbox
	mu       sync.Mutex
	sessions map[string]*dodoSession
	subs     map[string]*dodoSub
	payments []dodoPayment
	calls    []string
	n        int
}

type dodoSession struct {
	ID, Product, ReturnURL, CancelURL, Email, Name, CustomerID string
	Qty, Trial                                                 int
	Meta                                                       map[string]any
	Paid                                                       bool
}

type dodoSub struct {
	ID, CustomerID, Email, Product, Status string
	Qty, Trial                             int
	Meta                                   map[string]any
	Prev, Next                             time.Time
	CancelAtEnd                            bool
}

type dodoPayment struct {
	ID, Sub, Status string
	Amount          int
	At              time.Time
}

func newDodo(s *Sandbox) *Dodo {
	return &Dodo{s: s, sessions: map[string]*dodoSession{}, subs: map[string]*dodoSub{}}
}

func (d *Dodo) price(product string) int {
	if product == d.s.cfg.ProductAnnual {
		return 38400
	}
	return 4000
}

func (d *Dodo) id(prefix string) string {
	d.n++
	return fmt.Sprintf("%s_sbx%04d", prefix, d.n)
}

func (d *Dodo) routes(m *http.ServeMux) {
	m.HandleFunc("/dodo/", d.api)
	m.HandleFunc("/dodo-checkout/", d.checkout)
	m.HandleFunc("/dodo-portal/", d.portal)
	m.HandleFunc("/dodo", d.dashboard)
	m.HandleFunc("POST /dodo-action", d.action)
}

func (d *Dodo) api(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+d.s.cfg.DodoKey {
		writeJSON(w, 401, map[string]string{"code": "UNAUTHORIZED", "message": "invalid API key"})
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/dodo")
	body := readBody(r)
	d.mu.Lock()
	d.calls = append(d.calls, r.Method+" "+p)
	d.mu.Unlock()
	switch {
	case r.Method == "POST" && p == "/checkouts":
		cart := body["product_cart"].([]any)[0].(map[string]any)
		ses := &dodoSession{Product: cart["product_id"].(string), Qty: int(cart["quantity"].(float64)),
			ReturnURL: str(body["return_url"]), CancelURL: str(body["cancel_url"]), Meta: asMap(body["metadata"])}
		if c := asMap(body["customer"]); c != nil {
			ses.Email, ses.Name, ses.CustomerID = str(c["email"]), str(c["name"]), str(c["customer_id"])
		}
		if sd := asMap(body["subscription_data"]); sd != nil {
			ses.Trial = int(num(sd["trial_period_days"]))
		}
		d.mu.Lock()
		ses.ID = d.id("cks")
		d.sessions[ses.ID] = ses
		d.mu.Unlock()
		writeJSON(w, 200, map[string]any{"session_id": ses.ID, "checkout_url": d.s.cfg.base() + "/dodo-checkout/" + ses.ID})
	case r.Method == "POST" && strings.HasSuffix(p, "/change-plan"):
		id := strings.TrimSuffix(strings.TrimPrefix(p, "/subscriptions/"), "/change-plan")
		d.mu.Lock()
		sub := d.subs[id]
		if sub == nil {
			d.mu.Unlock()
			writeJSON(w, 404, map[string]string{"code": "NOT_FOUND", "message": "subscription not found"})
			return
		}
		oldQty, oldProduct := sub.Qty, sub.Product
		sub.Product, sub.Qty = str(body["product_id"]), int(num(body["quantity"]))
		d.mu.Unlock()
		writeJSON(w, 200, map[string]any{})
		go func() {
			d.send("subscription.plan_changed", d.subData(sub))
			if sub.Status == "active" && (sub.Qty > oldQty || sub.Product != oldProduct) {
				frac := float64(time.Until(sub.Next)) / float64(sub.Next.Sub(sub.Prev))
				amount := int(float64(d.price(sub.Product)*sub.Qty-d.price(oldProduct)*oldQty) * frac)
				if amount > 0 {
					d.pay(sub, amount)
				}
			}
		}()
	case r.Method == "PATCH" && strings.HasPrefix(p, "/subscriptions/"):
		id := strings.TrimPrefix(p, "/subscriptions/")
		d.mu.Lock()
		sub := d.subs[id]
		if sub != nil {
			if v, ok := body["cancel_at_next_billing_date"].(bool); ok {
				sub.CancelAtEnd = v
			}
		}
		d.mu.Unlock()
		if sub == nil {
			writeJSON(w, 404, map[string]string{"code": "NOT_FOUND", "message": "subscription not found"})
			return
		}
		writeJSON(w, 200, d.subData(sub))
		go d.send("subscription.updated", d.subData(sub))
	case r.Method == "POST" && strings.HasPrefix(p, "/customers/") && strings.HasSuffix(p, "/customer-portal/session"):
		cid := strings.TrimSuffix(strings.TrimPrefix(p, "/customers/"), "/customer-portal/session")
		writeJSON(w, 200, map[string]any{"link": d.s.cfg.base() + "/dodo-portal/" + cid + "?return_url=" + url.QueryEscape(r.URL.Query().Get("return_url"))})
	default:
		writeJSON(w, 404, map[string]string{"code": "NOT_FOUND", "message": r.Method + " " + p})
	}
}

func (d *Dodo) subData(sub *dodoSub) map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	return map[string]any{"payload_type": "Subscription", "subscription_id": sub.ID, "product_id": sub.Product, "quantity": sub.Qty,
		"status": sub.Status, "customer": map[string]any{"customer_id": sub.CustomerID, "email": sub.Email}, "metadata": sub.Meta,
		"previous_billing_date": sub.Prev.UTC().Format(time.RFC3339), "next_billing_date": sub.Next.UTC().Format(time.RFC3339),
		"cancel_at_next_billing_date": sub.CancelAtEnd, "trial_period_days": sub.Trial, "payment_frequency_interval": "Month"}
}

// send delivers a Standard Webhooks signed event.
func (d *Dodo) send(event string, data map[string]any) {
	body, _ := json.Marshal(map[string]any{"business_id": "bus_sandbox", "type": event, "timestamp": time.Now().UTC().Format(time.RFC3339), "data": data})
	d.mu.Lock()
	id := d.id("msg")
	d.mu.Unlock()
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(d.s.cfg.DodoSecret, "whsec_"))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	sig := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	d.s.deliver("dodo", event, d.s.cfg.APIURL+"/api/webhooks/dodo", body, map[string]string{"webhook-id": id, "webhook-timestamp": ts, "webhook-signature": sig})
}

func (d *Dodo) pay(sub *dodoSub, amount int) {
	d.mu.Lock()
	pid := d.id("pay")
	d.payments = append(d.payments, dodoPayment{pid, sub.ID, "succeeded", amount, time.Now()})
	meta := sub.Meta
	d.mu.Unlock()
	d.send("payment.succeeded", map[string]any{"payload_type": "Payment", "payment_id": pid, "subscription_id": sub.ID, "total_amount": amount,
		"currency": "USD", "status": "succeeded", "metadata": meta, "customer": map[string]any{"customer_id": sub.CustomerID}})
}

// ---------------- hosted pages ----------------

func (d *Dodo) checkout(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/dodo-checkout/")
	d.mu.Lock()
	ses := d.sessions[id]
	d.mu.Unlock()
	if ses == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPost {
		if r.FormValue("action") == "cancel" {
			http.Redirect(w, r, ses.CancelURL, http.StatusSeeOther)
			return
		}
		d.completeCheckout(ses)
		http.Redirect(w, r, ses.ReturnURL, http.StatusSeeOther)
		return
	}
	plan := "Team (monthly)"
	if ses.Product == d.s.cfg.ProductAnnual {
		plan = "Team (annual)"
	}
	total := d.price(ses.Product) * ses.Qty
	trial := ""
	if ses.Trial > 0 {
		trial = fmt.Sprintf(`<p><span class="chip ok">%d-day free trial</span> You won’t be charged today.</p>`, ses.Trial)
	}
	html := fmt.Sprintf(`<div class="card" style="max-width:480px"><h2>Checkout · BugSentry</h2>
<p><b>%s</b> × %d seats</p><p>Total: <b>$%.2f</b> per period</p>%s
<p>Customer: %s</p><p>Card: <code>4242 4242 4242 4242</code> (sandbox test card)</p>
<form method="post"><button class="btn" name="action" value="pay">Pay with test card</button></form>
<form method="post"><button class="btn s" name="action" value="cancel">Cancel and go back</button></form></div>`,
		plan, ses.Qty, float64(total)/100, trial, esc(ses.Email+ses.CustomerID))
	d.s.render(w, "Dodo Payments checkout", 0, template.HTML(html))
}

func (d *Dodo) completeCheckout(ses *dodoSession) {
	d.mu.Lock()
	if ses.Paid {
		d.mu.Unlock()
		return
	}
	ses.Paid = true
	cid := ses.CustomerID
	if cid == "" {
		cid = d.id("cus")
	}
	now := time.Now()
	sub := &dodoSub{ID: d.id("sub"), CustomerID: cid, Email: ses.Email, Product: ses.Product, Qty: ses.Qty, Trial: ses.Trial, Meta: ses.Meta, Status: "active", Prev: now}
	if ses.Trial > 0 {
		sub.Next = now.AddDate(0, 0, ses.Trial)
	} else if ses.Product == d.s.cfg.ProductAnnual {
		sub.Next = now.AddDate(1, 0, 0)
	} else {
		sub.Next = now.AddDate(0, 1, 0)
	}
	d.subs[sub.ID] = sub
	d.mu.Unlock()
	d.send("subscription.active", d.subData(sub))
	if ses.Trial == 0 {
		d.pay(sub, d.price(sub.Product)*sub.Qty)
	}
}

func (d *Dodo) portal(w http.ResponseWriter, r *http.Request) {
	cid := strings.TrimPrefix(r.URL.Path, "/dodo-portal/")
	ret := r.URL.Query().Get("return_url")
	b := &strings.Builder{}
	fmt.Fprintf(b, `<div class="card"><h2>Customer portal · %s</h2><p class="muted">Payment method: Visa •••• 4242</p><table><tr><th>Subscription</th><th>Seats</th><th>Status</th><th>Next billing</th></tr>`, esc(cid))
	d.mu.Lock()
	for _, s := range d.subs {
		if s.CustomerID == cid {
			fmt.Fprintf(b, `<tr><td><code>%s</code></td><td>%d</td><td>%s%s</td><td>%s</td></tr>`, s.ID, s.Qty, s.Status, map[bool]string{true: " (cancels at period end)", false: ""}[s.CancelAtEnd], s.Next.Format("Jan 2, 2006"))
		}
	}
	b.WriteString(`</table><h2 style="margin-top:12px">Receipts</h2><table>`)
	for _, p := range d.payments {
		if sub := d.subs[p.Sub]; sub != nil && sub.CustomerID == cid {
			fmt.Fprintf(b, `<tr><td><code>%s</code></td><td>$%.2f</td><td>%s</td></tr>`, p.ID, float64(p.Amount)/100, p.At.Format("15:04:05"))
		}
	}
	d.mu.Unlock()
	if ret != "" {
		fmt.Fprintf(b, `</table><p><a class="btn s" href="%s">Return to BugSentry</a></p></div>`, esc(ret))
	} else {
		b.WriteString(`</table></div>`)
	}
	d.s.render(w, "Dodo Payments portal", 0, template.HTML(b.String()))
}

func (d *Dodo) dashboard(w http.ResponseWriter, r *http.Request) {
	b := &strings.Builder{}
	b.WriteString(`<div class="card"><h2>Subscriptions</h2><table><tr><th>ID</th><th>Customer</th><th>Plan</th><th>Seats</th><th>Status</th><th>Next</th><th>Simulate</th></tr>`)
	d.mu.Lock()
	for _, s := range d.subs {
		fmt.Fprintf(b, `<tr><td><code>%s</code></td><td>%s<br><span class="muted">%s</span></td><td>%s</td><td>%d</td><td>%s%s</td><td>%s</td><td class="row">`,
			s.ID, esc(s.Email), s.CustomerID, s.Product, s.Qty, s.Status, map[bool]string{true: " · cancels at end", false: ""}[s.CancelAtEnd], s.Next.Format("Jan 2 15:04"))
		for _, a := range [][2]string{{"renew", "Renew now"}, {"hold", "Fail renewal (on hold)"}, {"cancel", "Cancel now"}} {
			fmt.Fprintf(b, `<form method="post" action="/dodo-action"><input type="hidden" name="sub" value="%s"><button class="btn s" name="do" value="%s">%s</button></form>`, s.ID, a[0], a[1])
		}
		b.WriteString(`</td></tr>`)
	}
	b.WriteString(`</table></div><div class="card"><h2>Payments</h2><table><tr><th>ID</th><th>Subscription</th><th>Amount</th><th>When</th></tr>`)
	for _, p := range d.payments {
		fmt.Fprintf(b, `<tr><td><code>%s</code></td><td>%s</td><td>$%.2f</td><td>%s</td></tr>`, p.ID, p.Sub, float64(p.Amount)/100, p.At.Format("15:04:05"))
	}
	b.WriteString(`</table></div><div class="card"><h2>API calls from BugSentry</h2><pre>`)
	b.WriteString(esc(strings.Join(d.calls, "\n")))
	b.WriteString(`</pre></div>`)
	d.mu.Unlock()
	d.s.render(w, "Dodo Payments", 0, template.HTML(b.String()))
}

func (d *Dodo) action(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	sub := d.subs[r.FormValue("sub")]
	d.mu.Unlock()
	if sub != nil {
		switch r.FormValue("do") {
		case "renew":
			d.mu.Lock()
			sub.Prev, sub.Next, sub.Status = time.Now(), time.Now().AddDate(0, 1, 0), "active"
			d.mu.Unlock()
			d.send("subscription.renewed", d.subData(sub))
			d.pay(sub, d.price(sub.Product)*sub.Qty)
		case "hold":
			d.mu.Lock()
			sub.Status = "on_hold"
			d.mu.Unlock()
			d.send("subscription.on_hold", d.subData(sub))
		case "cancel":
			d.mu.Lock()
			sub.Status = "cancelled"
			d.mu.Unlock()
			d.send("subscription.cancelled", d.subData(sub))
		}
	}
	http.Redirect(w, r, "/dodo", http.StatusSeeOther)
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}
