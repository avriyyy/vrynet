package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

//go:embed templates/*.html
var templatesFS embed.FS

//go:embed static
var staticFS embed.FS

type App struct {
	cfg     *Config
	store   Store
	litellm *LiteLLMClient
	sumopod *SumoPodClient
	pages   map[string]*template.Template // page -> set (layout + halaman itu)
	mintMu  sync.Mutex
	wib     *time.Location
	baseURL string
}

var emailRe = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]{2,}$`)

func validEmail(e string) bool {
	return len(e) <= 254 && emailRe.MatchString(e)
}

const orderAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // tanpa 0/O/1/I

func (a *App) newOrderID() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		// Fallback sangat jarang: pakai waktu.
		return fmt.Sprintf("VRY-%s-%04d", time.Now().In(a.wib).Format("20060102"), time.Now().Nanosecond()%10000)
	}
	out := make([]byte, 4)
	for i, v := range b {
		out[i] = orderAlphabet[int(v)%len(orderAlphabet)]
	}
	return fmt.Sprintf("VRY-%s-%s", time.Now().In(a.wib).Format("20060102"), string(out))
}

// mintRealKey membuat key LiteLLM ASLI untuk order yang sudah paid (live).
// Dijaga mutex proses (satu replica) + cek pool PER PAKET, supaya pool
// paket tidak tembus. TIDAK PERNAH dipanggil dari jalur sandbox.
func (a *App) mintRealKey(ctx context.Context, orderID string) error {
	a.mintMu.Lock()
	defer a.mintMu.Unlock()
	o, err := a.store.GetOrder(ctx, orderID)
	if err != nil {
		return err
	}
	if o.Status != "paid" {
		return fmt.Errorf("order %s belum paid (status %s)", orderID, o.Status)
	}
	if o.HasKey {
		return nil // sudah dimint sebelumnya
	}
	if o.PackageID == 0 {
		return fmt.Errorf("order %s tidak punya paket", orderID)
	}
	pkg, err := a.store.GetPackage(ctx, o.PackageID)
	if err != nil {
		return err
	}
	sold, err := a.store.CountSoldByPackage(ctx, pkg.ID)
	if err != nil {
		return err
	}
	if sold+1 > pkg.PoolTotal() {
		return fmt.Errorf("pool habis: paket %s sudah terjual %d/%d", pkg.Name, sold, pkg.PoolTotal())
	}
	alias := "vrynet-" + o.OrderID
	key, keyID, err := a.litellm.GenerateKey(ctx, pkg, alias, o.Email)
	if err != nil {
		return fmt.Errorf("gagal mint key LiteLLM: %w", err)
	}
	enc, err := encryptKey(a.cfg.KeyEncryptionKey, []byte(key))
	if err != nil {
		return err
	}
	if err := a.store.StoreKey(ctx, o.OrderID, alias, keyID, enc); err != nil {
		return err
	}
	log.Printf("key LiteLLM dimint untuk %s (paket %s, alias %s)", o.OrderID, pkg.Slug, alias)
	return nil
}

func (a *App) decryptOrderKey(ctx context.Context, orderID string) (string, error) {
	enc, err := a.store.GetEncryptedKey(ctx, orderID)
	if err != nil {
		return "", err
	}
	if len(enc) == 0 {
		return "", fmt.Errorf("key belum tersedia untuk order ini")
	}
	plain, err := decryptKey(a.cfg.KeyEncryptionKey, enc)
	if err != nil {
		return "", fmt.Errorf("gagal mendekripsi key")
	}
	return string(plain), nil
}

func (a *App) adminAuthed(r *http.Request) bool {
	if a.cfg.AdminPassword == "" {
		return false
	}
	c, err := r.Cookie("vrynet_admin")
	if err != nil || c.Value == "" {
		return false
	}
	want := adminSessionToken(a.cfg, a.cfg.AdminPassword)
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(want)) == 1
}

func (a *App) renderPage(w http.ResponseWriter, r *http.Request, page string, data map[string]any) {
	tmpl, ok := a.pages[page]
	if !ok {
		http.Error(w, "Halaman tidak ditemukan.", http.StatusInternalServerError)
		return
	}
	if data == nil {
		data = map[string]any{}
	}
	data["Mode"] = a.cfg.PaymentMode
	data["IsLive"] = a.cfg.IsLive()
	data["PaymentsEnabled"] = a.cfg.PaymentsEnabled()
	data["BaseURL"] = a.cfg.BaseURL
	data["LiteLLMURL"] = a.cfg.LiteLLMBaseURL
	if u := a.currentUser(r); u != nil {
		data["CurrentUserEmail"] = u.Email
	}
	data["CSRFToken"] = a.csrfToken(w, r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl.ExecuteTemplate(w, "layout", data); err != nil {
		log.Printf("render %s gagal: %v", page, err)
		http.Error(w, "Terjadi kesalahan.", http.StatusInternalServerError)
	}
}

// activePackages: paket aktif beserta hitungan terjual/sisa per paket.
func (a *App) activePackages(ctx context.Context) ([]*Package, error) {
	return a.store.ListPackages(ctx, true)
}

func main() {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	cfg.LogSafeSummary()

	ctx := context.Background()
	store, err := newPGStore(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer store.Close()

	wib, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		wib = time.FixedZone("WIB", 7*3600)
	}

	app, err := newApp(cfg, store, wib)
	if err != nil {
		log.Fatalf("app: %v", err)
	}

	router := buildRouter(app)

	addr := ":" + cfg.Port
	log.Printf("vrynet mendengarkan di %s", addr)
	if err := http.ListenAndServe(addr, router); err != nil {
		log.Fatalf("server: %v", err)
	}
}

func loadPageTemplates(wib *time.Location) (map[string]*template.Template, error) {
	funcMap := template.FuncMap{
		"formatWIB": func(t time.Time) string {
			return t.In(wib).Format("02 Jan 2006 15:04 WIB")
		},
		"formatIDR": func(n int) string {
			s := fmt.Sprintf("%d", n)
			out := ""
			for i, c := range s {
				if i > 0 && (len(s)-i)%3 == 0 {
					out += "."
				}
				out += string(c)
			}
			return "Rp" + out
		},
		"formatNum": func(n int) string {
			s := fmt.Sprintf("%d", n)
			out := ""
			for i, c := range s {
				if i > 0 && (len(s)-i)%3 == 0 {
					out += "."
				}
				out += string(c)
			}
			return out
		},
		"mul": func(a, b int) int { return a * b },
	}
	pages := []string{"home", "success", "check", "admin_login", "admin", "error", "cancelled", "paycode", "syarat", "privasi", "kontak", "register", "login", "dashboard"}
	pageTmpls := make(map[string]*template.Template, len(pages))
	for _, p := range pages {
		t, err := template.New("").Funcs(funcMap).ParseFS(templatesFS,
			"templates/layout.html", "templates/"+p+".html")
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", p, err)
		}
		pageTmpls[p] = t
	}
	return pageTmpls, nil
}

func newApp(cfg *Config, store Store, wib *time.Location) (*App, error) {
	pages, err := loadPageTemplates(wib)
	if err != nil {
		return nil, err
	}
	return &App{
		cfg:     cfg,
		store:   store,
		litellm: newLiteLLMClient(cfg.LiteLLMBaseURL, cfg.LiteLLMMasterKey),
		sumopod: newSumoPodClient(cfg.SumoPodAPIKey, cfg.SumoPodBaseURL),
		pages:   pages,
		wib:     wib,
		baseURL: cfg.BaseURL,
	}, nil
}

func buildRouter(app *App) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Referrer-Policy", "no-referrer")
			next.ServeHTTP(w, req)
		})
	})

	r.Get("/", app.handleHome)
	r.Post("/beli", app.handleBuy)
	r.Get("/beli", func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "/#beli", http.StatusSeeOther)
	})
	r.Get("/sukses", app.handleSuccess)
	r.Post("/sukses", app.handleSuccess)
	r.Get("/batal", app.handleCancel)
	r.Get("/cek", app.handleCheckPage)
	r.Get("/daftar", app.handleRegisterPage)
	r.Post("/daftar", app.handleRegister)
	r.Get("/masuk", app.handleLoginPage)
	r.Post("/masuk", app.handleLogin)
	r.Post("/keluar", app.handleLogout)
	r.Get("/dashboard", app.handleDashboard)
	r.Post("/dashboard/key/{orderID}/reveal", app.handleDashboardRevealKey)
	r.Post("/dashboard/key/{orderID}/revoke", app.handleDashboardRevokeKey)
	r.Get("/syarat-ketentuan", func(w http.ResponseWriter, req *http.Request) {
		app.renderPage(w, req, "syarat", map[string]any{"Title": "Syarat & Ketentuan - Vrynet"})
	})
	r.Get("/privasi", func(w http.ResponseWriter, req *http.Request) {
		app.renderPage(w, req, "privasi", map[string]any{"Title": "Kebijakan Privasi - Vrynet"})
	})
	r.Get("/kontak", func(w http.ResponseWriter, req *http.Request) {
		app.renderPage(w, req, "kontak", map[string]any{"Title": "Kontak - Vrynet"})
	})
	r.Post("/api/keyinfo", app.handleKeyInfo)
	r.Get("/api/order/{id}", app.handleOrderAPI)
	r.Post("/api/webhooks/sumopod", app.handleWebhook)
	r.Get("/healthz", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok"}`+"\n")
	})
	r.Get("/readyz", func(w http.ResponseWriter, req *http.Request) {
		if err := app.store.Ping(req.Context()); err != nil {
			http.Error(w, "db tidak siap", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ready"}`+"\n")
	})
	r.Get("/robots.txt", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "User-agent: *\nDisallow: /admin\n")
	})
	r.Get("/favicon.ico", func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "/static/logo/favicon.svg", http.StatusSeeOther)
	})
	r.Handle("/static/*", http.FileServer(http.FS(staticFS)))

	r.Get("/admin", app.handleAdmin)
	r.Post("/admin/login", app.handleAdminLogin)
	r.Post("/admin/logout", app.handleAdminLogout)
	r.Post("/admin/orders/{id}/key", app.handleAdminKey)
	r.Post("/admin/orders/{id}/mint", app.handleAdminMint)
	r.Post("/admin/packages", app.handleAdminCreatePackage)
	r.Post("/admin/packages/{id}/toggle", app.handleAdminTogglePackage)

	return r
}
