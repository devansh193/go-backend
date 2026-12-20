CREATE SEQUENCE order_number_seq START 100001;

CREATE TABLE orders (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    order_number          TEXT NOT NULL UNIQUE,
    user_id               UUID NOT NULL REFERENCES users (id),
    status                TEXT NOT NULL DEFAULT 'placed' CHECK (status IN (
                              'placed', 'confirmed', 'packed', 'shipped', 'out_for_delivery', 'delivered',
                              'cancelled', 'rto', 'rto_received')),
    payment_method        TEXT NOT NULL DEFAULT 'cod' CHECK (payment_method IN ('cod')),
    payment_status        TEXT NOT NULL DEFAULT 'pending' CHECK (payment_status IN ('pending', 'paid', 'refunded')),
    source                TEXT NOT NULL DEFAULT 'web' CHECK (source IN ('web', 'phone', 'whatsapp')),
    placed_by             UUID REFERENCES users (id), -- staff member for phone/WhatsApp orders
    idempotency_key       TEXT NOT NULL,
    -- Snapshot: later edits to the address book don't change where this order went.
    shipping_address      JSONB NOT NULL,
    ship_state_code       TEXT NOT NULL CHECK (ship_state_code ~ '^[0-9]{2}$'),
    item_count            INT NOT NULL CHECK (item_count > 0),
    mrp_total_paise       BIGINT NOT NULL,
    item_discount_paise   BIGINT NOT NULL,
    subtotal_paise        BIGINT NOT NULL,
    coupon_id             UUID REFERENCES coupons (id),
    coupon_code           TEXT,
    coupon_discount_paise BIGINT NOT NULL DEFAULT 0,
    shipping_fee_paise    BIGINT NOT NULL DEFAULT 0,
    cod_fee_paise         BIGINT NOT NULL DEFAULT 0,
    taxable_value_paise   BIGINT NOT NULL,
    gst_paise             BIGINT NOT NULL,
    cgst_paise            BIGINT NOT NULL,
    sgst_paise            BIGINT NOT NULL,
    igst_paise            BIGINT NOT NULL,
    total_paise           BIGINT NOT NULL CHECK (total_paise >= 0),
    charges               JSONB NOT NULL DEFAULT '[]', -- shipping/COD fee tax split, for the invoice
    courier_name          TEXT,
    awb                   TEXT,
    tracking_url          TEXT,
    cancel_reason         TEXT,
    admin_notes           TEXT,
    confirmed_at          TIMESTAMPTZ,
    packed_at             TIMESTAMPTZ,
    shipped_at            TIMESTAMPTZ,
    delivered_at          TIMESTAMPTZ,
    cancelled_at          TIMESTAMPTZ,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, idempotency_key),
    CHECK (status NOT IN ('shipped', 'out_for_delivery', 'delivered', 'rto', 'rto_received')
           OR (courier_name IS NOT NULL AND awb IS NOT NULL))
);
CREATE TRIGGER orders_set_updated_at BEFORE UPDATE ON orders FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE INDEX orders_user_idx ON orders (user_id, created_at DESC);
CREATE INDEX orders_status_idx ON orders (status, created_at);
CREATE INDEX orders_created_idx ON orders (created_at DESC);
CREATE INDEX orders_awb_idx ON orders (awb) WHERE awb IS NOT NULL;

CREATE TABLE order_items (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    order_id              UUID NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
    position              INT NOT NULL,
    variant_id            UUID NOT NULL REFERENCES product_variants (id),
    product_id            UUID NOT NULL REFERENCES products (id),
    -- Snapshot of what was sold.
    name                  TEXT NOT NULL,
    sku                   TEXT NOT NULL,
    size                  TEXT NOT NULL,
    color                 TEXT NOT NULL,
    image_url             TEXT,
    hsn_code              TEXT NOT NULL,
    is_returnable         BOOLEAN NOT NULL,
    qty                   INT NOT NULL CHECK (qty > 0),
    mrp_paise             BIGINT NOT NULL,
    unit_price_paise      BIGINT NOT NULL,
    subtotal_paise        BIGINT NOT NULL,
    coupon_discount_paise BIGINT NOT NULL,
    taxable_value_paise   BIGINT NOT NULL,
    gst_rate_bps          INT NOT NULL,
    gst_paise             BIGINT NOT NULL,
    cgst_paise            BIGINT NOT NULL,
    sgst_paise            BIGINT NOT NULL,
    igst_paise            BIGINT NOT NULL,
    total_paise           BIGINT NOT NULL,
    UNIQUE (order_id, position)
);
CREATE INDEX order_items_variant_idx ON order_items (variant_id);

CREATE TABLE order_events (
    id          BIGSERIAL PRIMARY KEY,
    order_id    UUID NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
    from_status TEXT,
    to_status   TEXT NOT NULL,
    note        TEXT,
    actor_id    UUID REFERENCES users (id),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX order_events_order_idx ON order_events (order_id, id);

-- GST invoice numbers are gapless per financial year (doc_sequences, locked in the shipping transaction).
CREATE TABLE invoices (
    id        UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    order_id  UUID NOT NULL UNIQUE REFERENCES orders (id),
    number    TEXT NOT NULL UNIQUE CHECK (length(number) <= 16),
    fy        TEXT NOT NULL,
    issued_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE coupon_redemptions
    ADD CONSTRAINT coupon_redemptions_order_fk FOREIGN KEY (order_id) REFERENCES orders (id) ON DELETE CASCADE;

---- create above / drop below ----

ALTER TABLE coupon_redemptions DROP CONSTRAINT IF EXISTS coupon_redemptions_order_fk;
DROP TABLE IF EXISTS invoices;
DROP TABLE IF EXISTS order_events;
DROP TABLE IF EXISTS order_items;
DROP TABLE IF EXISTS orders;
DROP SEQUENCE IF EXISTS order_number_seq;
