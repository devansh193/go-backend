-- Starter data for a new store: categories, size charts and policy pages.
-- Safe to run more than once: rows that already exist (same slug or name) are left alone,
-- so edits made in the admin are never overwritten. Run after the API has migrated the database:
--   task seed                       (local Docker stack)
--   psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f seed/starter.sql
-- Pincodes come from cmd/seed-pincodes; store settings are entered in the admin.

BEGIN;

-- ---- categories ----

INSERT INTO categories (name, slug, position) VALUES
    ('Ethnic Wear', 'ethnic-wear', 1),
    ('Western Wear', 'western-wear', 2),
    ('Bottoms', 'bottoms', 3)
ON CONFLICT (slug) DO NOTHING;

INSERT INTO categories (parent_id, name, slug, position)
SELECT p.id, c.name, c.slug, c.position
FROM (VALUES
    ('ethnic-wear', 'Kurtas & Kurtis', 'kurtas-kurtis', 1),
    ('ethnic-wear', 'Kurta Sets', 'kurta-sets', 2),
    ('ethnic-wear', 'Sarees', 'sarees', 3),
    ('ethnic-wear', 'Lehengas', 'lehengas', 4),
    ('ethnic-wear', 'Dupattas', 'dupattas', 5),
    ('western-wear', 'Dresses', 'dresses', 1),
    ('western-wear', 'Tops & Tunics', 'tops-tunics', 2),
    ('western-wear', 'Co-ord Sets', 'co-ord-sets', 3),
    ('bottoms', 'Palazzos', 'palazzos', 1),
    ('bottoms', 'Pants & Trousers', 'pants-trousers', 2),
    ('bottoms', 'Skirts', 'skirts', 3),
    ('bottoms', 'Leggings & Churidars', 'leggings-churidars', 4)
) AS c (parent, name, slug, position)
JOIN categories p ON p.slug = c.parent
ON CONFLICT (slug) DO NOTHING;

-- ---- size charts ----
-- Standard body measurements. Replace them with your own garments' measurements before launch.

INSERT INTO size_charts (name, chart) VALUES
('Tops, kurtas and dresses', '{
  "columns": ["Size", "Bust (in)", "Waist (in)", "Hip (in)", "Bust (cm)", "Waist (cm)", "Hip (cm)"],
  "rows": [
    ["XS",  "32", "26", "35", "81",  "66", "89"],
    ["S",   "34", "28", "37", "86",  "71", "94"],
    ["M",   "36", "30", "39", "91",  "76", "99"],
    ["L",   "38", "32", "41", "97",  "81", "104"],
    ["XL",  "40", "34", "43", "102", "86", "109"],
    ["XXL", "42", "36", "45", "107", "91", "114"],
    ["3XL", "44", "38", "47", "112", "97", "119"]
  ]}'),
('Bottoms', '{
  "columns": ["Size", "Waist (in)", "Hip (in)", "Waist (cm)", "Hip (cm)"],
  "rows": [
    ["XS",  "26", "35", "66", "89"],
    ["S",   "28", "37", "71", "94"],
    ["M",   "30", "39", "76", "99"],
    ["L",   "32", "41", "81", "104"],
    ["XL",  "34", "43", "86", "109"],
    ["XXL", "36", "45", "91", "114"],
    ["3XL", "38", "47", "97", "119"]
  ]}')
ON CONFLICT (name) DO NOTHING;

-- ---- policy pages ----
-- DRAFTS, unpublished. Fill in every [bracketed] value, have a lawyer review the text, then publish
-- each page in the admin. Fees and the return window must match Admin > Settings.

INSERT INTO pages (slug, title, body, is_published) VALUES
('privacy', 'Privacy Notice', $md$
_Version [2026-12-v1]. This is the version you agree to when you sign in; we ask again whenever it changes._

[Legal name] ("Reet", "we") runs this store from [registered address]. This notice explains what personal data we collect, why, and the rights you have under the Digital Personal Data Protection Act, 2023.

## What we collect and why

| Data | Why we need it |
|---|---|
| Mobile number | To sign you in with a one-time password and to send order updates by SMS |
| Name and delivery addresses | To deliver your orders and to issue GST invoices |
| Email address (optional) | To email order updates |
| Orders, returns and refunds, including the UPI ID you give for a refund | To deliver, return and refund your orders, and to keep the tax records the law requires |
| Reviews and photos you post | To show them on product pages |
| Your bag, wishlist and "notify me" requests | To remember your shopping and tell you when a size is back |
| The device and IP address of each sign-in | To keep your account secure |
| Marketing preference | We send offers and bag reminders only if you agree, and you can switch them off at any time |

We collect only what you give us while using the store. We do not collect payment card details: all orders are cash on delivery.

## Who we share it with

- Courier partners: your name, phone number and address, to deliver and pick up parcels.
- Our SMS provider (MSG91) and email provider (Resend), to send you messages.
- Our hosting provider (Google Cloud, India region), which stores the data for us.
- Government authorities, only when the law requires it.

We never sell your personal data.

## How long we keep it

We keep your account data until you delete your account. Orders, invoices, returns and refunds are tax records: we keep them for as long as GST law requires (at least 72 months from the due date of the annual return for that year) and then erase them.

## Your rights

- **See your data:** download it any time from My Account > Download my data.
- **Correct it:** edit your profile and addresses in My Account.
- **Erase it:** delete your account from My Account > Delete account. Your tax records are kept as explained above.
- **Withdraw consent:** switch off marketing messages in My Account. To withdraw consent to this notice altogether, delete your account.
- **Nominate someone** to exercise these rights if you die or become unable to: write to our Grievance Officer.
- **Complain:** write to our Grievance Officer (details below). If you are not satisfied with our answer, you can complain to the Data Protection Board of India.

## Children

The store is for adults. If you are under 18, please do not create an account.

## Grievance Officer

[Name], [Designation]
Email: [email] · Phone: [phone]
Address: [registered address]
$md$, false),

