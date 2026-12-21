# Reet backend

API for Reet, a women's clothing store that sells only in India. Go 1.24+, Echo v4, PostgreSQL (pgx), Redis (OTP, rate limits, asynq jobs), Resend email, MSG91 SMS.

Layers: `handler` → `service` → `repository` → `model`, one file per domain in each. Routes live in `internal/router/<domain>.go`. Migrations live in `internal/database/migrations` (tern format, embedded, applied on every start).

## Local setup

Everything Docker lives in [docker/](docker/): the [Dockerfile](docker/Dockerfile) and a [Compose file](docker/docker-compose.yml) with Postgres 17, Redis 7 and the API.

1. Create your `.env`:

   ```bash
   cp .env.sample .env
   ```

2. In `.env`, set:
   - `REET_AUTH.SECRET_KEY` (`openssl rand -base64 48`)
   - `REET_AUTH.ENCRYPTION_KEY` (`openssl rand -hex 32`)

   The database settings in `.env.sample` already match the containers (user and password `postgres`, database `reet`).

3. Start Docker Desktop, then bring everything up with one command:

   ```bash
   docker compose -f docker/docker-compose.yml up -d --build
   ```

   `task up` does the same.

4. Add starter categories, size charts and draft policy pages: `task seed` (safe to re-run; see [seed/starter.sql](seed/starter.sql)).

Migrations run when the API starts. The ports, all on localhost:
- **API:** `localhost:8080`, with the reference at `/docs`.
- **Postgres:** `localhost:5433`.
- **Redis:** `localhost:6380`.

A Postgres or Redis already installed on your machine can keep its usual ports. To change the host ports, set `REET_API_PORT`, `REET_PG_PORT` or `REET_REDIS_PORT` when running Compose. If you change the Postgres or Redis ports, match them in `.env` too, for `go run`.

In `local` env with no MSG91 key, OTPs are printed to the API log instead of being sent. Follow the log with `task logs`, or `docker compose -f docker/docker-compose.yml logs -f api`.

To run the API from source instead, start only the databases, then run the server:

```bash
docker compose -f docker/docker-compose.yml up -d postgres redis
go run ./cmd/api
```

Data lives in Docker volumes and survives `task down`. `docker compose -f docker/docker-compose.yml down -v` wipes it. Open a SQL shell with `docker compose -f docker/docker-compose.yml exec postgres psql -U postgres -d reet`.

### Pincodes

Addresses and delivery checks need the pincode master. Download the India Post "All India Pincode Directory" CSV from data.gov.in and run:

```bash
go run ./cmd/seed-pincodes path/to/pincodes.csv
```

Ops can later bulk-set the serviceable and COD flags at `POST /api/v1/admin/pincodes/import` (CSV columns: `pincode,serviceable,cod_allowed`).

### Catalog

- **Images:** browsers upload straight to an S3-compatible bucket (AWS S3 `ap-south-1` or Cloudflare R2).
  1. Set `REET_STORAGE.*` in `.env`.
  2. Call `POST /api/v1/admin/uploads/presign` to get a one-time form (JPEG/PNG/WebP, up to 5 MB).
  3. Save the returned `publicUrl` on the product.
  Resizing is left to the CDN.
- **Bulk products:** `POST /api/v1/admin/products/import` takes a CSV with one row per variant. Required columns are `name, category, hsn_code, sku, size, color, mrp, price, stock`. Prices are in rupees. The full column list is in `ImportColumns` in [internal/service/catalog_import.go](internal/service/catalog_import.go).
  - If any row is wrong, nothing is imported, and the response lists the bad lines.
  - Stock in the sheet replaces stock in the shop.
- **Stock:** product edits never change the stock of existing variants. Change stock through `PATCH /api/v1/admin/variants/:id/stock` (`{"stock": n}` or `{"delta": n}`) or the CSV import.
- **Search:** Postgres full-text search, with typo matching on product names (`pg_trgm`). Hinglish spellings (kurti/kurta, sari/saree, lehnga/lehenga, …) are mapped in `searchSynonyms` in [internal/repository/catalog.go](internal/repository/catalog.go).

### Store settings (before checkout works)

A super admin must save `PUT /api/v1/admin/settings` once. The **store state code** (the GST state of the warehouse, e.g. `07` for Delhi) is required: the checkout quote uses it to choose CGST + SGST or IGST, and stays blocked until it is set. The GSTIN must start with that state code.

Defaults, all editable:
- Free shipping from ₹999; otherwise ₹79 shipping.
- ₹49 COD fee, COD on orders up to ₹10,000, and no COD for customers with 2 or more returned-to-origin orders.
- GST: 5% on pieces worth up to ₹2,500 before tax, 18% above. The slab is checked after the coupon discount.
- 7-day returns.

