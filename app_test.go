package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---------- memStore: implementasi Store in-memory untuk test ----------

type memStore struct {
	mu       sync.Mutex
	orders   map[string]*Order
	byPay    map[string]string
	seq      int64
	enc      map[string][]byte
	packages map[int64]*Package
	pkgSeq   int64
	users    map[string]*User
}

func newMemStore() *memStore {
	m := &memStore{orders: map[string]*Order{}, byPay: map[string]string{}, enc: map[string][]byte{}, packages: map[int64]*Package{}, users: map[string]*User{}}
	// Seed paket contributor (sama seperti migrasi 002).
	m.pkgSeq = 1
	m.packages[1] = &Package{
		ID: 1, Slug: "muse-spark-1-3-contributor", Name: "Muse Spark 1.3 Contributor",
		Provider: "Meta", Model: "meta/muse-spark-1.3-contributor",
		Description: "Model reasoning terbaru dari Meta.", BudgetUSD: 3,
		PriceIDR: 10000, RPMLimit: 60, TPMLimit: 100000, PoolLimitUSD: 99, Active: true,
		CreatedAt: time.Now(),
	}
	return m
}

func (m *memStore) pkgSoldLocked(packageID int64) int {
	n := 0
	for _, o := range m.orders {
		if o.PackageID == packageID && o.Status == "paid" {
			if _, ok := m.enc[o.OrderID]; ok {
				n++
			}
		}
	}
	return n
}

func (m *memStore) refreshPkgLocked(p *Package) {
	p.Sold = m.pkgSoldLocked(p.ID)
	p.Remaining = p.PoolTotal() - p.Sold
	if p.Remaining < 0 {
		p.Remaining = 0
	}
}

func (m *memStore) clone(o *Order) *Order {
	c := *o
	return &c
}

func (m *memStore) CreateOrder(ctx context.Context, o *Order) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.orders[o.OrderID]; ok {
		return fmt.Errorf("duplicate order_id")
	}
	m.seq++
	o.ID = m.seq
	o.Status = "pending"
	o.CreatedAt = time.Now()
	if p, ok := m.packages[o.PackageID]; ok {
		o.PackageSlug = p.Slug
		o.PackageName = p.Name
		o.PackageModel = p.Model
	}
	m.orders[o.OrderID] = m.clone(o)
	return nil
}

func (m *memStore) GetOrder(ctx context.Context, orderID string) (*Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.orders[orderID]
	if !ok {
		return nil, ErrOrderNotFound
	}
	return m.clone(o), nil
}

func (m *memStore) GetOrderByPaymentID(ctx context.Context, paymentID string) (*Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.byPay[paymentID]
	if !ok {
		return nil, ErrOrderNotFound
	}
	return m.clone(m.orders[id]), nil
}

func (m *memStore) SetPaymentID(ctx context.Context, orderID, paymentID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if o, ok := m.orders[orderID]; ok {
		o.SumopodPaymentID = paymentID
		m.byPay[paymentID] = orderID
	}
	return nil
}

func (m *memStore) MarkPaid(ctx context.Context, orderID, paymentID string) (bool, *Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.orders[orderID]
	if !ok || o.Status != "pending" {
		return false, nil, nil
	}
	now := time.Now()
	o.Status = "paid"
	o.PaidAt = &now
	o.SumopodPaymentID = paymentID
	m.byPay[paymentID] = orderID
	return true, m.clone(o), nil
}

func (m *memStore) MarkTestPaid(ctx context.Context, orderID, paymentID, testKey string) (bool, *Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.orders[orderID]
	if !ok || o.Status != "pending" {
		return false, nil, nil
	}
	now := time.Now()
	o.Status = "test_paid"
	o.PaidAt = &now
	o.SumopodPaymentID = paymentID
	o.TestKey = testKey
	m.byPay[paymentID] = orderID
	return true, m.clone(o), nil
}

func (m *memStore) MarkFailed(ctx context.Context, orderID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if o, ok := m.orders[orderID]; ok && o.Status == "pending" {
		o.Status = "failed"
	}
	return nil
}

func (m *memStore) StoreKey(ctx context.Context, orderID, alias, keyID string, encrypted []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.orders[orderID]
	if !ok {
		return ErrOrderNotFound
	}
	if _, exists := m.enc[orderID]; exists {
		return nil
	}
	o.LiteLLMKeyAlias = alias
	o.LiteLLMKeyID = keyID
	o.HasKey = true
	m.enc[orderID] = encrypted
	return nil
}

func (m *memStore) MarkKeyViewed(ctx context.Context, orderID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if o, ok := m.orders[orderID]; ok && o.KeyViewedAt == nil {
		now := time.Now()
		o.KeyViewedAt = &now
	}
	return nil
}

func (m *memStore) GetEncryptedKey(ctx context.Context, orderID string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	enc, ok := m.enc[orderID]
	if !ok {
		if _, exists := m.orders[orderID]; !exists {
			return nil, ErrOrderNotFound
		}
		return nil, nil
	}
	return enc, nil
}

func (m *memStore) CountSoldByPackage(ctx context.Context, packageID int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pkgSoldLocked(packageID), nil
}

func (m *memStore) ListPackages(ctx context.Context, activeOnly bool) ([]*Package, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*Package
	for _, p := range m.packages {
		if activeOnly && !p.Active {
			continue
		}
		c := *p
		m.refreshPkgLocked(&c)
		out = append(out, &c)
	}
	return out, nil
}

func (m *memStore) GetPackage(ctx context.Context, id int64) (*Package, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.packages[id]
	if !ok {
		return nil, ErrPackageNotFound
	}
	c := *p
	m.refreshPkgLocked(&c)
	return &c, nil
}

func (m *memStore) GetPackageBySlug(ctx context.Context, slug string) (*Package, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.packages {
		if p.Slug == slug {
			c := *p
			m.refreshPkgLocked(&c)
			return &c, nil
		}
	}
	return nil, ErrPackageNotFound
}

