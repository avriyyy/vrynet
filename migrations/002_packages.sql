-- Vrynet: tabel packages (toko kredit AI general).
-- Satu baris = satu paket kredit untuk satu model. Harga, budget, limit,
-- dan pool diambil dari sini — bukan konstanta di kode — supaya model baru
-- tinggal ditambah lewat /admin tanpa ubah kode.
-- orders.package_id menunjuk paket yang dibeli (NULL = order lama sebelum
-- ada tabel packages; saat ini 0 order, jadi tidak ada backfill).
CREATE TABLE IF NOT EXISTS packages (
    id BIGSERIAL PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    provider TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    budget_usd DOUBLE PRECISION NOT NULL DEFAULT 3,
    price_idr INTEGER NOT NULL,
    rpm_limit INTEGER NOT NULL DEFAULT 60,
    tpm_limit INTEGER NOT NULL DEFAULT 100000,
    pool_limit_usd DOUBLE PRECISION NOT NULL,
    active BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE orders ADD COLUMN IF NOT EXISTS package_id BIGINT REFERENCES packages(id);
CREATE INDEX IF NOT EXISTS idx_orders_package ON orders (package_id);

-- Seed: satu-satunya paket yang aktif saat ini (idempotent).
INSERT INTO packages (slug, name, provider, model, description, budget_usd, price_idr, rpm_limit, tpm_limit, pool_limit_usd, active)
VALUES (
    'muse-spark-1-3-contributor',
    'Muse Spark 1.3 Contributor',
    'Meta',
    'meta/muse-spark-1.3-contributor',
    'Model reasoning terbaru dari Meta — kuat untuk coding, penalaran, dan agen. Budget $3 hard cap, sekali bayar.',
    3, 10000, 60, 100000, 99, true
)
ON CONFLICT (slug) DO NOTHING;
