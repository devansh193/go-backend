CREATE TABLE users (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Deleted accounts get a 'deleted:<hash>' tombstone so the number can sign up again.
    phone             TEXT NOT NULL UNIQUE CHECK (phone ~ '^\+91[6-9][0-9]{9}$' OR phone LIKE 'deleted:%'),
    name              TEXT,
    email             TEXT,
    role              TEXT NOT NULL DEFAULT 'customer'
                      CHECK (role IN ('customer', 'super_admin', 'store_manager', 'order_ops', 'catalog_manager')),
    is_blocked        BOOLEAN NOT NULL DEFAULT false,
    rto_count         INT NOT NULL DEFAULT 0,
    consent_version   TEXT,
    consent_at        TIMESTAMPTZ,
    marketing_consent BOOLEAN NOT NULL DEFAULT false,
    totp_secret_enc   BYTEA,
    totp_enabled      BOOLEAN NOT NULL DEFAULT false,
    deleted_at        TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TRIGGER users_set_updated_at BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE INDEX users_staff_idx ON users (role) WHERE role <> 'customer';

CREATE TABLE sessions (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id            UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    refresh_token_hash BYTEA NOT NULL UNIQUE,
    mfa                BOOLEAN NOT NULL DEFAULT false,
    expires_at         TIMESTAMPTZ NOT NULL,
    revoked_at         TIMESTAMPTZ,
    user_agent         TEXT,
    ip                 TEXT,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX sessions_active_user_idx ON sessions (user_id) WHERE revoked_at IS NULL;

CREATE TABLE pincodes (
    pincode        TEXT PRIMARY KEY CHECK (pincode ~ '^[1-9][0-9]{5}$'),
    district       TEXT NOT NULL,
    state          TEXT NOT NULL,
    gst_state_code TEXT NOT NULL CHECK (gst_state_code ~ '^[0-9]{2}$'),
    serviceable    BOOLEAN NOT NULL DEFAULT true,
    cod_allowed    BOOLEAN NOT NULL DEFAULT true
);

CREATE TABLE addresses (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    phone      TEXT NOT NULL CHECK (phone ~ '^\+91[6-9][0-9]{9}$'),
    line1      TEXT NOT NULL,
    line2      TEXT,
    landmark   TEXT,
    pincode    TEXT NOT NULL REFERENCES pincodes (pincode),
    city       TEXT NOT NULL,
    state      TEXT NOT NULL,
    type       TEXT NOT NULL DEFAULT 'home' CHECK (type IN ('home', 'work', 'other')),
    is_default BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TRIGGER addresses_set_updated_at BEFORE UPDATE ON addresses FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE INDEX addresses_user_idx ON addresses (user_id);
CREATE UNIQUE INDEX addresses_one_default_idx ON addresses (user_id) WHERE is_default;

CREATE TABLE audit_logs (
    id         BIGSERIAL PRIMARY KEY,
    actor_id   UUID REFERENCES users (id),
    method     TEXT NOT NULL,
    route      TEXT NOT NULL,
    path       TEXT NOT NULL,
    status     INT NOT NULL,
    body       JSONB,
    ip         TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX audit_logs_created_idx ON audit_logs (created_at DESC);
CREATE INDEX audit_logs_actor_idx ON audit_logs (actor_id, created_at DESC);

---- create above / drop below ----

DROP TABLE IF EXISTS audit_logs;
DROP TABLE IF EXISTS addresses;
DROP TABLE IF EXISTS pincodes;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS users;
