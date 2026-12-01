# Vrynet — Jual Kredit AI Muse Spark

Website jualan kredit API **Meta Muse Spark 1.3 (Contributor)** lewat LiteLLM proxy.
Satu paket: **Rp10.000 = $3 kredit**. Pool jualan max **$99 (33 paket)**.

- Model yang dijual HANYA `meta/muse-spark-1.3-contributor`.
- Key: `max_budget` $3 hard cap (tanpa reset), 60 RPM / 100.000 TPM.
- Pembayaran: SumoPod Managed Payment (QRIS).
- Stack: Go (Chi + pgx), html/template server-side, TailwindCSS via CDN.

## Cara kerja

1. Pembeli isi email di `/` → order `VRY-YYYYMMDD-XXXX` dibuat.
2. Redirect ke halaman bayar QRIS SumoPod.
3. Webhook `POST /api/webhooks/sumopod` (`payment.completed`, verifikasi
   Svix HMAC / static token) menandai order lunas.
4. **Mode live**: key LiteLLM asli dimint (cek pool dulu), disimpan
   terenkripsi AES-GCM, tampil di `/sukses?order=...`.
5. **Mode sandbox**: order ditandai `test_paid`, tampil key contoh
   `sk-test-...` berlabel TEST. Key asli TIDAK PERNAH dibuat di sandbox.

## Halaman

- `/` — landing + beli + stok live + cara pakai + FAQ
- `/sukses?order=...` — key setelah bayar (tampil 24 jam, tampil ulang pakai email)
- `/cek` — cek sisa budget key via LiteLLM `/key/info`
- `/admin` — login password, ringkasan pool, tabel order, lihat key, mint ulang
- `/healthz`, `/readyz`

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
