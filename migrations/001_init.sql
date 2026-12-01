-- Vrynet: tabel orders.
-- status: pending (dibuat, menunggu bayar), paid (live terkonfirmasi + key
--   asli dimint), test_paid (sandbox terkonfirmasi, key contoh TEST),
--   failed (pembayaran gagal / batal).
-- Key LiteLLM ASLI hanya tersimpan terenkripsi di litellm_key_encrypted.
-- test_key adalah key contoh palsu (sk-test-...) khusus sandbox, tidak ada
-- nilainya, boleh plaintext.
CREATE TABLE IF NOT EXISTS orders (
    id BIGSERIAL PRIMARY KEY,
    order_id TEXT NOT NULL UNIQUE,
    email TEXT NOT NULL,
    amount_idr INTEGER NOT NULL DEFAULT 10000,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'paid', 'test_paid', 'failed')),
    sumopod_payment_id TEXT,
    litellm_key_alias TEXT,
    litellm_key_id TEXT,
    litellm_key_encrypted BYTEA,
    test_key TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    paid_at TIMESTAMPTZ,
    key_viewed_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_orders_status ON orders (status);
CREATE INDEX IF NOT EXISTS idx_orders_email ON orders (email);
CREATE INDEX IF NOT EXISTS idx_orders_created ON orders (created_at DESC);
