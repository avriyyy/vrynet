package main

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

// Akun pengguna: daftar/masuk dengan email + password, dashboard memantau
// key dan pemakaian. Order/key dikaitkan BERDASARKAN EMAIL, jadi pembelian
// tanpa login tetap muncul di dashboard setelah daftar/masuk dengan email
// yang sama. Nilai key tidak pernah di-log; tampil penuh hanya setelah
// login + POST reveal.

func (a *App) handleRegisterPage(w http.ResponseWriter, r *http.Request) {
	if a.currentUser(r) != nil {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		return
	}
	a.renderPage(w, r, "register", map[string]any{"Title": "Daftar - Vrynet"})
}

func (a *App) handleRegister(w http.ResponseWriter, r *http.Request) {
	if a.currentUser(r) != nil {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		return
	}
	if !a.validCSRF(r) {
		a.renderPage(w, r, "register", map[string]any{
			"Title": "Daftar - Vrynet", "Error": "Sesi form kedaluwarsa. Muat ulang halaman lalu coba lagi.",
		})
		return
	}
	email := strings.TrimSpace(strings.ToLower(r.FormValue("email")))
	password := r.FormValue("password")
	renderErr := func(msg string) {
		a.renderPage(w, r, "register", map[string]any{
			"Title": "Daftar - Vrynet", "Error": msg, "Email": email,
		})
	}
	if !validEmail(email) {
		renderErr("Masukkan alamat email yang valid.")
		return
	}
	if !validPassword(password) {
		renderErr("Password minimal 8 karakter.")
		return
	}
	hash, err := hashPassword(password)
	if err != nil {
		log.Printf("hash password gagal: %v", err)
		renderErr("Tidak bisa membuat akun. Coba lagi sebentar lagi.")
		return
	}
	u, err := a.store.CreateUser(r.Context(), email, hash)
	if err != nil {
		if errors.Is(err, ErrEmailTaken) {
			renderErr("Email sudah terdaftar. Coba masuk.")
			return
		}
		log.Printf("create user gagal: %v", err)
		renderErr("Tidak bisa membuat akun. Coba lagi sebentar lagi.")
		return
	}
	a.setUserCookie(w, u.Email)
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

func (a *App) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if a.currentUser(r) != nil {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		return
	}
	a.renderPage(w, r, "login", map[string]any{"Title": "Masuk - Vrynet", "Next": r.URL.Query().Get("next")})
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	if a.currentUser(r) != nil {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		return
	}
	if !a.validCSRF(r) {
		a.renderPage(w, r, "login", map[string]any{
			"Title": "Masuk - Vrynet", "Error": "Sesi form kedaluwarsa. Muat ulang halaman lalu coba lagi.",
		})
		return
	}
	email := strings.TrimSpace(strings.ToLower(r.FormValue("email")))
	password := r.FormValue("password")
	// Error generik: jangan bocorkan apakah email terdaftar atau tidak.
	renderErr := func() {
		a.renderPage(w, r, "login", map[string]any{
			"Title": "Masuk - Vrynet", "Error": "Email atau password salah.", "Email": email,
		})
	}
	u, err := a.store.GetUserByEmail(r.Context(), email)
	if err != nil || !checkPassword(u.PasswordHash, password) {
		renderErr()
		return
	}
	a.setUserCookie(w, u.Email)
	next := r.URL.Query().Get("next")
	if next == "" {
		next = r.FormValue("next")
	}
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		next = "/dashboard"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !a.validCSRF(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	a.clearUserCookie(w)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// ---------- dashboard ----------

type dashboardKeyView struct {
	Order       *Order
	Masked      string
	Spend       float64
	MaxBudget   float64
	Remaining   float64
	HasSpend    bool   // spend diketahui dari LiteLLM
	Status      string // Aktif | Habis | Dicabut | Key contoh | Tidak bisa dibaca
	IsTest      bool
	SpendDays   []SpendDay
	Revealed    bool
	FullKey     string
}

type dashboardView struct {
	User           *User
	Keys           []*dashboardKeyView
	Orders         []*Order
	TotalRemaining float64
	TotalSpent     float64
	ActiveKeys     int
	Error          string
}

// buildDashboardView merakit data dashboard untuk user. revealOrderID:
// order yang key-nya diminta tampil penuh (sudah lolos login + kepemilikan).
func (a *App) buildDashboardView(r *http.Request, u *User, revealOrderID string) *dashboardView {
	view := &dashboardView{User: u}
	orders, err := a.store.ListOrdersByEmail(r.Context(), u.Email, 50)
	if err != nil {
		log.Printf("dashboard %s: list order gagal: %v", u.Email, err)
		view.Error = "Tidak bisa memuat riwayat order. Coba lagi sebentar lagi."
		return view
	}
	view.Orders = orders
	for _, o := range orders {
		if o.Status != "paid" && o.Status != "test_paid" {
			continue
		}
		kv := &dashboardKeyView{Order: o}
		if o.Status == "test_paid" {
			kv.IsTest = true
			kv.Status = "Key contoh"
			kv.Masked = maskKey(o.TestKey)
			if o.PackageID != 0 {
				if pkg, err := a.store.GetPackage(r.Context(), o.PackageID); err == nil {
					kv.MaxBudget = pkg.BudgetUSD
				}
			}
			if o.OrderID == revealOrderID {
				kv.Revealed = true
				kv.FullKey = o.TestKey
			}
			view.Keys = append(view.Keys, kv)
			continue
		}
		// paid: key asli terenkripsi -> dekripsi -> /key/info.
		if !o.HasKey {
			kv.Status = "Tidak bisa dibaca"
			view.Keys = append(view.Keys, kv)
			continue
		}
		key, err := a.decryptOrderKey(r.Context(), o.OrderID)
		if err != nil {
			kv.Status = "Tidak bisa dibaca"
			view.Keys = append(view.Keys, kv)
			continue
		}
		kv.Masked = maskKey(key)
		if o.OrderID == revealOrderID {
			kv.Revealed = true
			kv.FullKey = key
		}
		info, err := a.litellm.KeyInfoFor(r.Context(), key)
		if err != nil {
			// Key dihapus di LiteLLM (revoke) atau tidak valid.
			kv.Status = "Dicabut"
			view.Keys = append(view.Keys, kv)
			continue
		}
		kv.HasSpend = true
		kv.Spend = info.Spend
		kv.MaxBudget = info.MaxBudget
		kv.Remaining = info.MaxBudget - info.Spend
		if kv.Remaining < 0 {
			kv.Remaining = 0
		}
		if kv.Remaining > 0 {
			kv.Status = "Aktif"
			view.ActiveKeys++
		} else {
			kv.Status = "Habis"
		}
		view.TotalRemaining += kv.Remaining
		view.TotalSpent += kv.Spend
		// Pemakaian harian 7 hari terakhir (best-effort; gagal = kosong).
		if days, err := a.litellm.SpendLogsFor(r.Context(), key, 7); err == nil {
			kv.SpendDays = days
		}
		view.Keys = append(view.Keys, kv)
	}
	return view
}

func (a *App) handleDashboard(w http.ResponseWriter, r *http.Request) {
	u := a.currentUser(r)
	if u == nil {
		http.Redirect(w, r, "/masuk?next=/dashboard", http.StatusSeeOther)
		return
	}
	view := a.buildDashboardView(r, u, "")
	data := map[string]any{
		"Title":          "Dashboard - Vrynet",
		"User":           u,
		"Keys":           view.Keys,
		"Orders":         view.Orders,
		"TotalRemaining": view.TotalRemaining,
		"TotalSpent":     view.TotalSpent,
		"ActiveKeys":     view.ActiveKeys,
		"Error":          view.Error,
	}
	a.renderPage(w, r, "dashboard", data)
}

// handleDashboardRevealKey: POST menampilkan satu key penuh (login + milik sendiri).
func (a *App) handleDashboardRevealKey(w http.ResponseWriter, r *http.Request) {
	u := a.currentUser(r)
	if u == nil {
		http.Redirect(w, r, "/masuk?next=/dashboard", http.StatusSeeOther)
		return
	}
	if !a.validCSRF(r) {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		return
	}
	orderID := chi.URLParam(r, "orderID")
	o, err := a.store.GetOrder(r.Context(), orderID)
	if err != nil || o == nil || !strings.EqualFold(o.Email, u.Email) {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		return
	}
	view := a.buildDashboardView(r, u, orderID)
	data := map[string]any{
		"Title":          "Dashboard - Vrynet",
		"User":           u,
		"Keys":           view.Keys,
		"Orders":         view.Orders,
		"TotalRemaining": view.TotalRemaining,
		"TotalSpent":     view.TotalSpent,
		"ActiveKeys":     view.ActiveKeys,
		"Error":          view.Error,
	}
	a.renderPage(w, r, "dashboard", data)
}

// handleDashboardRevokeKey: POST menghapus key di LiteLLM (revoke permanen).
func (a *App) handleDashboardRevokeKey(w http.ResponseWriter, r *http.Request) {
	u := a.currentUser(r)
	if u == nil {
		http.Redirect(w, r, "/masuk?next=/dashboard", http.StatusSeeOther)
		return
	}
	if !a.validCSRF(r) {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		return
	}
	orderID := chi.URLParam(r, "orderID")
	o, err := a.store.GetOrder(r.Context(), orderID)
	if err != nil || o == nil || !strings.EqualFold(o.Email, u.Email) {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		return
	}
	if o.Status != "paid" || !o.HasKey {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		return
	}
	key, err := a.decryptOrderKey(r.Context(), o.OrderID)
	if err != nil {
		log.Printf("revoke %s: dekripsi gagal: %v", o.OrderID, err)
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		return
	}
	if err := a.litellm.DeleteKey(r.Context(), key); err != nil {
		view := a.buildDashboardView(r, u, "")
		view.Error = "Key tidak bisa dihapus. Coba lagi sebentar lagi."
		data := map[string]any{
			"Title":          "Dashboard - Vrynet",
			"User":           u,
			"Keys":           view.Keys,
			"Orders":         view.Orders,
			"TotalRemaining": view.TotalRemaining,
			"TotalSpent":     view.TotalSpent,
			"ActiveKeys":     view.ActiveKeys,
			"Error":          view.Error,
		}
		a.renderPage(w, r, "dashboard", data)
		return
	}
	log.Printf("key dicabut pemiliknya: order %s", o.OrderID)
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}
