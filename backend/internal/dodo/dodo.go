// Package dodo is a minimal client for the Dodo Payments REST API
// (https://docs.dodopayments.com) covering what BugSentry needs:
// hosted checkout, plan/seat changes, cancellation, the customer portal,
// and Standard Webhooks signature verification.
package dodo

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	TestBaseURL = "https://test.dodopayments.com"
	LiveBaseURL = "https://live.dodopayments.com"
)

// Client calls the Dodo Payments API.
type Client struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// New returns a client for "test" or "live" mode.
func New(apiKey, mode string) *Client {
	base := TestBaseURL
	if mode == "live" {
		base = LiveBaseURL
	}
	return &Client{BaseURL: base, APIKey: apiKey, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// APIError is a non-2xx response from Dodo.
type APIError struct {
	Status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("dodo payments: %s (%d %s)", e.Message, e.Status, e.Code)
	}
	return fmt.Sprintf("dodo payments: HTTP %d %s", e.Status, e.Code)
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("dodo payments: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		e := &APIError{Status: res.StatusCode}
		_ = json.Unmarshal(raw, e)
		return e
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// CartItem is one product line in a checkout.
type CartItem struct {
	ProductID string `json:"product_id"`
	Quantity  int    `json:"quantity"`
}

// Customer identifies who is paying: an existing customer_id, or email/name for a new one.
type Customer struct {
	CustomerID string `json:"customer_id,omitempty"`
	Email      string `json:"email,omitempty"`
	Name       string `json:"name,omitempty"`
}

// CheckoutRequest is POST /checkouts.
type CheckoutRequest struct {
	ProductCart      []CartItem        `json:"product_cart"`
	Customer         *Customer         `json:"customer,omitempty"`
	ReturnURL        string            `json:"return_url,omitempty"`
	CancelURL        string            `json:"cancel_url,omitempty"`
	Metadata         map[string]string `json:"metadata,omitempty"`
	SubscriptionData *SubscriptionData `json:"subscription_data,omitempty"`
}

// SubscriptionData overrides product subscription settings at checkout.
type SubscriptionData struct {
	TrialPeriodDays int `json:"trial_period_days"`
}

// CheckoutResponse is the hosted checkout session.
type CheckoutResponse struct {
	SessionID   string `json:"session_id"`
	CheckoutURL string `json:"checkout_url"`
}

// CreateCheckout starts a hosted checkout session.
func (c *Client) CreateCheckout(ctx context.Context, r CheckoutRequest) (*CheckoutResponse, error) {
	var out CheckoutResponse
	if err := c.do(ctx, http.MethodPost, "/checkouts", r, &out); err != nil {
		return nil, err
	}
	if out.CheckoutURL == "" {
		return nil, errors.New("dodo payments: checkout session has no checkout_url")
	}
	return &out, nil
}

// ChangePlan switches product and/or quantity on a subscription.
func (c *Client) ChangePlan(ctx context.Context, subscriptionID, productID string, quantity int) error {
	body := map[string]any{"product_id": productID, "quantity": quantity, "proration_billing_mode": "prorated_immediately"}
	return c.do(ctx, http.MethodPost, "/subscriptions/"+url.PathEscape(subscriptionID)+"/change-plan", body, nil)
}

// SetCancelAtPeriodEnd schedules (true) or withdraws (false) cancellation at the next billing date.
func (c *Client) SetCancelAtPeriodEnd(ctx context.Context, subscriptionID string, cancel bool) error {
	return c.do(ctx, http.MethodPatch, "/subscriptions/"+url.PathEscape(subscriptionID), map[string]any{"cancel_at_next_billing_date": cancel}, nil)
}

// PortalLink returns a customer-portal URL where the customer manages payment methods and invoices.
func (c *Client) PortalLink(ctx context.Context, customerID, returnURL string) (string, error) {
	q := url.Values{}
	if returnURL != "" {
		q.Set("return_url", returnURL)
	}
	path := "/customers/" + url.PathEscape(customerID) + "/customer-portal/session"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out struct {
		Link string `json:"link"`
	}
	if err := c.do(ctx, http.MethodPost, path, nil, &out); err != nil {
		return "", err
	}
	return out.Link, nil
}

// ---------------- webhooks ----------------

// ErrBadSignature means the webhook could not be authenticated.
var ErrBadSignature = errors.New("invalid webhook signature")

// WebhookTolerance is how far webhook-timestamp may drift from now.
const WebhookTolerance = 5 * time.Minute

// VerifyWebhook checks a Standard Webhooks signature:
// base64(HMAC-SHA256(key, "{id}.{timestamp}.{body}")), key = base64-decoded secret after "whsec_".
func VerifyWebhook(secret, id, timestamp, signatures string, body []byte, now time.Time) error {
	if id == "" || timestamp == "" || signatures == "" {
		return ErrBadSignature
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return ErrBadSignature
	}
	if d := now.Sub(time.Unix(ts, 0)); d > WebhookTolerance || d < -WebhookTolerance {
		return fmt.Errorf("%w: timestamp outside tolerance", ErrBadSignature)
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		return fmt.Errorf("webhook secret is not valid base64: %w", err)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + timestamp + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, part := range strings.Fields(signatures) {
		version, sig, ok := strings.Cut(part, ",")
		if !ok || version != "v1" {
			continue
		}
		got, err := base64.StdEncoding.DecodeString(sig)
		if err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return ErrBadSignature
}

// Sign produces a v1 signature header value (used by tests and local tooling).
func Sign(secret, id, timestamp string, body []byte) string {
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + timestamp + "."))
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// Event is the webhook envelope.
type Event struct {
	BusinessID string          `json:"business_id"`
	Type       string          `json:"type"`
	Timestamp  string          `json:"timestamp"`
	Data       json.RawMessage `json:"data"`
}

// EventData holds the subscription and payment fields BugSentry reads.
// Fields are optional because payload shapes differ by event type.
type EventData struct {
	PayloadType             string         `json:"payload_type"`
	SubscriptionID          string         `json:"subscription_id"`
	PaymentID               string         `json:"payment_id"`
	ProductID               string         `json:"product_id"`
	Quantity                int            `json:"quantity"`
	Status                  string         `json:"status"`
	Customer                Customer       `json:"customer"`
	Metadata                map[string]any `json:"metadata"`
	NextBillingDate         string         `json:"next_billing_date"`
	PreviousBillingDate     string         `json:"previous_billing_date"`
	CancelAtNextBillingDate bool           `json:"cancel_at_next_billing_date"`
	TrialPeriodDays         int            `json:"trial_period_days"`
	PaymentFrequencyInt     string         `json:"payment_frequency_interval"`
	TotalAmount             int            `json:"total_amount"`
	Currency                string         `json:"currency"`
	CreatedAt               string         `json:"created_at"`
}

// MetaString reads a metadata value as a string.
func (d EventData) MetaString(k string) string {
	switch v := d.Metadata[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

// ParseTime parses Dodo's ISO-8601 timestamps; zero on failure.
func ParseTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
