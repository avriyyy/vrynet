# Vrynet — DESIGN.md

Toko kredit AI dan layanan digital berbasis cloud. Satu halaman utama menjual
paket kredit API: pilih model, bayar QRIS, API key langsung dikirim otomatis.
Audiens: developer dan pengguna AI di Indonesia. Pekerjaan utama halaman ini:
membuat orang percaya dan membeli secepat mungkin, tanpa kebingungan.

Referensi: Material Design 3 (M3, m3.material.io) sebagai sistem desain,
pola toko Stripe (checkout yang jernih, angka tabular, satu aksi utama)
untuk rasa toko yang serius, dan skill frontend-design (anti-slop) untuk
arah kreatif. File ini yang dibaca builder; token di sini adalah hukum.

## Skema warna — M3 dark, seed biru

Satu seed: `#0B57D0` (biru Google). Skema gelap M3, permukaan tonal, tanpa
bayangan drop. Jangan tambah aksen kedua, jangan pakai gradient dekoratif.

- primary `#A8C7FA` — satu-satunya aksi utama (tombol isi, status aktif)
- on-primary `#00315C` — teks di atas primary
- primary-container `#00458F`, on-primary-container `#D3E3FD`
- secondary `#BDC7DC`, on-secondary `#283141`
- error `#FFB4AB`, on-error `#690005`, error-container `#93000A`
- surface `#111418` — halaman
- surface-container-lowest `#0B0E11`
- surface-container-low `#191C20`
- surface-container `#1D2024` — top app bar, nav
- surface-container-high `#282B30` — sheet, kartu menonjol
- surface-container-highest `#33363B` — field isi
- on-surface `#E2E2E6` — teks utama
- on-surface-variant `#C4C6D0` — teks penjelas
- outline `#8E9099`, outline-variant `#44474E` — garis kartu
- inverse-surface `#E2E2E6`, inverse-on-surface `#1A1C1E`

Aturan pasangan: selalu letakkan onX di atas X. Jangan taruh teks primary
di atas primary-container. State hover/press adalah lapisan (state layer)
8%/12% di atas fill yang sama, bukan warna baru.

## Tipografi

Roboto untuk semua teks (400/500/700). JetBrains Mono hanya untuk API key,
contoh kode, dan nomor order — bukan untuk label kecil. Skala M3:

- Display (hero): 36px / 44px, 400
- Headline (judul section): 32px / 40px, 400; 24px / 32px, 400
- Title: 22px / 28px, 400; 16px / 24px, 500
- Body: 16px / 24px, 400; 14px / 20px, 400
- Label (tombol, nav): 14px / 20px, 500; 12px / 16px, 500

Angka uang dan budget pakai tabular figures (`font-feature-settings: "tnum"`).
Kalimat memakai sentence case. Jangan pakai huruf kapital semua untuk label.

## Bentuk dan spasi

Grid 4px, basis 8px. Margin konten 16px (mobile) / 24px (desktop).
Lebar konten maks 1120px. Sudut mengikuti ukuran komponen:

- 4px: field isi, chip, checkbox
- 12px: kartu
- 16px: kartu besar, dialog
- 28px: sheet
- Penuh (pill): tombol isi

Elevasi bersifat tonal: kartu di surface-container, sheet di
surface-container-high, field di surface-container-highest. Jangan menumpuk
drop shadow untuk meniru urutan.

## Komponen