func (m *memStore) CreatePackage(ctx context.Context, p *Package) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, q := range m.packages {
		if q.Slug == p.Slug {
			return fmt.Errorf("slug sudah dipakai")
		}
	}
	m.pkgSeq++
	p.ID = m.pkgSeq
	p.Active = true
	p.CreatedAt = time.Now()
	m.packages[p.ID] = p
	return nil
}

func (m *memStore) SetPackageActive(ctx context.Context, id int64, active bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.packages[id]
	if !ok {
		return ErrPackageNotFound
	}
	p.Active = active
	return nil
}

func (m *memStore) ListOrders(ctx context.Context, limit int) ([]*Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*Order
	for _, o := range m.orders {
		out = append(out, m.clone(o))
	}
	return out, nil
}

func (m *memStore) Ping(ctx context.Context) error { return nil }

// ---------- users (memory) ----------

func (m *memStore) CreateUser(ctx context.Context, email, passwordHash string) (*User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[email]; ok {
		return nil, ErrEmailTaken
	}
	u := &User{ID: int64(len(m.users)) + 1, Email: email, PasswordHash: passwordHash, CreatedAt: time.Now()}
	m.users[email] = u
	return u, nil
}

func (m *memStore) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[email]
	if !ok {
		return nil, ErrUserNotFound
	}
	return u, nil
}

func (m *memStore) ListOrdersByEmail(ctx context.Context, email string, limit int) ([]*Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*Order
	for _, o := range m.orders {
		if o.Email == email {
			out = append(out, m.clone(o))
		}
	}
	return out, nil
}

// ---------- helpers ----------

func testEncKey(t *testing.T) []byte {
	t.Helper()
	b, err := hex.DecodeString("00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func testConfig(mode string) *Config {
	cfg := &Config{
		Port:             "8080",
		BaseURL:          "https://vrynet.apriyudha.my.id",
		DatabaseURL:      "postgres://test/test",
		LiteLLMBaseURL:   "https://litellm.apriyudha.my.id",
		LiteLLMMasterKey: "sk-test-master",
		SumoPodAPIKey:    "sandbox-key-123",
		SumoPodBaseURL:   "https://api-pay-sandbox.sumopod.com",
		PaymentMode:      mode,
		WebhookSecret:    "whsec_" + base64.StdEncoding.EncodeToString([]byte("test-webhook-secret")),
		VerifyMethod:     "signature",
		AdminPassword:    "admin-secret",
	}
	key, _ := hex.DecodeString("00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	cfg.KeyEncryptionKey = key
	sessKey, _ := hex.DecodeString("ffeeddccbbaa99887766554433221100ffeeddccbbaa99887766554433221100")
	cfg.SessionSecret = sessKey
	sum := sha256.Sum256([]byte("vrynet-admin-session:" + cfg.AdminPassword))
	cfg.AdminSessionSecret = sum[:]
	return cfg
}

func testApp(t *testing.T, mode string) (*App, *memStore) {
	t.Helper()
	wib, _ := time.LoadLocation("Asia/Jakarta")
	if wib == nil {
		wib = time.FixedZone("WIB", 7*3600)
	}
	store := newMemStore()
	cfg := testConfig(mode)
	app, err := newApp(cfg, store, wib)
	if err != nil {
		t.Fatalf("newApp: %v", err)
	}
	return app, store
}

// stub SumoPod: mengembalikan payment_link_url.
func stubSumoPod(t *testing.T, calls *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/payments" && r.Method == "POST" {
			*calls++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"payment_id":       "pay-123",
				"order_id":         body["order_id"],
				"payment_link_url": "https://pay.sumopod.test/checkout/pay-123",
				"status":           "pending",
			})
			return
		}
		http.NotFound(w, r)
	}))
}

// stub LiteLLM: /key/generate + /key/info.
func stubLiteLLM(t *testing.T, genCalls *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/key/generate":
			*genCalls++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			// Validasi aturan jualan: tanpa budget_duration, model contributor.
			if _, ok := body["budget_duration"]; ok {
				w.WriteHeader(400)
				_, _ = io.WriteString(w, `{"error":"budget_duration tidak boleh dikirim"}`)
				return
			}
			if body["max_budget"] != 3.0 {
				w.WriteHeader(400)
				_, _ = io.WriteString(w, `{"error":"max_budget harus 3"}`)
				return
			}
			models, _ := body["models"].([]any)
			if len(models) != 1 || models[0] != "meta/muse-spark-1.3-contributor" {
				w.WriteHeader(400)
				_, _ = io.WriteString(w, `{"error":"model harus contributor"}`)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"key":    "sk-live-test-key-abc123",
				"key_id": "key-id-1",
			})
		case "/key/info":
			auth := r.Header.Get("Authorization")
			if auth != "Bearer sk-live-test-key-abc123" {
				w.WriteHeader(401)
				_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"key_alias":  "vrynet-VRY-20261201-ABCD",
				"spend":      1.25,
				"max_budget": 3.0,
				"models":     []string{"meta/muse-spark-1.3-contributor"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
}

func signSvix(t *testing.T, secret, id, ts string, body []byte) string {
	t.Helper()
	key := strings.TrimPrefix(secret, "whsec_")
	secretBytes, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, secretBytes)
	mac.Write([]byte(id + "." + ts + "." + string(body)))
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func doWebhook(t *testing.T, handler http.Handler, secret, event, orderID, paymentID string) *httptest.ResponseRecorder {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"event_type": event,
		"data":       map[string]any{"order_id": orderID, "payment_id": paymentID},
	})
	req := httptest.NewRequest("POST", "/api/webhooks/sumopod", bytes.NewReader(payload))
	id := "msg-1"
	ts := fmt.Sprintf("%d", time.Now().Unix())
	req.Header.Set("svix-id", id)
	req.Header.Set("svix-timestamp", ts)
	req.Header.Set("svix-signature", signSvix(t, secret, id, ts, payload))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// ---------- unit test ----------

