-- One row per settings section (store, fees, gst, returns); the app fills in defaults for missing ones.
CREATE TABLE settings (
    key        TEXT PRIMARY KEY,
    value      JSONB NOT NULL,
    updated_by UUID REFERENCES users (id) ON DELETE SET NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE cart_items (
    user_id    UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    variant_id UUID NOT NULL REFERENCES product_variants (id) ON DELETE CASCADE,
    qty        INT NOT NULL CHECK (qty BETWEEN 1 AND 10),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, variant_id)
);
CREATE TRIGGER cart_items_set_updated_at BEFORE UPDATE ON cart_items FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE INDEX cart_items_updated_idx ON cart_items (updated_at);

CREATE TABLE wishlist_items (
    user_id    UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    product_id UUID NOT NULL REFERENCES products (id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, product_id)
);

CREATE TABLE coupons (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code               TEXT NOT NULL UNIQUE CHECK (code ~ '^[A-Z0-9]{3,20}$'),
    description        TEXT,
    type               TEXT NOT NULL CHECK (type IN ('flat', 'percent')),
    value              BIGINT NOT NULL CHECK (value > 0), -- paise for flat, whole percent for percent
    max_discount_paise BIGINT CHECK (max_discount_paise > 0),
    min_cart_paise     BIGINT NOT NULL DEFAULT 0 CHECK (min_cart_paise >= 0),
    starts_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    ends_at            TIMESTAMPTZ,
    usage_limit        INT CHECK (usage_limit > 0),       -- NULL = unlimited
    per_user_limit     INT DEFAULT 1 CHECK (per_user_limit > 0), -- NULL = unlimited
    first_order_only   BOOLEAN NOT NULL DEFAULT false,
    category_id        UUID REFERENCES categories (id),   -- NULL = whole store; includes subcategories
    is_listed          BOOLEAN NOT NULL DEFAULT false,    -- shown in "available coupons"; influencer codes stay unlisted
    is_active          BOOLEAN NOT NULL DEFAULT true,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (type <> 'percent' OR value <= 90),
    CHECK (ends_at IS NULL OR ends_at > starts_at)
);
CREATE TRIGGER coupons_set_updated_at BEFORE UPDATE ON coupons FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- order_id gets its foreign key when the orders table arrives.
CREATE TABLE coupon_redemptions (
    id             BIGSERIAL PRIMARY KEY,
    coupon_id      UUID NOT NULL REFERENCES coupons (id),
    user_id        UUID NOT NULL REFERENCES users (id),
    order_id       UUID NOT NULL UNIQUE,
    discount_paise BIGINT NOT NULL CHECK (discount_paise >= 0),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX coupon_redemptions_coupon_user_idx ON coupon_redemptions (coupon_id, user_id);

---- create above / drop below ----

DROP TABLE IF EXISTS coupon_redemptions;
DROP TABLE IF EXISTS coupons;
DROP TABLE IF EXISTS wishlist_items;
DROP TABLE IF EXISTS cart_items;
DROP TABLE IF EXISTS settings;
