# Dodo Payments setup

BugSentry bills the **Team** plan through [Dodo Payments](https://dodopayments.com). Without Dodo
configured, the API runs in **manual mode**: plan changes apply immediately and invoices are
recorded, but nobody is charged. That's handy for local development and is what the test suite uses.

## How it works

```
Billing page ──POST /api/billing/change──▶ Go API ──POST /checkouts──▶ Dodo
     ▲                                                               │
     │ redirect to checkout_url ◀────────────────────────────────────┘
     │
 customer pays on Dodo's hosted checkout ──▶ back to /billing?checkout=success
                                                     │ (page polls /api/billing)
Dodo ──signed webhook──▶ POST /api/webhooks/dodo ──▶ subscription + invoices updated
```

| BugSentry action | Dodo API call | Confirmed by webhook |
|---|---|---|
| Upgrade Free → Team | `POST /checkouts` (`product_cart` = Team product × seats, 14-day trial the first time, `metadata.org_id`) | `subscription.active` |
| Change seats / monthly ↔ annual | `POST /subscriptions/{id}/change-plan` (`proration_billing_mode: prorated_immediately`) | `subscription.plan_changed`, `payment.succeeded` |
| Cancel (keep access until period end) | `PATCH /subscriptions/{id}` `{"cancel_at_next_billing_date": true}` | `subscription.updated`, then `subscription.cancelled` |
| Keep plan (undo cancel) | `PATCH /subscriptions/{id}` `{"cancel_at_next_billing_date": false}` | `subscription.updated` |
| "Payment methods & receipts" | `POST /customers/{id}/customer-portal/session?return_url=…` | — |

Webhook handling (`backend/internal/api/payments.go`):

| Event | Effect in BugSentry |
|---|---|
| `subscription.active` | Team plan, seats = quantity, period from billing dates; `trialing` during a trial |
| `subscription.renewed`, `.plan_changed`, `.updated`, `.unpaused` | Status active; seats, interval and period synced |
| `subscription.on_hold`, `.past_due`, `.paused` | Status `past_due` |
| `subscription.cancelled`, `.expired`, `.failed` | Back to Free |
| `payment.succeeded` / `payment.failed` | Invoice recorded as paid/failed (once per `payment_id`) |

Every webhook is authenticated with the Standard Webhooks signature (HMAC-SHA256 over
`id.timestamp.body` with the `whsec_` secret, 5-minute tolerance) and de-duplicated by `webhook-id`.
Requests with a bad signature get `401`.

## 1. Create the products (Dodo dashboard, Test mode first)

Create two **subscription** products. Customers pay unit price × quantity, and BugSentry sends the
seat count as the quantity.

| Product | Price | Billing | Trial |
|---|---|---|---|
| BugSentry Team (monthly) | $40.00 per unit | every 1 month | 0 days (BugSentry sets it at checkout) |
| BugSentry Team (annual) | $384.00 per unit | every 1 year | 0 days |

Copy both product IDs (`pdt_…`).

> Check that the product charges per unit, so that quantity multiplies the price, and that the
> customer can't change the quantity at checkout.

## 2. API key
Developer → API Keys → create a **test** key (`dodo_test_…`) with write access to checkouts,
subscriptions and customers.

## 3. Webhook endpoint
Developer → Webhooks → add an endpoint:
- URL: `https://<your-api-host>/api/webhooks/dodo`. The web app also proxies it, so
  `https://<your-web-host>/api/webhooks/dodo` works too.
- Events: all `subscription.*` and `payment.*`.
- Copy the signing secret (`whsec_…`).

For local development, expose the API with a tunnel, for example `cloudflared tunnel --url http://localhost:8080`
or `ngrok http 8080`. Then use the tunnel URL plus `/api/webhooks/dodo`.

## 4. Configure and start the API

```bash
export DODO_API_KEY=dodo_test_xxx
export DODO_WEBHOOK_SECRET=whsec_xxx
export DODO_PRODUCT_TEAM_MONTHLY=pdt_xxx
export DODO_PRODUCT_TEAM_ANNUAL=pdt_yyy
export BUGSENTRY_APP_URL=http://localhost:3000    # where checkout returns to
BUGSENTRY_ADMIN_EMAILS=admin@bugsentry.test go -C backend run ./cmd/server
```

The log should say `payments: Dodo Payments (test mode)`. `DODO_MODE` defaults to `live` for
`dodo_live_` keys and to `test` otherwise.

Keep these values out of git. Use your shell, a secrets manager, or your host's environment settings.

## 5. Going live
1. Recreate the two products in Live mode and create a live API key and live webhook endpoint.
2. Swap the four `DODO_*` variables and set `BUGSENTRY_APP_URL` to the production web URL.
3. Run section 10b of `docs/admin-verification-guide.md` once with a real card on the lowest
   price, then refund it from the Dodo dashboard.

## Known limits
- Admin overrides in `/admin` change BugSentry's record only. They don't change what Dodo bills.
  Make billing changes in Dodo; the webhooks will sync them back.
- Enterprise is sold manually ("Talk to sales") and isn't in Dodo checkout.
- Dodo doesn't publish the exact webhook `data` schema, so the handler reads the documented
  subscription fields defensively. Check one real event of each type in test mode (section 10b).