func TestCryptoRoundTrip(t *testing.T) {
	key := testEncKey(t)
	enc, err := encryptKey(key, []byte("sk-rahasia-123"))
	if err != nil {
		t.Fatal(err)
	}
	dec, err := decryptKey(key, enc)
	if err != nil {
		t.Fatal(err)
	}
	if string(dec) != "sk-rahasia-123" {
		t.Fatalf("dekripsi salah: %q", dec)
	}
	// Tamper harus gagal.
	enc[len(enc)-1] ^= 1
	if _, err := decryptKey(key, enc); err == nil {
		t.Fatal("data yang dirusak harus gagal didekripsi")
	}
}

func TestFakeTestKey(t *testing.T) {
	a := fakeTestKey("VRY-20261201-ABCD")
	b := fakeTestKey("VRY-20261201-ABCD")
	if a != b {
		t.Fatal("fake key harus deterministik per order")
	}
	if !strings.HasPrefix(a, "sk-test-") {
		t.Fatalf("fake key harus berprefix sk-test-, dapat %q", a)
	}
	if fakeTestKey("VRY-20261201-WXYZ") == a {
		t.Fatal("order berbeda harus beda fake key")
	}
}

func TestVerifySvix(t *testing.T) {
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("rahasia"))
	body := []byte(`{"event_type":"payment.completed"}`)
	id, ts := "msg-9", "1700000000"
	sig := signSvix(t, secret, id, ts, body)
	if !verifySvixSignature(secret, id, ts, sig, body) {
		t.Fatal("signature valid harus lolos")
	}
	if verifySvixSignature(secret, id, ts, sig, []byte(`{"event_type":"payment.failed"}`)) {
		t.Fatal("body yang diubah harus gagal")
	}
	if verifySvixSignature("whsec_"+base64.StdEncoding.EncodeToString([]byte("salah")), id, ts, sig, body) {
		t.Fatal("secret salah harus gagal")
	}
	if verifySvixSignature(secret, id, ts, "", body) {
		t.Fatal("signature kosong harus gagal")
	}
}

func TestVerifyToken(t *testing.T) {
	if !verifyWebhookToken("tok-123", "tok-123") {
		t.Fatal("token sama harus lolos")
	}
	if verifyWebhookToken("tok-123", "tok-999") {
		t.Fatal("token beda harus gagal")
	}
	if verifyWebhookToken("", "tok-123") {
		t.Fatal("token belum dikonfigurasi harus gagal")
	}
}

func TestNormalizeSumoPodBase(t *testing.T) {
	cases := map[string]string{
		"https://api-pay-sandbox.sumopod.com":        "https://api-pay-sandbox.sumopod.com",
		"https://api-pay-sandbox.sumopod.com/":       "https://api-pay-sandbox.sumopod.com",
		"https://api-pay-sandbox.sumopod.com/api/v1": "https://api-pay-sandbox.sumopod.com",
		"https://api-pay.sumopod.com/api/v1/":        "https://api-pay.sumopod.com",
	}
	for in, want := range cases {
		if got := normalizeSumoPodBase(in); got != want {
			t.Fatalf("normalize(%q) = %q, mau %q", in, got, want)
		}
	}
}

func TestOrderIDFormat(t *testing.T) {
	app, _ := testApp(t, "sandbox")
	id := app.newOrderID()
	if len(id) != 17 || !strings.HasPrefix(id, "VRY-") {
		t.Fatalf("format order_id salah: %q", id)
	}
	parts := strings.Split(id, "-")
	if len(parts) != 3 || len(parts[1]) != 8 || len(parts[2]) != 4 {
		t.Fatalf("format order_id salah: %q", id)
	}
}

func TestValidEmail(t *testing.T) {
	if !validEmail("budi@example.com") {
		t.Fatal("email valid ditolak")
	}
	for _, bad := range []string{"", "budi", "budi@", "budi@x", "a b@c.id"} {
		if validEmail(bad) {
			t.Fatalf("email %q harus ditolak", bad)
		}
	}
}

func TestPaymentsEnabled(t *testing.T) {
	cfg := testConfig("sandbox")
	cfg.SumoPodAPIKey = ""
	if cfg.PaymentsEnabled() {
		t.Fatal("key kosong harus nonaktif")
	}
	cfg.SumoPodAPIKey = "PASTE_SANDBOX_KEY_DI_SINI"
	if cfg.PaymentsEnabled() {
		t.Fatal("placeholder harus nonaktif")
	}
	cfg.SumoPodAPIKey = "sk-live-abc"
	if !cfg.PaymentsEnabled() {
		t.Fatal("key asli harus aktif")
	}
}

// ---------- flow test ----------

func TestHomeRenders(t *testing.T) {
	app, _ := testApp(t, "sandbox")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	buildRouter(app).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("home status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Vrynet", "Models", "Muse Spark", "Rp10.000", "Meta", "Tentang Vrynet Cloud", "Hubungi kami", "/syarat-ketentuan", "/privasi", "/kontak",
		// Penanda sistem M3 (DESIGN.md): token + komponen.
		"Kredit API AI, sekali bayar.", "m3-btn-filled", "m3-field", "Roboto", "--m3-primary", "Bayar QRIS", "Key dikirim otomatis",
		// Penanda layout toko (DESIGN.md): harga besar, kartu harga, CTA hero,
		// ribuan dipisah titik, form beli langsung terlihat.
		"m3-price", "m3-pricing-card", "Beli Rp10.000", "Beli sekarang", "100.000 TPM", "sekali bayar"} {
		if !strings.Contains(body, want) {
			t.Fatalf("home tidak mengandung %q", want)
		}
	}
	for _, banned := range []string{"SANDBOX", "SIMULASI", "Mode sandbox aktif"} {
		if strings.Contains(body, banned) {
			t.Fatalf("home masih mengandung %q", banned)
		}
	}
}

