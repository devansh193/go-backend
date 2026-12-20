-- Private notes staff keep on a customer ("prefers WhatsApp", "refused COD twice").
ALTER TABLE users ADD COLUMN staff_notes TEXT;

-- GST exports run by document date.
CREATE INDEX invoices_issued_idx ON invoices (issued_at);
CREATE INDEX credit_notes_issued_idx ON credit_notes (issued_at);
-- RTO report runs by ship date.
CREATE INDEX orders_shipped_idx ON orders (shipped_at) WHERE shipped_at IS NOT NULL;
CREATE INDEX returns_created_idx ON returns (created_at);

---- create above / drop below ----

DROP INDEX IF EXISTS returns_created_idx;
DROP INDEX IF EXISTS orders_shipped_idx;
DROP INDEX IF EXISTS credit_notes_issued_idx;
DROP INDEX IF EXISTS invoices_issued_idx;
ALTER TABLE users DROP COLUMN IF EXISTS staff_notes;
