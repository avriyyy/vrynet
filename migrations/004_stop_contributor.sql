-- Vrynet: hentikan penjualan paket Spark Contributor.
-- Meta menghapus Muse Spark 1.2/1.3 Contributor dari Model API pada
-- 16 Des 2026 23:00 WIB; request ke model itu gagal setelahnya.
-- Migrasi ini jalan tiap boot (idempotent): paket contributor selalu
-- dinonaktifkan supaya tidak bisa terjual lagi walau DB lama dipakai ulang.
UPDATE packages SET active = false WHERE model LIKE '%-contributor';

-- Paket pengganti Ember-only setara (Rp10.000 = $3 hard cap, pool $99),
-- dimasukkan NONAKTIF: penjualan tidak dibuka ulang otomatis.
-- Admin mengaktifkannya manual lewat /admin setelah pembayaran live siap.
INSERT INTO packages (slug, name, provider, model, description, budget_usd, price_idr, rpm_limit, tpm_limit, pool_limit_usd, active)
VALUES (
    'muse-ember-1-1',
    'Muse Ember 1.1',
    'Meta',
    'meta/muse-ember-1.1',
    'Model cepat dari Meta untuk coding dan chat harian. Budget $3 hard cap, sekali bayar.',
    3, 10000, 60, 500000, 99, false
)
ON CONFLICT (slug) DO NOTHING;