// TestHomeBuyFormsVisible: form beli harus langsung terlihat di kartu hero
// DAN di kartu katalog — bukan tersembunyi di balik klik expand.
func TestHomeBuyFormsVisible(t *testing.T) {
	app, _ := testApp(t, "sandbox")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	buildRouter(app).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("home status %d", rec.Code)
	}
	body := rec.Body.String()
	if n := strings.Count(body, `action="/beli"`); n < 2 {
		t.Fatalf("form beli hanya muncul %d kali, mau >= 2 (hero + katalog)", n)
	}
	if strings.Contains(body, `id="detail-`) || strings.Contains(body, `class="hidden"`) {
		t.Fatal("home masih memakai detail tersembunyi (pola tabel lama)")
	}
	if !strings.Contains(body, `id="hero-beli"`) {
		t.Fatal("kartu produk hero tidak ada (id hero-beli)")
	}
}

// TestPublicPagesNoSandbox: semua halaman publik tidak boleh mengandung
// kata sandbox/SIMULASI (penanda itu hanya boleh di /admin).
func TestPublicPagesNoSandbox(t *testing.T) {
	app, _ := testApp(t, "sandbox")
	for _, path := range []string{"/", "/cek", "/syarat-ketentuan", "/privasi", "/kontak", "/batal"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		buildRouter(app).ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s status %d", path, rec.Code)
		}
		body := rec.Body.String()
		if strings.Contains(strings.ToLower(body), "sandbox") || strings.Contains(body, "SIMULASI") {
			t.Fatalf("%s masih mengandung penanda sandbox", path)
		}
	}
}