### Orders (cash on delivery)

- `POST /api/v1/orders {addressId, couponCode, expectedTotalPaise}` with an `Idempotency-Key` header places the saved bag as a COD order in one transaction. Send a fresh key per checkout attempt; a retry with the same key returns the same order. A different `expectedTotalPaise` (prices moved) or a sold-out item returns 409 and books nothing.
- Status flow, moved by staff with `POST /api/v1/admin/orders/:id/transition`: placed → confirmed (after the COD confirmation call, see `/admin/orders/cod-queue`) → packed → shipped (courier name and AWB required) → out_for_delivery → delivered. Undelivered parcels go rto → rto_received.
- Customers can cancel until the order is packed; staff can cancel up to packed, with a reason. Cancelling and `rto_received` put the stock back; `rto` adds to the customer's RTO count, which flags them in the order list and blocks COD at the limit.
- The GST invoice number (`RT/26-27/000001`, gapless per financial year) is issued when the order is **packed**, so the invoice can go in the box. `GET /api/v1/admin/orders/print?ids=a,b` prints invoices and packing slips; customers get theirs at `GET /api/v1/orders/:id/invoice`.
- Phone and WhatsApp orders: `POST /api/v1/admin/orders` finds or creates the customer by phone. They accept the privacy notice on their first own login.
- Order SMS need a DLT template with variables `order` and `status` in `REET_SMS.ORDER_STATUS_TEMPLATE_ID`; when it is empty only the email goes out (to customers with an email on file).

### Returns and exchanges

