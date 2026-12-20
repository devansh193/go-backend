-- Exchanges ship a free replacement as its own order.
ALTER TABLE orders DROP CONSTRAINT orders_payment_method_check;
ALTER TABLE orders ADD CONSTRAINT orders_payment_method_check CHECK (payment_method IN ('cod', 'exchange'));

CREATE SEQUENCE return_number_seq START 100001;

CREATE TABLE returns (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    return_number        TEXT NOT NULL UNIQUE,
    order_id             UUID NOT NULL REFERENCES orders (id),
    user_id              UUID NOT NULL REFERENCES users (id),
    type                 TEXT NOT NULL CHECK (type IN ('return', 'exchange')),
    status               TEXT NOT NULL DEFAULT 'requested' CHECK (status IN (
                             'requested', 'approved', 'rejected', 'pickup_scheduled', 'received',
                             'qc_passed', 'qc_failed', 'refunded', 'exchanged')),
    reason               TEXT NOT NULL CHECK (reason IN (
                             'size_too_small', 'size_too_large', 'damaged', 'wrong_item', 'not_as_described',
                             'quality', 'changed_mind')),
    comment              TEXT,
    photos               TEXT[] NOT NULL DEFAULT '{}',
    refund_upi_id        TEXT,
    -- What the returned pieces were paid for (their share of each order line, coupon and GST
    -- included). Fixed when the return is requested; fees are not refunded.
    refund_amount_paise  BIGINT NOT NULL CHECK (refund_amount_paise >= 0),
    refund_utr           TEXT,
    reverse_courier      TEXT,
    reverse_awb          TEXT,
    rejection_reason     TEXT, -- shown to the customer
    replacement_order_id UUID UNIQUE REFERENCES orders (id),
    refunded_at          TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (status <> 'refunded' OR (refund_utr IS NOT NULL AND refund_upi_id IS NOT NULL)),
    CHECK (status <> 'exchanged' OR replacement_order_id IS NOT NULL),
    CHECK (status NOT IN ('rejected', 'qc_failed') OR rejection_reason IS NOT NULL)
);
CREATE TRIGGER returns_set_updated_at BEFORE UPDATE ON returns FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE INDEX returns_order_idx ON returns (order_id);
CREATE INDEX returns_user_idx ON returns (user_id, created_at DESC);
CREATE INDEX returns_status_idx ON returns (status, created_at);

CREATE TABLE return_items (
    return_id           UUID NOT NULL REFERENCES returns (id) ON DELETE CASCADE,
    order_item_id       UUID NOT NULL REFERENCES order_items (id),
    qty                 INT NOT NULL CHECK (qty > 0),
    exchange_variant_id UUID REFERENCES product_variants (id),
    taxable_value_paise BIGINT NOT NULL,
    cgst_paise          BIGINT NOT NULL,
    sgst_paise          BIGINT NOT NULL,
    igst_paise          BIGINT NOT NULL,
    total_paise         BIGINT NOT NULL,
    PRIMARY KEY (return_id, order_item_id)
);
CREATE INDEX return_items_order_item_idx ON return_items (order_item_id);

CREATE TABLE return_events (
    id          BIGSERIAL PRIMARY KEY,
    return_id   UUID NOT NULL REFERENCES returns (id) ON DELETE CASCADE,
    from_status TEXT,
    to_status   TEXT NOT NULL,
    note        TEXT, -- staff only
    actor_id    UUID REFERENCES users (id),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX return_events_return_idx ON return_events (return_id, id);

-- GST credit notes, gapless per financial year like invoices (doc_sequences kind 'credit_note').
CREATE TABLE credit_notes (
    id        UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    return_id UUID NOT NULL UNIQUE REFERENCES returns (id),
    number    TEXT NOT NULL UNIQUE CHECK (length(number) <= 16),
    fy        TEXT NOT NULL,
    issued_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

---- create above / drop below ----

DROP TABLE IF EXISTS credit_notes;
DROP TABLE IF EXISTS return_events;
DROP TABLE IF EXISTS return_items;
DROP TABLE IF EXISTS returns;
DROP SEQUENCE IF EXISTS return_number_seq;
ALTER TABLE orders DROP CONSTRAINT orders_payment_method_check;
ALTER TABLE orders ADD CONSTRAINT orders_payment_method_check CHECK (payment_method IN ('cod'));