// TestStaticLogo: aset logo harus tersaji + favicon redirect ke SVG.
func TestStaticLogo(t *testing.T) {
	app, _ := testApp(t, "sandbox")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/static/logo/logo-mark-light.svg", nil)
	buildRouter(app).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("logo mark harus 200, dapat %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "svg") {
		t.Fatalf("logo mark harus Content-Type svg, dapat %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "<svg") {
		t.Fatal("logo mark harus berisi SVG")
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/favicon.ico", nil)
	buildRouter(app).ServeHTTP(rec, req)
	if rec.Code != 303 {
		t.Fatalf("favicon harus redirect 303, dapat %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/static/logo/favicon.svg" {
		t.Fatalf("favicon harus redirect ke /static/logo/favicon.svg, dapat %q", loc)
	}
}

func TestStaticPages(t *testing.T) {
	app, _ := testApp(t, "sandbox")
	for _, tc := range []struct {
		path string
		want string
	}{
		{"/syarat-ketentuan", "Syarat &amp; Ketentuan"},
		{"/privasi", "Kebijakan Privasi"},
		{"/kontak", "apriyudha307@gmail.com"},
		{"/cek", "Cek Key"},
		{"/cek", "m3-btn-filled"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", tc.path, nil)
		buildRouter(app).ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s status %d", tc.path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s tidak mengandung %q", tc.path, tc.want)
		}
	}
}

func TestBuyPaymentsDisabled(t *testing.T) {
	app, _ := testApp(t, "sandbox")
	app.cfg.SumoPodAPIKey = "PASTE_SANDBOX_KEY_DI_SINI"
	form := url.Values{"email": {"budi@example.com"}, "package": {"muse-spark-1-3-contributor"}}
	req := httptest.NewRequest("POST", "/beli", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Pembayaran belum aktif") {
		t.Fatal("harus tampil pesan pembayaran belum aktif")
	}
}

func TestBuyUnknownPackage(t *testing.T) {
	app, _ := testApp(t, "sandbox")
	form := url.Values{"email": {"budi@example.com"}, "package": {"tidak-ada"}}
	req := httptest.NewRequest("POST", "/beli", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Paket tidak ditemukan") {
		t.Fatal("paket tidak dikenal harus ditolak")
	}
}

func TestBuyFlowSandbox(t *testing.T) {
	app, store := testApp(t, "sandbox")
	var payCalls, genCalls int
	sp := stubSumoPod(t, &payCalls)
	defer sp.Close()
	ll := stubLiteLLM(t, &genCalls)
	defer ll.Close()
	app.sumopod = newSumoPodClient("sandbox-key-123", sp.URL)
	app.litellm = newLiteLLMClient(ll.URL, "sk-test-master")

	// 1. Beli -> redirect ke payment link.
	form := url.Values{"email": {"budi@example.com"}, "package": {"muse-spark-1-3-contributor"}}
	req := httptest.NewRequest("POST", "/beli", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	if rec.Code != 303 {
		t.Fatalf("beli harus redirect 303, dapat %d: %s", rec.Code, truncate(rec.Body.String(), 200))
	}
	loc := rec.Header().Get("Location")
	if !strings.Contains(loc, "pay.sumopod.test") {
		t.Fatalf("redirect harus ke SumoPod, dapat %q", loc)
	}
	if payCalls != 1 {
		t.Fatalf("SumoPod harus dipanggil 1x, dipanggil %d", payCalls)
	}

	// Ambil order_id dari store.
	orders, _ := store.ListOrders(context.Background(), 10)
	if len(orders) != 1 {
		t.Fatalf("harus ada 1 order, ada %d", len(orders))
	}
	orderID := orders[0].OrderID
	if orders[0].PackageID != 1 || orders[0].PackageName != "Muse Spark 1.3 Contributor" {
		t.Fatalf("order harus tercatat paket contributor, dapat %+v", orders[0])
	}

	// 2. Webhook sandbox payment.completed (signature benar).
	rec = doWebhook(t, buildRouter(app), app.cfg.WebhookSecret, "payment.completed", orderID, "pay-123")
	if rec.Code != 200 {
		t.Fatalf("webhook sandbox harus 200, dapat %d: %s", rec.Code, rec.Body.String())
	}
	if genCalls != 0 {
		t.Fatalf("sandbox TIDAK BOLEH mint key LiteLLM (genCalls=%d)", genCalls)
	}
	o, _ := store.GetOrder(context.Background(), orderID)
	if o.Status != "test_paid" {
		t.Fatalf("status harus test_paid, dapat %q", o.Status)
	}
	if !strings.HasPrefix(o.TestKey, "sk-test-") {
		t.Fatalf("test key harus sk-test-, dapat %q", o.TestKey)
	}
	sold, _ := store.CountSoldByPackage(context.Background(), 1)
	if sold != 0 {
		t.Fatalf("order sandbox tidak boleh masuk hitungan pool, sold=%d", sold)
	}

	// 3. Webhook duplikat: tetap 200, tidak ada efek ganda.
	rec = doWebhook(t, buildRouter(app), app.cfg.WebhookSecret, "payment.completed", orderID, "pay-123")
	if rec.Code != 200 {
		t.Fatalf("webhook duplikat harus 200, dapat %d", rec.Code)
	}
	if genCalls != 0 {
		t.Fatal("webhook duplikat sandbox tidak boleh mint key")
	}

	// 4. Halaman sukses menampilkan key TEST berlabel.
	req = httptest.NewRequest("GET", "/sukses?order="+orderID, nil)
	rec = httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, "sk-test-") || !strings.Contains(body, "Key contoh") {
		t.Fatal("halaman sukses sandbox harus menampilkan key contoh berlabel contoh")
	}
}

func TestWebhookBadSignature(t *testing.T) {
	app, _ := testApp(t, "sandbox")
	payload := []byte(`{"event_type":"payment.completed","data":{"order_id":"VRY-20261201-ABCD","payment_id":"pay-1"}}`)
	req := httptest.NewRequest("POST", "/api/webhooks/sumopod", bytes.NewReader(payload))
	req.Header.Set("svix-id", "msg-1")
	req.Header.Set("svix-timestamp", "1700000000")
	req.Header.Set("svix-signature", "v1,AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	rec := httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("signature salah harus 401, dapat %d", rec.Code)
	}
}

func TestWebhookLiveMintsOnce(t *testing.T) {
	app, store := testApp(t, "live")
	var payCalls, genCalls int
	sp := stubSumoPod(t, &payCalls)
	defer sp.Close()
	ll := stubLiteLLM(t, &genCalls)
	defer ll.Close()
	app.sumopod = newSumoPodClient("live-key-123", sp.URL)
	app.litellm = newLiteLLMClient(ll.URL, "sk-test-master")

	// Buat order langsung via store (simulasi sudah beli).
	orderID := "VRY-20261201-TEST"
	_ = store.CreateOrder(context.Background(), &Order{OrderID: orderID, Email: "ani@example.com", AmountIDR: 10000, PackageID: 1})

	rec := doWebhook(t, buildRouter(app), app.cfg.WebhookSecret, "payment.completed", orderID, "pay-123")
	if rec.Code != 200 {
		t.Fatalf("webhook live harus 200, dapat %d: %s", rec.Code, rec.Body.String())
	}
	if genCalls != 1 {
		t.Fatalf("live harus mint key 1x, genCalls=%d", genCalls)
	}
	o, _ := store.GetOrder(context.Background(), orderID)
	if o.Status != "paid" || !o.HasKey {
		t.Fatalf("order harus paid + key, status=%q hasKey=%v", o.Status, o.HasKey)
	}
	sold, _ := store.CountSoldByPackage(context.Background(), 1)
	if sold != 1 {
		t.Fatalf("pool harus 1, dapat %d", sold)
	}

	// Webhook duplikat: tidak mint lagi.
	rec = doWebhook(t, buildRouter(app), app.cfg.WebhookSecret, "payment.completed", orderID, "pay-123")
	if rec.Code != 200 {
		t.Fatalf("webhook duplikat harus 200, dapat %d", rec.Code)
	}
	if genCalls != 1 {
		t.Fatalf("webhook duplikat tidak boleh mint lagi, genCalls=%d", genCalls)
	}

	// Halaman sukses menampilkan key asli.
	req := httptest.NewRequest("GET", "/sukses?order="+orderID, nil)
	rec = httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "sk-live-test-key-abc123") {
		t.Fatal("halaman sukses live harus menampilkan key asli")
	}
}

func TestCheckKey(t *testing.T) {
	app, _ := testApp(t, "live")
	var genCalls int
	ll := stubLiteLLM(t, &genCalls)
	defer ll.Close()
	app.litellm = newLiteLLMClient(ll.URL, "sk-test-master")

	// Key salah -> gagal rapi.
	req := httptest.NewRequest("POST", "/api/keyinfo", strings.NewReader(`{"key":"sk-salah"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out["ok"] != false {
		t.Fatalf("key salah harus ok=false, dapat %v", out)
	}

	// Key benar -> sisa budget $1.75.
	req = httptest.NewRequest("POST", "/api/keyinfo", strings.NewReader(`{"key":"sk-live-test-key-abc123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out["ok"] != true || out["remaining"] != 1.75 {
		t.Fatalf("cek key benar harus remaining 1.75, dapat %v", out)
	}
}

func TestAdminFlow(t *testing.T) {
	app, store := testApp(t, "live")
	_ = store.CreateOrder(context.Background(), &Order{OrderID: "VRY-20261201-ADM1", Email: "cici@example.com", AmountIDR: 10000, PackageID: 1})
	// Tandai paid + simpan key terenkripsi.
	_, _, _ = store.MarkPaid(context.Background(), "VRY-20261201-ADM1", "pay-9")
	enc, _ := encryptKey(testEncKey(t), []byte("sk-live-test-key-abc123"))
	_ = store.StoreKey(context.Background(), "VRY-20261201-ADM1", "vrynet-VRY-20261201-ADM1", "key-id-1", enc)

	router := buildRouter(app)

	// Belum login -> form login.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest("GET", "/admin", nil))
	if !strings.Contains(rec.Body.String(), "Login Admin") {
		t.Fatal("admin tanpa login harus tampil form login")
	}

	// Login salah.
	form := url.Values{"password": {"salah"}}
	req := httptest.NewRequest("POST", "/admin/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "Password salah") {
		t.Fatal("login salah harus ditolak")
	}

	// Login benar -> cookie, dashboard tampil.
	form = url.Values{"password": {"admin-secret"}}
	req = httptest.NewRequest("POST", "/admin/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != 303 {
		t.Fatalf("login benar harus redirect 303, dapat %d", rec.Code)
	}
	cookie := rec.Header().Get("Set-Cookie")
	if !strings.Contains(cookie, "vrynet_admin=") {
		t.Fatal("login harus set cookie vrynet_admin")
	}
	cookieVal := strings.Split(strings.Split(cookie, ";")[0], "=")[1]

	// Dashboard menampilkan order + paket.
	req = httptest.NewRequest("GET", "/admin", nil)
	req.AddCookie(&http.Cookie{Name: "vrynet_admin", Value: cookieVal})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "VRY-20261201-ADM1") {
		t.Fatal("dashboard harus menampilkan order")
	}
	if !strings.Contains(rec.Body.String(), "Muse Spark 1.3 Contributor") {
		t.Fatal("dashboard harus menampilkan nama paket")
	}
	if strings.Contains(rec.Body.String(), "sk-live-test-key-abc123") {
		t.Fatal("dashboard tidak boleh menampilkan key di tabel")
	}

	// Lihat key via API admin.
	req = httptest.NewRequest("POST", "/admin/orders/VRY-20261201-ADM1/key", nil)
	req.AddCookie(&http.Cookie{Name: "vrynet_admin", Value: cookieVal})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out["ok"] != true || out["key"] != "sk-live-test-key-abc123" {
		t.Fatalf("admin lihat key harus mengembalikan key, dapat %v", out)
	}
}

func adminCookie(t *testing.T, router http.Handler) string {
	t.Helper()
	form := url.Values{"password": {"admin-secret"}}
	req := httptest.NewRequest("POST", "/admin/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != 303 {
		t.Fatalf("login admin harus 303, dapat %d", rec.Code)
	}
	cookie := rec.Header().Get("Set-Cookie")
	return strings.Split(strings.Split(cookie, ";")[0], "=")[1]
}

func TestAdminPackageCreateToggle(t *testing.T) {
	app, store := testApp(t, "sandbox")
	router := buildRouter(app)
	cookie := adminCookie(t, router)
	withCookie := func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: "vrynet_admin", Value: cookie})
	}

	// Buat paket baru.
	form := url.Values{
		"slug": {"llama-4-maverick"}, "name": {"Llama 4 Maverick"}, "provider": {"Meta"},
		"model": {"meta/llama-4-maverick"}, "description": {"Model test."},
		"budget_usd": {"5"}, "price_idr": {"15000"}, "rpm_limit": {"60"},
		"tpm_limit": {"100000"}, "pool_limit_usd": {"50"},
	}
	req := httptest.NewRequest("POST", "/admin/packages", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	withCookie(req)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != 303 {
		t.Fatalf("tambah paket harus redirect 303, dapat %d: %s", rec.Code, truncate(rec.Body.String(), 200))
	}
	pkgs, _ := store.ListPackages(context.Background(), false)
	if len(pkgs) != 2 {
		t.Fatalf("harus ada 2 paket, ada %d", len(pkgs))
	}
	var baru *Package
	for _, p := range pkgs {
		if p.Slug == "llama-4-maverick" {
			baru = p
		}
	}
	if baru == nil || !baru.Active || baru.BudgetUSD != 5 || baru.PriceIDR != 15000 {
		t.Fatalf("paket baru salah: %+v", baru)
	}

	// Paket baru tampil di katalog home.
	req = httptest.NewRequest("GET", "/", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "Llama 4 Maverick") || !strings.Contains(rec.Body.String(), "Rp15.000") {
		t.Fatal("katalog home harus menampilkan paket baru")
	}

	// Slug duplikat ditolak.
	req = httptest.NewRequest("POST", "/admin/packages", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	withCookie(req)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != 303 {
		t.Fatalf("slug duplikat harus redirect 303 ke /admin?err=..., dapat %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("slug duplikat harus redirect dengan err, dapat %q", rec.Header().Get("Location"))
	}

	// Nonaktifkan -> hilang dari katalog, tetap ada di admin.
	req = httptest.NewRequest("POST", fmt.Sprintf("/admin/packages/%d/toggle", baru.ID), nil)
	withCookie(req)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out["ok"] != true || out["active"] != false {
		t.Fatalf("toggle harus ok=false->active=false, dapat %v", out)
	}
	req = httptest.NewRequest("GET", "/", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "Llama 4 Maverick") {
		t.Fatal("paket nonaktif tidak boleh tampil di katalog")
	}
	req = httptest.NewRequest("GET", "/admin", nil)
	withCookie(req)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "Llama 4 Maverick") {
		t.Fatal("paket nonaktif harus tetap tampil di admin")
	}
	// Beli paket nonaktif ditolak.
	form2 := url.Values{"email": {"budi@example.com"}, "package": {"llama-4-maverick"}}
	req = httptest.NewRequest("POST", "/beli", strings.NewReader(form2.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "Paket tidak ditemukan") {
		t.Fatal("beli paket nonaktif harus ditolak")
	}
}

// ---------- akun pengguna ----------

// llmUserState: status stub LiteLLM untuk test akun/dashboard.
type llmUserState struct {
	mu       sync.Mutex
	deleted  bool
	delCalls int
}

func stubLiteLLMUser(t *testing.T, st *llmUserState) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/key/info":
			st.mu.Lock()
			deleted := st.deleted
			st.mu.Unlock()
			if deleted || r.Header.Get("Authorization") != "Bearer sk-live-test-key-abc123" {
				w.WriteHeader(401)
				_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"key_alias": "vrynet-VRY-20261202-TEST", "spend": 1.25, "max_budget": 3.0,
				"models": []string{"meta/muse-spark-1.3-contributor"},
			})
		case "/key/delete":
			st.mu.Lock()
			st.deleted = true
			st.delCalls++
			st.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"deleted_keys": []string{"sk-live-test-key-abc123"}})
		case "/spend/logs":
			if r.Header.Get("Authorization") != "Bearer sk-test-master" {
				w.WriteHeader(401)
				_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"startTime": "2026-12-02", "spend": 0.75, "models": map[string]any{"meta/muse-spark-1.3-contributor": 0.75}},
				{"startTime": "2026-12-01", "spend": 0.5, "models": map[string]any{"meta/muse-spark-1.3-contributor": 0.5}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
}