('terms', 'Terms of Use', $md$
These terms apply when you use the Reet store, run by [Legal name], [registered address]. By signing in or placing an order you agree to them.

## Your account

- You must be 18 or older and live in India.
- You sign in with a one-time password sent to your mobile number. Keep your phone secure: anyone who can read its messages can sign in as you.

## Orders and prices

- Prices are in Indian rupees and include GST. Shipping and cash-on-delivery fees, if any, are shown before you place the order.
- All orders are cash on delivery. Please keep the exact amount ready.
- An order is a request to buy. We may cancel it, and tell you why, if an item is out of stock, a price was shown wrongly, or we suspect misuse.
- Customers who repeatedly refuse cash-on-delivery parcels may no longer be able to order cash on delivery.

## Cancellations, returns and refunds

You can cancel an order until it is packed. Returns, exchanges and refunds follow our [Returns & Refunds policy](/pages/returns).

## Reviews

Reviews must be about the product and your own experience. We may decline or remove reviews that are abusive, misleading or advertise something else.

## Our content

The designs, photos and text on this store belong to Reet. Please don't copy them without our permission.

## Liability

We are responsible for delivering the products you ordered as described. We are not liable for indirect losses, or for delays caused by events outside our control.

## Law and disputes

These terms are governed by the laws of India. Courts at [city] have jurisdiction. For any complaint, please contact our Grievance Officer first: see the [Grievance Redressal](/pages/grievance) page.
$md$, false),

('shipping', 'Shipping Policy', $md$
- **Where we deliver:** anywhere in India that our courier partners serve. Enter your pincode on a product page to check.
- **Payment:** all orders are cash on delivery, up to ₹[10,000] per order.
- **Fees:** orders of ₹[999] or more ship free. Below that, shipping costs ₹[79]. A cash-on-delivery fee of ₹[49] applies to every order.
- **Dispatch:** orders leave our warehouse within [1–2] working days. We may call you to confirm a cash-on-delivery order first.
- **Delivery:** usually [3–7] working days after dispatch, depending on your location.
- **Tracking:** once your order ships, we send the courier name and tracking number by SMS and email. You can also follow it in My Orders.
- **If delivery fails:** the courier tries again. Parcels that cannot be delivered come back to us and the order is cancelled.
$md$, false),

('returns', 'Returns & Refunds', $md$
## Returns and exchanges

- You can ask for a return or a size exchange within [7] days of delivery, from My Orders.
- Items marked "Not returnable" on the product page cannot be returned.
- Items must be unused and unwashed, with their original tags.
- For a damaged or wrong item, please add photos when you request the return.
- We arrange a pickup where the courier offers it. Otherwise we ask you to send the parcel to us.
- Exchanges are for another size of the same product, if it is in stock. If it isn't, we refund you instead.

## Quality check

We check every returned item. If it fails the check (for example, it has been used or the tags are missing), we tell you why and send it back to you.

## Refunds

- Refunds go to the UPI ID you give with the return, within [5–7] working days of the item passing our check. We send you the transaction reference.
- We refund what you paid for the returned items. Shipping and cash-on-delivery fees are not refunded.

## Cancelling an order

You can cancel an order from My Orders until it is packed. As all orders are cash on delivery, there is nothing to refund.
$md$, false),

('grievance', 'Grievance Redressal', $md$
If something has gone wrong, we want to put it right.

## How to raise a complaint

- Use the complaint form on this page, or
- Email [email] or call [phone], [hours].

We acknowledge every complaint within 48 hours (usually at once, by SMS) with a complaint number, and resolve it within one month.

## Grievance Officer

[Name], [Designation]
[Legal name], [registered address]
Email: [email] · Phone: [phone]

## If you are not satisfied

- For consumer complaints: the National Consumer Helpline (call 1915 or visit consumerhelpline.gov.in), or your consumer commission.
- For complaints about your personal data: the Data Protection Board of India.
$md$, false)
ON CONFLICT (slug) DO NOTHING;

COMMIT;
