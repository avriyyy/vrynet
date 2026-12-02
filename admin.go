package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// adminSessionToken: token sesi stateless = HMAC(secret sesi, "vrynet-admin").
// Ganti ADMIN_PASSWORD membuat semua sesi lama batal.
func adminSessionToken(cfg *Config, password string) string {
	mac := hmac.New(sha256.New, cfg.AdminSessionSecret)
	mac.Write([]byte("vrynet-admin:" + password))
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *App) setAdminCookie(w http.ResponseWriter) {
	secure := strings.HasPrefix(a.cfg.BaseURL, "https://")
	http.SetCookie(w, &http.Cookie{
		Name:     "vrynet_admin",
		Value:    adminSessionToken(a.cfg, a.cfg.AdminPassword),
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   7 * 24 * 3600,
	})
}

func (a *App) clearAdminCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     "vrynet_admin",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
}

func (a *App) handleAdmin(w http.ResponseWriter, r *http.Request) {
	if !a.adminAuthed(r) {
		a.renderPage(w, r, "admin_login", map[string]any{"Title": "Login Admin - Vrynet"})
		return
	}
	pkgs, perr := a.store.ListPackages(r.Context(), false)
	orders, lerr := a.store.ListOrders(r.Context(), 100)
	// Agregat lintas paket untuk kartu ringkasan.
	soldTotal, revenue := 0, 0
	soldUSD := 0.0
	for _, p := range pkgs {
		soldTotal += p.Sold
		revenue += p.Sold * p.PriceIDR
		soldUSD += float64(p.Sold) * p.BudgetUSD
	}
	data := map[string]any{
		"Title":    "Admin - Vrynet",
		"Packages": pkgs,
		"Sold":     soldTotal,
		"SoldUSD":  soldUSD,
		"Revenue":  revenue,
		"Orders":   orders,
		"PkgError": errStr(perr),
		"AdminMsg": r.URL.Query().Get("msg"),
		"AdminErr": r.URL.Query().Get("err"),
	}
	if lerr != nil {
		data["ListError"] = lerr.Error()
	}
	a.renderPage(w, r, "admin", data)
}

func errStr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

var slugRe = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// handleAdminCreatePackage: tambah paket baru dari form admin.
func (a *App) handleAdminCreatePackage(w http.ResponseWriter, r *http.Request) {
	if !a.adminAuthed(r) {
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}
	fail := func(msg string) {
		http.Redirect(w, r, "/admin?err="+url.QueryEscape(msg), http.StatusSeeOther)
	}
	if err := r.ParseForm(); err != nil {
		fail("Form tidak bisa dibaca.")
		return
	}
	slug := strings.TrimSpace(strings.ToLower(r.FormValue("slug")))
	name := strings.TrimSpace(r.FormValue("name"))
	provider := strings.TrimSpace(r.FormValue("provider"))
	model := strings.TrimSpace(r.FormValue("model"))
	desc := strings.TrimSpace(r.FormValue("description"))
	budget, _ := strconv.ParseFloat(strings.TrimSpace(r.FormValue("budget_usd")), 64)
	price, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("price_idr")))
	rpm, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("rpm_limit")))
	tpm, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("tpm_limit")))
	pool, _ := strconv.ParseFloat(strings.TrimSpace(r.FormValue("pool_limit_usd")), 64)
	if !slugRe.MatchString(slug) {
		fail("Slug harus huruf kecil/angka/strip, contoh: llama-4-maverick.")
		return
	}
	if name == "" || model == "" {
		fail("Nama dan model wajib diisi.")
		return
	}
	if budget <= 0 || price <= 0 || pool <= 0 {
		fail("Budget, harga, dan pool limit harus lebih dari 0.")
		return
	}
	if rpm <= 0 {
		rpm = 60
	}
	if tpm <= 0 {
		tpm = 100000
	}
	p := &Package{
		Slug: slug, Name: name, Provider: provider, Model: model, Description: desc,
		BudgetUSD: budget, PriceIDR: price, RPMLimit: rpm, TPMLimit: tpm,
		PoolLimitUSD: pool, Active: true,
	}
	if err := a.store.CreatePackage(r.Context(), p); err != nil {
		fail("Gagal menambah paket: " + err.Error())
		return
	}
	log.Printf("paket baru ditambah admin: %s (%s)", p.Slug, p.Model)
	http.Redirect(w, r, "/admin?msg="+url.QueryEscape("Paket "+p.Name+" ditambahkan dan langsung aktif."), http.StatusSeeOther)
}

// handleAdminTogglePackage: aktif/nonaktifkan paket.
func (a *App) handleAdminTogglePackage(w http.ResponseWriter, r *http.Request) {
	if !a.adminAuthed(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "id paket tidak valid"})
		return
	}
	pkg, err := a.store.GetPackage(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "paket tidak ditemukan"})
		return
	}
	if err := a.store.SetPackageActive(r.Context(), id, !pkg.Active); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "active": !pkg.Active})
}

func (a *App) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}
	password := r.FormValue("password")
	if a.cfg.AdminPassword == "" || password == "" || !hmac.Equal([]byte(password), []byte(a.cfg.AdminPassword)) {
		a.renderPage(w, r, "admin_login", map[string]any{
			"Title": "Login Admin - Vrynet",
			"Error": "Password salah.",
		})
		return
	}
	a.setAdminCookie(w)
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

func (a *App) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	a.clearAdminCookie(w)
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

// handleAdminKey: tampilkan key satu order (hanya admin login).
// Key asli didekripsi dari DB; order sandbox menampilkan key contoh TEST.
func (a *App) handleAdminKey(w http.ResponseWriter, r *http.Request) {
	if !a.adminAuthed(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return
	}
	id := chi.URLParam(r, "id")
	o, err := a.store.GetOrder(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "order tidak ditemukan"})
		return
	}
	if o.Status == "test_paid" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "key": o.TestKey, "test": true, "alias": o.LiteLLMKeyAlias,
		})
		return
	}
	if !o.HasKey {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "key belum diterbitkan untuk order ini"})
		return
	}
	key, err := a.decryptOrderKey(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "key": key, "test": false, "alias": o.LiteLLMKeyAlias,
	})
}

// handleAdminMint: mint ulang key asli untuk order paid yang key-nya belum
// terbit (mis. LiteLLM sempat down saat webhook). Hanya mode live.
func (a *App) handleAdminMint(w http.ResponseWriter, r *http.Request) {
	if !a.adminAuthed(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return
	}
	if !a.cfg.IsLive() {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "error": "mode sandbox: key asli tidak dibuat. Ganti ke live dulu.",
		})
		return
	}
	id := chi.URLParam(r, "id")
	if err := a.mintRealKey(r.Context(), id); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

var _ = time.Now