func getCSRF(t *testing.T, app *App, path string) (string, []*http.Cookie) {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	rec := httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("GET %s status %d", path, rec.Code)
	}
	var csrf string
	for _, c := range rec.Result().Cookies() {
		if c.Name == "vrynet_csrf" {
			csrf = c.Value
		}
	}
	if csrf == "" {
		t.Fatal("tidak ada cookie csrf")
	}
	return csrf, rec.Result().Cookies()
}

func postForm(t *testing.T, app *App, path string, form url.Values, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	return rec
}

func loginUser(t *testing.T, app *App, email, password string) []*http.Cookie {
	t.Helper()
	csrf, cookies := getCSRF(t, app, "/masuk")
	form := url.Values{"email": {email}, "password": {password}, "csrf": {csrf}}
	rec := postForm(t, app, "/masuk", form, cookies)
	if rec.Code != 303 {
		t.Fatalf("login harus 303, dapat %d: %s", rec.Code, truncate(rec.Body.String(), 300))
	}
	out := append([]*http.Cookie{}, cookies...)
	return append(out, rec.Result().Cookies()...)
}

func seedPaidOrder(t *testing.T, store *memStore, email string) string {
	t.Helper()
	ctx := context.Background()
	o := &Order{OrderID: "VRY-20261202-TEST", Email: email, AmountIDR: 10000, PackageID: 1}
	if err := store.CreateOrder(ctx, o); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.MarkPaid(ctx, o.OrderID, "pay-1"); err != nil {
		t.Fatal(err)
	}
	enc, err := encryptKey(testEncKey(t), []byte("sk-live-test-key-abc123"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.StoreKey(ctx, o.OrderID, "vrynet-"+o.OrderID, "key-id-1", enc); err != nil {
		t.Fatal(err)
	}
	return o.OrderID
}

func TestRegisterLogin(t *testing.T) {
	app, _ := testApp(t, "sandbox")
	// GET /daftar render + cookie csrf.
	csrf, cookies := getCSRF(t, app, "/daftar")
	// Tanpa csrf ditolak.
	form := url.Values{"email": {"budi@example.com"}, "password": {"rahasia123"}}
	if rec := postForm(t, app, "/daftar", form, cookies); rec.Code == 303 {
		t.Fatal("daftar tanpa csrf harus ditolak")
	}
	// Password pendek ditolak.
	form = url.Values{"email": {"budi@example.com"}, "password": {"pendek"}, "csrf": {csrf}}
	if rec := postForm(t, app, "/daftar", form, cookies); !strings.Contains(rec.Body.String(), "minimal 8 karakter") {
		t.Fatalf("password pendek harus ditolak, dapat %d", rec.Code)
	}
	// Daftar berhasil -> 303 + cookie sesi.
	form = url.Values{"email": {"budi@example.com"}, "password": {"rahasia123"}, "csrf": {csrf}}
	rec := postForm(t, app, "/daftar", form, cookies)
	if rec.Code != 303 || rec.Header().Get("Location") != "/dashboard" {
		t.Fatalf("daftar harus redirect /dashboard, dapat %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
	hasSession := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == "vrynet_user" && c.Value != "" {
			hasSession = true
		}
	}
	if !hasSession {
		t.Fatal("daftar harus menyetel cookie sesi")
	}
	// Email sama daftar lagi -> ditolak.
	csrf2, cookies2 := getCSRF(t, app, "/daftar")
	form = url.Values{"email": {"budi@example.com"}, "password": {"rahasia123"}, "csrf": {csrf2}}
	if rec := postForm(t, app, "/daftar", form, cookies2); !strings.Contains(rec.Body.String(), "sudah terdaftar") {
		t.Fatalf("email ganda harus ditolak, dapat %d", rec.Code)
	}
	// Login password salah -> error generik, jangan bocorkan status email.
	csrf3, cookies3 := getCSRF(t, app, "/masuk")
	form = url.Values{"email": {"budi@example.com"}, "password": {"salah1234"}, "csrf": {csrf3}}
	rec = postForm(t, app, "/masuk", form, cookies3)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Email atau password salah") {
		t.Fatalf("login salah harus error generik 200, dapat %d", rec.Code)
	}
	// Login email tidak terdaftar -> error generik yang sama.
	form = url.Values{"email": {"tidakada@example.com"}, "password": {"salah1234"}, "csrf": {csrf3}}
	rec = postForm(t, app, "/masuk", form, cookies3)
	if !strings.Contains(rec.Body.String(), "Email atau password salah") {
		t.Fatal("login email tidak terdaftar harus error generik yang sama")
	}
	// Login benar -> 303.
	cookies = loginUser(t, app, "budi@example.com", "rahasia123")
	// Dashboard dengan sesi -> 200, tampil email.
	req := httptest.NewRequest("GET", "/dashboard", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "budi@example.com") {
		t.Fatalf("dashboard login harus 200 + email, dapat %d", rec.Code)
	}
	// Logout -> kembali ke / dan sesi hilang.
	csrf4, _ := getCSRF(t, app, "/")
	form = url.Values{"csrf": {csrf4}}
	rec = postForm(t, app, "/keluar", form, cookies)
	if rec.Code != 303 || rec.Header().Get("Location") != "/" {
		t.Fatalf("logout harus redirect /, dapat %d", rec.Code)
	}
}

func TestDashboardRequiresLogin(t *testing.T) {
	app, _ := testApp(t, "sandbox")
	req := httptest.NewRequest("GET", "/dashboard", nil)
	rec := httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	if rec.Code != 303 || !strings.HasPrefix(rec.Header().Get("Location"), "/masuk") {
		t.Fatalf("dashboard tanpa login harus redirect /masuk, dapat %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestDashboardShowsKey(t *testing.T) {
	app, store := testApp(t, "sandbox")
	st := &llmUserState{}
	ll := stubLiteLLMUser(t, st)
	defer ll.Close()
	app.litellm = newLiteLLMClient(ll.URL, "sk-test-master")
	seedPaidOrder(t, store, "budi@example.com")
	// Daftar + login, lalu buka dashboard.
	csrf, cookies := getCSRF(t, app, "/daftar")
	form := url.Values{"email": {"budi@example.com"}, "password": {"rahasia123"}, "csrf": {csrf}}
	if rec := postForm(t, app, "/daftar", form, cookies); rec.Code != 303 {
		t.Fatalf("daftar harus 303, dapat %d", rec.Code)
	}
	cookies = loginUser(t, app, "budi@example.com", "rahasia123")
	req := httptest.NewRequest("GET", "/dashboard", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("dashboard status %d", rec.Code)
	}
	body := rec.Body.String()
	// Key tampil MASKED, nilai penuh tidak boleh bocor.
	if !strings.Contains(body, "sk-live...c123") {
		t.Fatal("dashboard harus menampilkan key ter-masking")
	}
	if strings.Contains(body, "sk-live-test-key-abc123") {
		t.Fatal("dashboard TIDAK BOLEH membocorkan nilai key penuh")
	}
	// Spend dari stub /key/info: 1.25 terpakai, sisa 1.75, status Aktif.
	for _, want := range []string{"Aktif", "1.75", "1.25", "Muse Spark 1.3 Contributor", "0.5000", "VRY-20261202-TEST"} {
		if !strings.Contains(body, want) {
			t.Fatalf("dashboard tidak mengandung %q", want)
		}
	}
	// Reveal: POST tampilkan key penuh (login + milik sendiri).
	// Ambil csrf dari cookie yang sudah ada (cookie csrf sama).
	var csrfVal string
	for _, c := range cookies {
		if c.Name == "vrynet_csrf" {
			csrfVal = c.Value
		}
	}
	form = url.Values{"csrf": {csrfVal}}
	rec = postForm(t, app, "/dashboard/key/VRY-20261202-TEST/reveal", form, cookies)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "sk-live-test-key-abc123") {
		t.Fatalf("reveal harus menampilkan key penuh, dapat %d", rec.Code)
	}
}

func TestDashboardRevokeKey(t *testing.T) {
	app, store := testApp(t, "sandbox")
	st := &llmUserState{}
	ll := stubLiteLLMUser(t, st)
	defer ll.Close()
	app.litellm = newLiteLLMClient(ll.URL, "sk-test-master")
	seedPaidOrder(t, store, "budi@example.com")
	csrf, cookies := getCSRF(t, app, "/daftar")
	form := url.Values{"email": {"budi@example.com"}, "password": {"rahasia123"}, "csrf": {csrf}}
	if rec := postForm(t, app, "/daftar", form, cookies); rec.Code != 303 {
		t.Fatalf("daftar harus 303, dapat %d", rec.Code)
	}
	cookies = loginUser(t, app, "budi@example.com", "rahasia123")
	var csrfVal string
	for _, c := range cookies {
		if c.Name == "vrynet_csrf" {
			csrfVal = c.Value
		}
	}
	form = url.Values{"csrf": {csrfVal}}
	rec := postForm(t, app, "/dashboard/key/VRY-20261202-TEST/revoke", form, cookies)
	if rec.Code != 303 {
		t.Fatalf("revoke harus redirect 303, dapat %d: %s", rec.Code, truncate(rec.Body.String(), 200))
	}
	if st.delCalls != 1 {
		t.Fatalf("LiteLLM /key/delete harus dipanggil 1x, dipanggil %d", st.delCalls)
	}
	// Setelah revoke, dashboard menampilkan status Dicabut.
	req := httptest.NewRequest("GET", "/dashboard", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	buildRouter(app).ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "Dicabut") {
		t.Fatal("key yang dicabut harus tampil sebagai Dicabut")
	}
	// Revoke order milik orang lain ditolak (tidak memanggil delete lagi).
	csrf2, cookies2 := getCSRF(t, app, "/daftar")
	form = url.Values{"email": {"ani@example.com"}, "password": {"rahasia123"}, "csrf": {csrf2}}
	if rec := postForm(t, app, "/daftar", form, cookies2); rec.Code != 303 {
		t.Fatalf("daftar kedua harus 303, dapat %d", rec.Code)
	}
	cookies2 = loginUser(t, app, "ani@example.com", "rahasia123")
	var csrfVal2 string
	for _, c := range cookies2 {
		if c.Name == "vrynet_csrf" {
			csrfVal2 = c.Value
		}
	}
	form = url.Values{"csrf": {csrfVal2}}
	rec = postForm(t, app, "/dashboard/key/VRY-20261202-TEST/revoke", form, cookies2)
	if rec.Code != 303 || st.delCalls != 1 {
		t.Fatalf("revoke milik orang lain harus ditolak tanpa delete, delCalls=%d", st.delCalls)
	}
}
