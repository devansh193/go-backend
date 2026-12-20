-- Reviews: one per customer per product, from a delivered purchase. Approved ones count
-- towards products.rating_avg / rating_count.
CREATE TABLE reviews (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    product_id  UUID NOT NULL REFERENCES products (id) ON DELETE CASCADE,
    user_id     UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    rating      SMALLINT NOT NULL CHECK (rating BETWEEN 1 AND 5),
    title       TEXT,
    body        TEXT,
    fit         TEXT CHECK (fit IN ('runs_small', 'true_to_size', 'runs_large')),
    size_bought TEXT, -- from the delivered order, shown next to the fit
    photos      TEXT[] NOT NULL DEFAULT '{}',
    status      TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    reply       TEXT, -- the store's public reply
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (product_id, user_id)
);
CREATE TRIGGER reviews_set_updated_at BEFORE UPDATE ON reviews FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE INDEX reviews_approved_idx ON reviews (product_id, created_at DESC) WHERE status = 'approved';
CREATE INDEX reviews_status_idx ON reviews (status, created_at);

-- "Notify me" on a sold-out size. A sweep sends the alert once the size is back in stock.
CREATE TABLE stock_alerts (
    user_id     UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    variant_id  UUID NOT NULL REFERENCES product_variants (id) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    notified_at TIMESTAMPTZ,
    PRIMARY KEY (user_id, variant_id)
);
CREATE INDEX stock_alerts_waiting_idx ON stock_alerts (variant_id) WHERE notified_at IS NULL;

-- Last abandoned-bag reminder, so each customer gets at most one every few days.
ALTER TABLE users ADD COLUMN cart_reminded_at TIMESTAMPTZ;

-- Policy and info pages. body is Markdown, rendered by the storefront.
CREATE TABLE pages (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug         TEXT NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    title        TEXT NOT NULL,
    body         TEXT NOT NULL DEFAULT '',
    is_published BOOLEAN NOT NULL DEFAULT false,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TRIGGER pages_set_updated_at BEFORE UPDATE ON pages FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Home page banners, shown between starts_at and ends_at (either may be open).
CREATE TABLE banners (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    title            TEXT NOT NULL,
    image_url        TEXT NOT NULL,
    mobile_image_url TEXT,
    link_url         TEXT,
    position         INT NOT NULL DEFAULT 0,
    starts_at        TIMESTAMPTZ,
    ends_at          TIMESTAMPTZ,
    is_active        BOOLEAN NOT NULL DEFAULT true,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (starts_at IS NULL OR ends_at IS NULL OR ends_at > starts_at)
);
CREATE TRIGGER banners_set_updated_at BEFORE UPDATE ON banners FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Hand-picked product lists ("Wedding edit", "Under ₹999"), in the order staff set.
CREATE TABLE collections (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug         TEXT NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    name         TEXT NOT NULL,
    description  TEXT,
    image_url    TEXT,
    is_active    BOOLEAN NOT NULL DEFAULT true,
    show_on_home BOOLEAN NOT NULL DEFAULT false,
    position     INT NOT NULL DEFAULT 0,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TRIGGER collections_set_updated_at BEFORE UPDATE ON collections FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE collection_products (
    collection_id UUID NOT NULL REFERENCES collections (id) ON DELETE CASCADE,
    product_id    UUID NOT NULL REFERENCES products (id) ON DELETE CASCADE,
    position      INT NOT NULL,
    PRIMARY KEY (collection_id, product_id)
);
CREATE INDEX collection_products_product_idx ON collection_products (product_id);

-- Consumer complaints (Consumer Protection (E-Commerce) Rules, 2020): acknowledged at once,
-- resolved within a month.
CREATE SEQUENCE grievance_number_seq START 100001;

CREATE TABLE grievances (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    number       TEXT NOT NULL UNIQUE,
    name         TEXT NOT NULL,
    phone        TEXT NOT NULL CHECK (phone ~ '^\+91[6-9][0-9]{9}$'),
    email        TEXT,
    order_number TEXT,
    category     TEXT NOT NULL CHECK (category IN ('order', 'delivery', 'return', 'refund', 'product', 'other')),
    message      TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'in_progress', 'resolved')),
    resolution   TEXT, -- sent to the customer
    staff_notes  TEXT,
    resolved_at  TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (status <> 'resolved' OR (resolution IS NOT NULL AND resolved_at IS NOT NULL))
);
CREATE TRIGGER grievances_set_updated_at BEFORE UPDATE ON grievances FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE INDEX grievances_open_idx ON grievances (created_at) WHERE status <> 'resolved';

---- create above / drop below ----

DROP TABLE IF EXISTS grievances;
DROP SEQUENCE IF EXISTS grievance_number_seq;
DROP TABLE IF EXISTS collection_products;
DROP TABLE IF EXISTS collections;
DROP TABLE IF EXISTS banners;
DROP TABLE IF EXISTS pages;
ALTER TABLE users DROP COLUMN IF EXISTS cart_reminded_at;
DROP TABLE IF EXISTS stock_alerts;
DROP TABLE IF EXISTS reviews;
