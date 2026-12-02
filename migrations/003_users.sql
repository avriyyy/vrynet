-- Vrynet: tabel users (akun pembeli ala OpenRouter).
-- Order/key dikaitkan ke akun BERDASARKAN EMAIL (orders.email == users.email):
-- begitu pembeli daftar/masuk dengan email yang sama, riwayat order + key-nya
-- otomatis muncul di dashboard. Tidak ada migrasi orders di sini (idx_orders_email
-- sudah ada sejak 001).
CREATE TABLE IF NOT EXISTS users (
    id BIGSERIAL PRIMARY KEY,
    email TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_users_email ON users (email);