- Top app bar: surface-container, tinggi 64px, logo SVG + "Vrynet", nav
  Models / Cara Pakai / Cek Key / Admin. Satu aksi utama per tampilan.
  Logo: `/static/logo/logo-mark-light.svg` (mark awan+V, #A8C7FA) setinggi
  32px di header; favicon `/static/logo/favicon.svg`. Aset logo lain di
  `static/logo/`: logo-mark.svg (#0B57D0), logo-mark-white.svg,
  logo-icon.svg, logo-lockup.svg dan logo-lockup-light.svg.
- Hero: dua kolom di desktop (kiri copy + CTA, kanan kartu produk), menumpuk
  di mobile. Kiri: chip, headline display, subcopy, SATU tombol isi CTA
  ("Beli Rp10.000") + satu tombol teks sekunder, lalu trust row. Kanan:
  kartu produk menonjol (surface-container-high, sudut 16px) berisi nama
  model, HARGA BESAR, spec list, dan form beli lengkap — produknya sendiri
  adalah visual hero. Tidak boleh ada area kosong lebar di hero.
- Tombol isi (filled): primary, tinggi 40px, padding horizontal 24px,
  label-large, sudut penuh. Satu tombol isi per kartu/section: CTA hero dan
  tombol beli di tiap kartu harga masing-masing adalah aksi utama tempatnya;
  jangan ada dua tombol isi bersebelahan dalam satu kartu. Tombol lain:
  outlined (outline-variant) atau text (tanpa fill).
- Kartu harga (katalog): satu kartu per model, surface-container, sudut
  16px, padding 24px. Isi dari atas: chip provider, nama model, ID model
  mono, HARGA BESAR (36px mobile / 40px desktop, tabular) + caption
  "sekali bayar", spec list berbaris (Budget / Limit / Stok) dengan
  pemisah, lalu FORM BELI (email + tombol isi full-width) yang LANGSUNG
  TERLIHAT tanpa klik. Contoh pemakaian dan endpoint ada di dalam
  <details> sekunder di bawah form, bukan syarat untuk membeli.
- Angka: harga dan budget tabular. Ribuan dipisah titik: "100.000 TPM"
  (helper template `formatNum`), bukan "100000 TPM". "$3 hard cap" ditulis
  dengan spasi: angka tebal + "hard cap" kecil berwarna variant.
- Ritme section: band berselang — hero di surface, katalog di
  surface-container-low, cara pakai di surface, tentang + FAQ di
  surface-container-low. Tiap band padding vertikal 64px.
- Langkah cara pakai: 3 kartu tonal (surface-container-high, sudut 16px)
  berjajar, masing-masing dengan angka besar (32px, primary) di atas judul.
- Chip: sudut 4px, label-medium, untuk provider dan status (HABIS).
- Snackbar: inverse-surface, untuk umpan balik "disalin".
- Dialog/sheet: surface-container-high, sudut 28px atas, untuk konfirmasi.

## Pola toko (Stripe)

- Harga tampil besar dan tabular; fee QRIS dijelaskan sekali, kecil,
  di bawah tombol beli — bukan di mana-mana.
- Hero menjual produknya langsung: kartu produk dengan harga besar dan form
  beli ada di atas lipatan, CTA hero mengarah ke form itu.
- Baris kepercayaan di bawah hero: QRIS · SumoPod · Key otomatis.
  Sekali saja, jangan diulang tiap section.
- Alur beli: pilih model -> isi email -> bayar QRIS -> key tampil.
  Nama aksi konsisten di seluruh alur ("Beli sekarang" di katalog,
  halaman sukses yang sama bahasanya).
- Kegagalan dan kekosongan memberi arah, bukan suasana: "Pembayaran belum
  aktif. Coba lagi nanti." dan "Stok habis" sudah cukup.

## Anti-slop

- Tanpa gradient mesh, tanpa kartu identik berjajar dengan bayangan sama,
  tanpa label huruf kapital semua di atas setiap heading, tanpa "->" di
  akhir link, tanpa satu kata headline yang diwarnai berbeda.
- Satu elemen yang diingat: kartu harga tonal dengan harga besar tabular
  dan tombol beli yang langsung terlihat. Sisanya tenang dan disiplin.
- Copy Bahasa Indonesia, kata kerja aktif, spesifik dan mudah dibaca.
  Satu elemen teks melakukan satu pekerjaan.

## Halaman

home (hero + katalog + cara pakai + FAQ + tentang), sukses (tampil key +
salin + contoh pakai), cek, batal, paycode, error, admin, admin_login,
syarat, privasi, kontak. Semua memakai layout dan token yang sama.

## Akun pengguna (ala OpenRouter)

- Daftar/masuk: email + password (bcrypt, min 8 karakter). Login Google
  ditunda, jangan dibangun. Sesi: cookie HttpOnly + Secure + SameSite=Lax,
  nilai = email + "." + HMAC(SESSION_SECRET, email), 30 hari. Error login
  generik ("Email atau password salah.").
- Beli tanpa login tetap bisa (email saja). Order/key dikaitkan ke akun
  BERDASARKAN EMAIL: setelah daftar/masuk dengan email yang sama, riwayat
  order + key otomatis muncul di dashboard.
- Nav header: belum login tampil "Masuk"; sudah login tampil "Dashboard" +
  email + "Keluar" (POST).
- Dashboard: 3 kartu ringkasan (sisa kredit, terpakai, key aktif), daftar
  key (model, budget, terpakai, sisa, status, tanggal; nilai key MASKED,
  tombol Tampilkan/Salin), pemakaian harian dari LiteLLM /spend/logs
  (spend $ per model — LiteLLM TIDAK memberi angka token, jangan mengarang),
  riwayat order (paket, harga, tanggal, status), hapus key (revoke
  /key/delete, konfirmasi dulu).
- Form auth memakai token CSRF double-submit (cookie + field tersembunyi).
- Kata sandi, secret sesi, master key, dan nilai key pembeli tidak pernah
  di-log atau di-print. Key penuh hanya tampil setelah login + POST reveal.

## Batasan

- Jangan ubah logika backend, route, perilaku sandbox, pool $99, env,
  atau secret apa pun. Hanya lapisan presentasi (templates), DESIGN.md ini,
  dan test yang menegaskan tampilan.
- Jangan tambah dependensi baru. Tetap Tailwind CDN + satu blok <style>
  untuk token M3 dan kelas komponen.
- Halaman publik tidak boleh mengandung kata "sandbox", "SIMULASI", atau
  "Mode sandbox aktif" — penanda itu hanya boleh di /admin.
