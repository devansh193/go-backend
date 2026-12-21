# Launch checklist

Everything to do once before real customers arrive, roughly in order. Hosting setup itself is in [deploy/README.md](deploy/README.md).

## 1. Hosting

- [ ] Staging and production set up as in [deploy/README.md](deploy/README.md): Cloud Run in Mumbai (`asia-south1`), Cloud SQL with point-in-time recovery and deletion protection, Memorystore Redis.
- [ ] The API on your storefront's own domain (for example `api.<your-domain>`). The login cookie is `SameSite=Strict`, so on a `*.run.app` address customers are signed out every 15 minutes.
- [ ] Restore a Cloud SQL backup into a scratch instance once, to know it works.

## 2. Store setup (admin)

- [ ] First super admin created and their authenticator (TOTP) set up: see "First super admin" in [README.md](README.md). Then add the other staff.
- [ ] **Admin > Settings**, all sections:
  - **Store:** legal name, GSTIN, state code, registered address, manufacturer or importer, customer care phone and email, grievance officer name, email and phone. These print on invoices and appear at `GET /store-info`.
  - **Fees:** check the free-shipping threshold, shipping fee, COD fee, COD order limit and the RTO count that blocks COD.
  - **GST** and **returns window:** check against what your CA and the returns policy say.

## 3. Catalog data

- [ ] Starter categories, size charts and draft policy pages: run [seed/starter.sql](seed/starter.sql) once (`task seed` locally; against Cloud SQL, through the Cloud SQL Auth Proxy with `psql -f seed/starter.sql`). It never overwrites existing rows.
- [ ] Rename or remove categories to match your range. Replace the size-chart measurements with your own garments' measurements.
- [ ] Pincodes: load the India Post directory with `go run ./cmd/seed-pincodes` (see README), then mark the pincodes your courier serves, and where it collects cash, with `POST /admin/pincodes/import`.
- [ ] Products, images and stock (CSV import or the admin).

## 4. Legal pages and consent

- [ ] The five draft pages (`privacy`, `terms`, `shipping`, `returns`, `grievance`): fill in every `[bracketed]` value, make the fees and return window match Settings, have a lawyer review them, then publish.
- [ ] The privacy page shows the version customers agree to. It must match `ConsentVersion` in [internal/service/auth.go](internal/service/auth.go), which `GET /store-info` also returns. **Whenever the privacy notice changes, change `ConsentVersion`**: every customer is then asked to agree again at their next login.
- [ ] The storefront links to all five pages from the footer, shows the grievance officer from `GET /store-info`, and has "Download my data" and "Delete account" in My Account (`GET /me/data-export`, `POST /me/delete`).

## 5. SMS (DLT registration)

Indian operators deliver only SMS whose sender ID and exact text are registered on DLT. Register your entity and a sender ID, then one template per message below. In MSG91, create a template for each with exactly these variable names, and put its ID in the deploy settings (`deploy/<env>.env.yaml`, `REET_SMS__*`).

| Setting (`REET_SMS__…`) | Sent when | Variables | Example text | Type |
|---|---|---|---|---|
| `OTP_TEMPLATE_ID` | Login and account deletion | `otp` | `{#otp#} is your Reet login code. Do not share it with anyone.` | OTP / service implicit |
| `ORDER_STATUS_TEMPLATE_ID` | Every order status change | `order`, `status` | `Your Reet order {#order#} is {#status#}.` | Service implicit |
| `GRIEVANCE_TEMPLATE_ID` | Complaint received and resolved | `ticket`, `status` | `Your Reet complaint {#ticket#} is {#status#}.` | Service implicit |
| `BACK_IN_STOCK_TEMPLATE_ID` | A "notify me" size is back | `product`, `size` | `{#product#} in size {#size#} is back in stock at Reet.` | Service explicit |
| `CART_REMINDER_TEMPLATE_ID` | Bag left 2–24 hours, marketing consent only, 10 am–9 pm | `items` | `You left {#items#} items in your Reet bag.` | Promotional |

Confirm each template's type with MSG91 or your operator. A template left empty in the settings simply skips that SMS (except the OTP, which login needs).

- [ ] Sender ID and all five templates approved on DLT and set up in MSG91.
- [ ] `REET_SMS__SENDER_ID`, the template IDs, and the `reet-msg91-auth-key` secret set for production.
- [ ] A real login, order and complaint on staging reach your phone.

## 6. Email

- [ ] Your sending domain verified in Resend (SPF and DKIM records), `REET_INTEGRATION__EMAIL_FROM` set to an address on it, and the `reet-resend-api-key` secret set.

## 7. Monitoring and alerts (Cloud Monitoring)

Set a notification channel (email or SMS to the on-call person), then:

- [ ] **Uptime check** on `https://<api-domain>/status`, alerting after 2 failed checks.
- [ ] **Server errors:** alert when Cloud Run `request_count` with `response_code_class = 5xx` is above 1% of requests for 5 minutes.
- [ ] **Latency:** alert when Cloud Run `request_latencies` p95 is above 2 s for 10 minutes.
- [ ] **SMS failures:** a log-based counter metric on `jsonPayload.message="failed to send sms"`, alerting on any in 15 minutes. The `template` field says which message failed; an OTP failure means nobody can log in.
- [ ] **Failed orders:** a log-based counter metric on `jsonPayload.message="API" AND jsonPayload.method="POST" AND jsonPayload.uri=~"^/api/v1/orders" AND jsonPayload.status>=500`, alerting on any.

## 8. Before announcing

- [ ] Checkout under concurrency is covered by `TestLastUnitGoesToExactlyOneOrder` (6 shoppers, 1 unit left, exactly one order), which runs in CI on every pull request.
- [ ] One full order on production with your own phone: login, address, order, confirm, pack, ship, deliver, return, refund. Then check the invoice and the GST exports.
- [ ] Your CA has checked the GST exports against the offline tool (see README).