- Customers ask within the return window (`returns.windowDays` in settings, 7 by default, counted from delivery) with `POST /api/v1/orders/:id/returns`. The order shows `returnUntil`, and each item its `returnableQty`. Items of products marked not returnable can't be returned. One request per order waits for review at a time.
- **Return** refunds what the pieces were paid for (their share of the line after coupon, GST included) to the customer's UPI ID. Shipping and COD fees are not refunded. **Exchange** swaps for another size or colour of the same product, for free.
- Staff move it with `POST /api/v1/admin/returns/:id/transition`: requested → approved or rejected → pickup_scheduled (reverse courier and AWB) → received → qc_passed or qc_failed. A customer who sends it back themselves goes from approved straight to received. Rejecting and failing QC need a `rejectionReason`, which the customer sees.
- `qc_passed` puts the pieces back in stock. For an exchange it also books a ₹0 replacement order (payment method `exchange`, already confirmed, no invoice of its own, can't be returned again). If the new size sold out by then, the return stays at `qc_passed` for a refund instead.
- Refunds are paid by hand from the bank app, then recorded with `POST /api/v1/admin/returns/:id/refund {utr}`. That issues the GST credit note (`CN/26-27/000001`, gapless per financial year) at `GET /api/v1/returns/:id/credit-note`. Once every piece of an order is refunded, the order's payment status becomes `refunded`.
- Return photos are uploaded straight to storage through `POST /api/v1/uploads/presign`; the request only accepts URLs from that bucket's `returns/` folder.
- Each step sends the customer an SMS and email through the order-status template, e.g. "Your Reet order RT100001 is approved for refund".

### Reviews, stock alerts and bag reminders

- Customers review a product they've received, once: `POST /api/v1/products/:slug/reviews {rating, title, body, fit, photos}`. Reviews show after staff approve them (`PATCH /api/v1/admin/reviews/:id {status, reply}`); the product's `ratingAvg` / `ratingCount` count approved reviews only. Review photos use `POST /uploads/presign` with `purpose: "reviews"`.
- `POST /api/v1/variants/:id/notify-me` on a sold-out size. A sweep in the API process runs every 15 minutes and alerts everyone waiting on a size that is back in stock, once.
- The same sweep reminds customers who opted in to marketing about a bag left alone for 2 to 24 hours, at most once every 3 days, and only 10am to 9pm IST (TRAI hours for promotional SMS).
- Each kind has its own DLT template in `.env`: `REET_SMS.BACK_IN_STOCK_TEMPLATE_ID` (variables `product`, `size`), `REET_SMS.CART_REMINDER_TEMPLATE_ID` (`items`) and `REET_SMS.GRIEVANCE_TEMPLATE_ID` (`ticket`, `status`). Empty skips that SMS; the email still goes out. `REET_PRIMARY.STOREFRONT_URL` adds "Shop now" / "View your bag" links to the emails (`/products/<slug>`, `/bag`).

### Content

- Pages (`/admin/pages`, Markdown body, shown at `GET /api/v1/pages/:slug` once published): terms, privacy, shipping, returns and grievance are needed before launch. `task seed` adds unpublished drafts of all five, with `[bracketed]` values to fill in.
- Home: `GET /api/v1/home` returns live banners (active and inside `startsAt`–`endsAt`) and the collections marked `showOnHome`, each with up to 8 products.
- Collections are hand-picked product lists in a set order. Shop one with `GET /api/v1/products?collection=<slug>`, which keeps every filter and sorts in the collection's order by default.

### Grievances

- `POST /api/v1/grievances` (no login, 5 per hour per IP) files a complaint and acknowledges it by SMS and email with its number (`GRV100001`). Customers follow it at `GET /api/v1/grievances/:number?phone=`.
- The E-Commerce Rules give a month to resolve it. `GET /api/v1/admin/grievances?overdue=true` lists unresolved ones older than 25 days. Resolving needs a resolution, which is sent to the customer.

### Reports, GST exports and customers

- `GET /api/v1/admin/dashboard` (any staff): sales for today, 7 and 30 days, a 30-day daily series, the work waiting in each queue (COD to confirm, to pack, to ship, returns, refunds due, reviews, grievances, low stock) and the 30-day RTO rate. Sales count orders by the IST day they were placed, without cancelled orders or ₹0 exchange replacements.
- Reports (store managers and super admins) take `?from=YYYY-MM-DD&to=YYYY-MM-DD`, IST and inclusive, at most a year; the default is this month so far. `/admin/reports/sales` is per day, `/products` is the top 200 by revenue with returns, `/returns` is by reason, and `/rto` is by courier and pincode, counting orders shipped in the period that were delivered or came back.
- GST exports for your CA, as CSV in rupees, by document date:
  - `/admin/exports/sales-register`: every invoice line, with shipping and COD fees on their own lines. Invoices of orders cancelled after packing are listed with status `cancelled`.
  - `/admin/exports/gstr1-b2cs`: GSTR-1 table 7 in the GST offline tool's `b2cs` layout (place of supply × rate), net of credit notes and without cancelled orders. Every sale is B2C and a COD order stays under the B2CL limit, so everything is B2CS.
  - `/admin/exports/hsn-summary`: table 12 in the `hsn` layout. Fees are taxed with the order's highest-rate item (composite supply), so they count under that item's HSN, with quantity 0.
  - `/admin/exports/credit-notes`: every returned line, with the invoice it reduces.
  - Have your CA check the files against the offline tool before your first filing.
- Customers (order_ops, store managers, super admins): `GET /api/v1/admin/customers?q=` searches phone digits, name or email. `PATCH /admin/customers/:id {isBlocked, staffNotes}` blocks (signs them out everywhere; they can't log in or order) and keeps private notes. order_ops see phone numbers masked; the phone on each order stays visible for confirmation calls.
- `GET /api/v1/admin/audit-logs` (super admins): every change staff made through the admin API, with who made it and the request body.

### Privacy (DPDP)

- **Consent:** a new account must accept the privacy notice (`"consent": true` on OTP verify). The version accepted is `ConsentVersion` in [internal/service/auth.go](internal/service/auth.go), also returned by `GET /api/v1/store-info` and `GET /api/v1/me`. Change it whenever the privacy notice changes: everyone is asked to accept again at their next login (`CONSENT_REQUIRED`, then the same code with consent).
- **Download my data:** `GET /api/v1/me/data-export` returns everything about the customer as a JSON file: profile, addresses, orders, returns, reviews, bag, wishlist, stock alerts, complaints and sign-ins. Staff notes, the RTO count and the block flag are internal and left out.
- **Delete my account:** send an OTP to the customer's own phone (`POST /api/v1/auth/otp/send`), then `POST /api/v1/me/delete {"code"}`.
  - Refused while an order is on its way or a return is open (`409 OPEN_ORDERS`), and for staff accounts (`403`).
  - Erases the name, email, phone, addresses, bag, wishlist, stock alerts, reviews (ratings are recomputed) and sessions, and clears the refresh cookie. The phone becomes `deleted:<id>`, so the number can sign up again as a new account.
  - Kept for the GST retention period: orders, invoices, returns, credit notes and refunds, with the delivery address and refund UPI ID they were made with. Complaints are kept too.

### First super admin

1. Log in once with your phone (OTP).
2. Promote your account:

   ```sql
   UPDATE users SET role = 'super_admin' WHERE phone = '+91XXXXXXXXXX';
   ```

3. Log in again.
4. Set up the authenticator: `POST /api/v1/auth/totp/setup`, then `POST /api/v1/auth/totp/confirm`.

From then on, staff log in with phone OTP followed by TOTP. Every `/admin` route needs that second factor, and every admin write is recorded in `audit_logs`.

## Auth model

- **Customers:** phone OTP (`/auth/otp/send`, `/auth/otp/verify`). The first login needs `consent: true` (DPDP).
- **Access token:** a 15-minute HS256 JWT, sent as `Authorization: Bearer <token>`.
- **Refresh token:** in the httpOnly cookie `reet_refresh` (path `/api/v1/auth`, `SameSite=Strict`).
  - Every refresh rotates it.
  - Replaying an old refresh token revokes all of that user's sessions.
  - Frontends must be on the same site as the API (for example `shop.example.in` and `api.example.in`) so the cookie is sent.
- **Roles:** `customer`, `super_admin`, `store_manager`, `order_ops`, `catalog_manager`. Which roles reach which admin area is set in `internal/router/roles.go`.

## Tests

Tests create a throwaway database and drive the real Echo router.

With Docker running, each test package starts its own Postgres container. Redis comes from the compose stack (`localhost:6380`, or set `REET_TEST_REDIS_ADDR`):

```bash
go test ./...
```

Containers per package are slow (about a minute and a half). To reuse one running Postgres instead, point the tests at it; with the compose stack:

```bash
REET_TEST_DB_DSN="postgres://postgres:postgres@localhost:5433/postgres?sslmode=disable" go test -race ./...
```

Set `REET_TEST_LOG=1` to see request logs.

## API docs

With the server running, open http://localhost:8080/docs for the API reference. The raw spec is [static/openapi.json](static/openapi.json) (OpenAPI 3.0).

The spec is generated, not hand-written:
- Routes come from `internal/router`.
- Request and response shapes come from the handlers' Go types, with their `validate` tags as limits.
- Summaries come from handler doc comments; field descriptions come from struct field comments.

After changing a route, a handler or one of its types, regenerate it:

```bash
go test ./internal/router -run TestOpenAPISpec -update
```

`go test ./...` fails while the committed spec is out of date.

## Deploying

CI runs on every pull request. Pushes to `dev` deploy staging and pushes to `master` deploy production, on Google Cloud Run. Each deploy starts the new version with no traffic, smoke-tests it, and only then switches traffic over; it switches back if the new version turns unhealthy.

Setup and rules: [deploy/README.md](deploy/README.md). The main rule: **migrations must work with the code that is already live**, because the new version migrates the database before the old one stops serving.

Everything else to do before the first customer (settings, legal pages, DLT SMS templates, alerts) is in [LAUNCH.md](LAUNCH.md).

## Testing with Postman

1. Start everything with `task up` (or the `docker compose` command in [Local setup](#local-setup)), then run `task logs` and keep that terminal visible. In `local` env, OTPs show up there as `otp=123456`.
2. Or start only Postgres and Redis and run the API with `go run ./cmd/api`. The OTPs then show up in that terminal.
3. Make sure the test pincode exists (checkout needs a serviceable pincode):

   ```sql
   INSERT INTO pincodes (pincode, district, state, gst_state_code, serviceable, cod_allowed)
   VALUES ('110001', 'New Delhi', 'Delhi', '07', true, true) ON CONFLICT DO NOTHING;
   ```

4. In Postman, choose **Import** and pick [postman/reet.postman_collection.json](postman/reet.postman_collection.json).
5. Open the collection's **Variables** tab. Set `adminPhone` and `customerPhone` to two different numbers.
6. Run the folders top to bottom. Each folder's description says what to do. IDs, tokens and the quote total are saved into variables for you.
   - Before each **Verify OTP**, paste the code from the server log into the `otp` variable.
   - First admin login: verify the OTP, promote the phone with the SQL in [First super admin](#first-super-admin), run **Refresh token**, then **TOTP setup** and **TOTP confirm**. The TOTP code is computed from the saved secret.
   - Access tokens last 15 minutes. On a 401, run **13 · Session › Refresh token** (it refreshes whoever logged in last) or log in again.
   - **2 · Store setup** creates fixed slugs and codes. Running it twice gives `…_ALREADY_EXISTS`; the IDs from the first run are still saved.
   - HTML responses (invoice, print, credit note) show properly in the response **Preview** tab.
   - **8 · Returns & exchanges** needs the order delivered (end of folder 6). It refunds one kurta and exchanges the other from S to M.
   - **9 · Reviews & stock alerts** also needs that delivered order. The back-in-stock alert shows in the server log within 15 minutes of the restock.
   - **12 · Reports & customers**: the CSV exports download in Postman with **Send and Download**.
   - **15 · Privacy** ends with **Delete my account**, which is permanent: run it last, or skip it to keep the test customer.
   - In the Collection Runner, set a 100 ms delay: the API allows 20 requests a second per IP.
