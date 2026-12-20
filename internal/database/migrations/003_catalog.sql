CREATE TABLE categories (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    parent_id   UUID REFERENCES categories (id) ON DELETE RESTRICT,
    name        TEXT NOT NULL,
    slug        TEXT NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    description TEXT,
    image_url   TEXT,
    position    INT NOT NULL DEFAULT 0,
    is_active   BOOLEAN NOT NULL DEFAULT true,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (parent_id IS NULL OR parent_id <> id)
);
CREATE TRIGGER categories_set_updated_at BEFORE UPDATE ON categories FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE INDEX categories_parent_idx ON categories (parent_id);

-- A size chart is a table shown on the product page: {"columns": ["Size", "Bust (in)", ...], "rows": [["S", "34", ...]]}
CREATE TABLE size_charts (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name       TEXT NOT NULL UNIQUE,
    chart      JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TRIGGER size_charts_set_updated_at BEFORE UPDATE ON size_charts FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE products (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name              TEXT NOT NULL,
    slug              TEXT NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    description       TEXT NOT NULL DEFAULT '',
    category_id       UUID NOT NULL REFERENCES categories (id),
    size_chart_id     UUID REFERENCES size_charts (id) ON DELETE SET NULL,
    hsn_code          TEXT NOT NULL CHECK (hsn_code ~ '^[0-9]{4,8}$'),
    status            TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'active', 'archived')),
    -- Filterable attributes, every value a lower-case string array: {"fabric": ["cotton"], "occasion": ["festive", "wedding"]}
    attributes        JSONB NOT NULL DEFAULT '{}',
    care              TEXT,
    set_contents      TEXT,
    country_of_origin TEXT NOT NULL DEFAULT 'India',
    is_returnable     BOOLEAN NOT NULL DEFAULT true,
    rating_avg        DOUBLE PRECISION NOT NULL DEFAULT 0,
    rating_count      INT NOT NULL DEFAULT 0,
    sold_count        INT NOT NULL DEFAULT 0,
    search_vector     TSVECTOR GENERATED ALWAYS AS (
        setweight(to_tsvector('english', name), 'A') ||
        setweight(jsonb_to_tsvector('english', attributes, '["string"]'), 'B') ||
        setweight(to_tsvector('english', description), 'C')
    ) STORED,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TRIGGER products_set_updated_at BEFORE UPDATE ON products FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE INDEX products_category_idx ON products (category_id) WHERE status = 'active';
CREATE INDEX products_search_idx ON products USING gin (search_vector);
CREATE INDEX products_name_trgm_idx ON products USING gin (name gin_trgm_ops);
CREATE INDEX products_attributes_idx ON products USING gin (attributes jsonb_path_ops);

CREATE TABLE product_variants (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    product_id  UUID NOT NULL REFERENCES products (id) ON DELETE CASCADE,
    sku         TEXT NOT NULL UNIQUE,
    size        TEXT NOT NULL,
    color       TEXT NOT NULL,
    mrp_paise   BIGINT NOT NULL CHECK (mrp_paise > 0),
    price_paise BIGINT NOT NULL CHECK (price_paise > 0),
    -- Stock can never go negative: order placement decrements with "AND stock >= qty".
    stock       INT NOT NULL DEFAULT 0 CHECK (stock >= 0),
    weight_g    INT NOT NULL DEFAULT 0 CHECK (weight_g >= 0),
    is_active   BOOLEAN NOT NULL DEFAULT true,
    position    INT NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (price_paise <= mrp_paise),
    UNIQUE (product_id, size, color)
);
CREATE TRIGGER product_variants_set_updated_at BEFORE UPDATE ON product_variants FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE INDEX product_variants_product_idx ON product_variants (product_id) WHERE is_active;
CREATE INDEX product_variants_low_stock_idx ON product_variants (stock) WHERE is_active;

CREATE TABLE product_images (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    product_id UUID NOT NULL REFERENCES products (id) ON DELETE CASCADE,
    url        TEXT NOT NULL,
    color      TEXT, -- NULL = applies to every colour
    alt        TEXT,
    position   INT NOT NULL DEFAULT 0
);
CREATE INDEX product_images_product_idx ON product_images (product_id, position);

---- create above / drop below ----

DROP TABLE IF EXISTS product_images;
DROP TABLE IF EXISTS product_variants;
DROP TABLE IF EXISTS products;
DROP TABLE IF EXISTS size_charts;
DROP TABLE IF EXISTS categories;
