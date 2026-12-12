# Vrynet — Toko Kredit AI

Website jualan kredit API AI lewat LiteLLM proxy. Satu endpoint
OpenAI-compatible, banyak model — tiap model dijual sebagai **paket**
(Rp sekali bayar = $ budget, hard cap, tanpa reset).

- Paket Spark Contributor DIHENTIKAN (Meta menghapus model contributor
  16 Des 2026 23:00 WIB; migrasi `004_stop_contributor.sql` menonaktifkannya
  tiap boot). Paket pengganti `meta/muse-ember-1.1` — Rp10.000 = $3,
  60 RPM / 500.000 TPM, pool max $99 (33 paket) — ter-seed NONAKTIF;
  aktifkan manual lewat `/admin` setelah pembayaran live siap.
- Model baru tinggal ditambah lewat `/admin` (form tambah paket) — tanpa ubah kode.
- Pembayaran: SumoPod Managed Payment (QRIS).
- Stack: Go (Chi + pgx), html/template server-side, TailwindCSS via CDN.
- Desain: katalog model ala OpenRouter — dark, rapi, developer-focused.

## Cara kerja

1. Pembeli pilih model di katalog `/` → isi email → order `VRY-YYYYMMDD-XXXX`
   dibuat untuk paket itu.
2. Redirect ke halaman bayar QRIS SumoPod.
3. Webhook `POST /api/webhooks/sumopod` (`payment.completed`, verifikasi
   Svix HMAC / static token) menandai order lunas.
4. **Mode live**: key LiteLLM asli dimint sesuai paket (cek pool per paket
   dulu), disimpan terenkripsi AES-GCM, tampil di `/sukses?order=...`.
5. **Mode sandbox**: order ditandai `test_paid`, tampil key contoh
   `sk-test-...` berlabel TEST. Key asli TIDAK PERNAH dibuat di sandbox.

## Halaman

- `/` — katalog model + detail per model (endpoint, harga, contoh kode, beli) + cara pakai + FAQ
- `/sukses?order=...` — key setelah bayar (tampil 24 jam, tampil ulang pakai email)
- `/cek` — cek sisa budget key via LiteLLM `/key/info`
- `/admin` — login password, manajemen paket (tambah / aktif-nonaktifkan), ringkasan pool, tabel order, lihat key, mint ulang
- `/healthz`, `/readyz`

## Database

- `packages` — paket kredit (slug, nama, provider, model, deskripsi,
  budget_usd, price_idr, rpm_limit, tpm_limit, pool_limit_usd, active).
  Migrasi `002_packages.sql` men-seed paket contributor.
- `orders` — order pembelian, `package_id` menunjuk paket yang dibeli.
  Pool dihitung per paket: terjual = order `paid` + key asli terbit.

## Environment

| Variabel | Keterangan |
|---|---|
| `PORT` | default `8080` |
| `BASE_URL` | default `https://vrynet.apriyudha.my.id` |
| `DATABASE_URL` | Postgres (wajib) |
| `LITELLM_BASE_URL` | default `https://litellm.apriyudha.my.id` |
| `LITELLM_MASTER_KEY` | master key LiteLLM (wajib untuk mint) |
| `SUMOPOD_API_KEY` | API key SumoPod Managed Payment; kosong / `PASTE_...` = pembayaran nonaktif |
| `SUMOPOD_BASE_URL` | default sandbox `https://api-pay-sandbox.sumopod.com` |
| `PAYMENT_MODE` | `sandbox` / `live`; kosong = diturunkan dari `SUMOPOD_BASE_URL` |
| `SUMOPOD_WEBHOOK_SECRET` | secret Svix (`whsec_...`) untuk verifikasi webhook |
| `SUMOPOD_WEBHOOK_TOKEN` | alternatif static token (`x-webhook-token`) |
| `SUMOPOD_VERIFICATION_METHOD` | `signature` (default) / `token` |
| `ADMIN_PASSWORD` | password `/admin` |
| `KEY_ENCRYPTION_KEY` | 32-byte hex untuk enkripsi key di DB (wajib) |

Webhook URL yang didaftarkan di dashboard SumoPod:
`https://vrynet.apriyudha.my.id/api/webhooks/sumopod`

## Jalankan lokal

```bash
go run .   # butuh DATABASE_URL + KEY_ENCRYPTION_KEY
```

## Deploy

Docker multi-stage, port 8080, healthcheck `/healthz`. Deploy via Coolify
(dockerfile build pack) di `https://vrynet.apriyudha.my.id`.

## Keamanan

- Key LiteLLM tidak pernah disimpan plaintext (AES-256-GCM).
- Webhook ditolak 401 tanpa signature/token yang valid.
- Key hanya tampil penuh di `/sukses` (24 jam) dan `/admin` (login).
- Jangan pernah commit secret ke repo ini.
