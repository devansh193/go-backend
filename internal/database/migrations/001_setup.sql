CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- Keeps updated_at current on every UPDATE. Attach per table:
-- CREATE TRIGGER set_updated_at BEFORE UPDATE ON <table> FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE OR REPLACE FUNCTION set_updated_at() RETURNS trigger AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- Gapless per-financial-year counters for GST documents (invoices, credit notes).
-- Incremented with UPDATE ... RETURNING inside the same transaction that issues the document.
CREATE TABLE doc_sequences (
    kind       TEXT    NOT NULL,
    fy         TEXT    NOT NULL, -- e.g. '26-27'
    last_value BIGINT  NOT NULL DEFAULT 0,
    PRIMARY KEY (kind, fy)
);

---- create above / drop below ----

DROP TABLE IF EXISTS doc_sequences;
DROP FUNCTION IF EXISTS set_updated_at();
DROP EXTENSION IF EXISTS pg_trgm;
