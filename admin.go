package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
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
		a.renderPage(w, "admin_login", map[string]any{"Title": "Login Admin - Vrynet"})
		return
	}
	sold, remaining, err := a.stock(r.Context())
	orders, lerr := a.store.ListOrders(r.Context(), 100)
	data := map[string]any{
		"Title":     "Admin - Vrynet",
		"Sold":      sold,
		"Remaining": remaining,
		"Orders":    orders,
	}
	if err != nil {
		data["StockUnknown"] = true
	}
	if lerr != nil {
		data["ListError"] = lerr.Error()
	}
	a.renderPage(w, "admin", data)
}

func (a *App) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}
	password := r.FormValue("password")
	if a.cfg.AdminPassword == "" || password == "" || !hmac.Equal([]byte(password), []byte(a.cfg.AdminPassword)) {
		a.renderPage(w, "admin_login", map[string]any{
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
