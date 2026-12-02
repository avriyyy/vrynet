package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// handleHome: katalog model (daftar paket aktif).
func (a *App) handleHome(w http.ResponseWriter, r *http.Request) {
	pkgs, err := a.activePackages(r.Context())
	data := map[string]any{
		"Title":    "Vrynet - Kredit AI",
		"Error":    r.URL.Query().Get("err"),
		"Packages": pkgs,
	}
	if err != nil {
		data["StockUnknown"] = true
	}
	if len(pkgs) > 0 {
		data["Example"] = pkgs[0]
	}
	a.renderPage(w, r, "home", data)
}

// handleBuy: buat order untuk paket yang dipilih lalu arahkan ke halaman bayar SumoPod.
func (a *App) handleBuy(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		a.renderPage(w, r, "error", map[string]any{
			"Title": "Gagal", "Message": "Form tidak bisa dibaca. Coba lagi.",
		})
		return
	}
	email := strings.TrimSpace(strings.ToLower(r.FormValue("email")))
	slug := strings.TrimSpace(r.FormValue("package"))
	homeErr := func(msg string) {
		pkgs, _ := a.activePackages(r.Context())
		data := map[string]any{
			"Title": "Vrynet - Kredit AI", "Error": msg, "Email": email, "Packages": pkgs,
		}
		if len(pkgs) > 0 {
			data["Example"] = pkgs[0]
		}
		a.renderPage(w, r, "home", data)
	}
	if !validEmail(email) {
		homeErr("Masukkan alamat email yang valid.")
		return
	}
	pkg, err := a.store.GetPackageBySlug(r.Context(), slug)
	if err != nil || pkg == nil || !pkg.Active {
		homeErr("Paket tidak ditemukan atau sudah tidak aktif.")
		return
	}
	// Guard: pembayaran belum aktif (API key kosong / masih placeholder).
	if !a.cfg.PaymentsEnabled() {
		homeErr("Pembayaran belum aktif. Coba lagi nanti.")
		return
	}
	ctx := r.Context()
	// Mode live: stok pool membatasi per paket. Mode sandbox: order test tidak makan pool.
	if a.cfg.IsLive() {
		sold, err := a.store.CountSoldByPackage(ctx, pkg.ID)
		if err != nil {
			a.renderPage(w, r, "error", map[string]any{
				"Title": "Gagal", "Message": "Tidak bisa memeriksa stok. Coba lagi sebentar lagi.",
			})
			return
		}
		if sold >= pkg.PoolTotal() {
			homeErr("Maaf, stok paket " + pkg.Name + " sudah habis.")
			return
		}
	}
	orderID := a.newOrderID()
	o := &Order{OrderID: orderID, Email: email, AmountIDR: pkg.PriceIDR, PackageID: pkg.ID}
	if err := a.store.CreateOrder(ctx, o); err != nil {
		// Kemungkinan kecil tabrakan order_id: coba sekali lagi.
		orderID = a.newOrderID()
		o.OrderID = orderID
		if err := a.store.CreateOrder(ctx, o); err != nil {
			log.Printf("create order gagal: %v", err)
			a.renderPage(w, r, "error", map[string]any{
				"Title": "Gagal", "Message": "Tidak bisa membuat order. Coba lagi sebentar lagi.",
			})
			return
		}
	}
	successURL := a.cfg.BaseURL + "/sukses?order=" + orderID
	cancelURL := a.cfg.BaseURL + "/batal?order=" + orderID
	desc := fmt.Sprintf("Vrynet - %s $%g", pkg.Name, pkg.BudgetUSD)
	p, err := a.sumopod.CreatePayment(ctx, orderID, pkg.PriceIDR, desc, successURL, cancelURL)
	if err != nil {
		_ = a.store.MarkFailed(ctx, orderID)
		log.Printf("create payment %s gagal: %v", orderID, err)
		a.renderPage(w, r, "error", map[string]any{
			"Title": "Gagal", "Message": "Tidak bisa membuat pembayaran: " + err.Error() + " Coba lagi sebentar lagi.",
		})
		return
	}
	if p.PaymentID != "" {
		_ = a.store.SetPaymentID(ctx, orderID, p.PaymentID)
	}
	if p.PaymentLinkURL != "" {
		http.Redirect(w, r, p.PaymentLinkURL, http.StatusSeeOther)
		return
	}
	// SumoPod hanya mengembalikan kode bayar: tampilkan halamannya.
	a.renderPage(w, r, "paycode", map[string]any{
		"Title":       "Bayar dengan QRIS",
		"OrderID":     orderID,
		"PaymentCode": p.PaymentCode,
		"QRCodeURL":   p.QRCodeURL,
		"Email":       email,
		"AmountIDR":   pkg.PriceIDR,
	})
}

// handleCancel: pembeli batal dari halaman bayar SumoPod.
func (a *App) handleCancel(w http.ResponseWriter, r *http.Request) {
	orderID := strings.TrimSpace(r.URL.Query().Get("order"))
	if orderID != "" {
		_ = a.store.MarkFailed(r.Context(), orderID)
	}
	a.renderPage(w, r, "cancelled", map[string]any{
		"Title":   "Pembayaran dibatalkan",
		"OrderID": orderID,
	})
}

type successView struct {
	Order      *Order
	ShowKey    bool
	Key        string
	IsTest     bool
	NeedEmail  bool
	EmailError string
	Expired    bool
}

// handleSuccess: GET menampilkan status order; POST (email) untuk tampil ulang key.
func (a *App) handleSuccess(w http.ResponseWriter, r *http.Request) {
	orderID := strings.TrimSpace(r.URL.Query().Get("order"))
	if orderID == "" {
		a.renderPage(w, r, "error", map[string]any{
			"Title": "Order tidak ditemukan", "Message": "Tidak ada nomor order di tautan ini.",
		})
		return
	}
	o, err := a.store.GetOrder(r.Context(), orderID)
	if err != nil {
		a.renderPage(w, r, "error", map[string]any{
			"Title": "Order tidak ditemukan", "Message": "Nomor order " + orderID + " tidak ditemukan.",
		})
		return
	}
	view := &successView{Order: o}
	switch o.Status {
	case "pending":
		a.renderPage(w, r, "success", map[string]any{
			"Title": "Menunggu pembayaran", "Order": o, "State": "pending",
		})
		return
	case "failed":
		a.renderPage(w, r, "success", map[string]any{
			"Title": "Pembayaran gagal", "Order": o, "State": "failed",
		})
		return
	}
	// paid / test_paid
	isTest := o.Status == "test_paid"
	view.IsTest = isTest
	if o.PaidAt != nil && time.Since(*o.PaidAt) > 24*time.Hour {
		view.Expired = true
		a.renderPage(w, r, "success", map[string]any{
			"Title": "Masa tampil key habis", "Order": o, "State": "expired", "IsTest": isTest,
		})
		return
	}
	show := false
	if o.KeyViewedAt == nil {
		// Tampilan pertama: langsung tampilkan.
		show = true
	} else if r.Method == http.MethodPost {
		_ = r.ParseForm()
		email := strings.TrimSpace(strings.ToLower(r.FormValue("email")))
		if email != "" && email == strings.ToLower(o.Email) {
			show = true
		} else {
			view.NeedEmail = true
			view.EmailError = "Email tidak cocok dengan email pembeli order ini."
		}
	} else {
		view.NeedEmail = true
	}
	if show {
		var key string
		if isTest {
			key = o.TestKey
		} else {
			key, err = a.decryptOrderKey(r.Context(), o.OrderID)
			if err != nil {
				log.Printf("dekripsi key %s gagal: %v", o.OrderID, err)
				a.renderPage(w, r, "success", map[string]any{
					"Title": "Key belum tersedia", "Order": o, "State": "key_pending", "IsTest": isTest,
				})
				return
			}
		}
		_ = a.store.MarkKeyViewed(r.Context(), o.OrderID)
		view.ShowKey = true
		view.Key = key
	}
	data := map[string]any{
		"Title":      "Order " + o.OrderID,
		"Order":      o,
		"State":      "done",
		"IsTest":     isTest,
		"ShowKey":    view.ShowKey,
		"Key":        view.Key,
		"NeedEmail":  view.NeedEmail,
		"EmailError": view.EmailError,
	}
	if o.PackageID != 0 {
		if pkg, err := a.store.GetPackage(r.Context(), o.PackageID); err == nil {
			data["Package"] = pkg
		}
	}
	a.renderPage(w, r, "success", data)
}

// handleOrderAPI: status order untuk polling halaman sukses. Tanpa key/email.
func (a *App) handleOrderAPI(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	o, err := a.store.GetOrder(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "order tidak ditemukan"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"order_id":      o.OrderID,
		"status":        o.Status,
		"test":          o.Status == "test_paid",
		"has_key":       o.HasKey || o.TestKey != "",
		"package_slug":  o.PackageSlug,
		"package_name":  o.PackageName,
		"package_model": o.PackageModel,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// handleCheckPage: halaman cek key.
func (a *App) handleCheckPage(w http.ResponseWriter, r *http.Request) {
	a.renderPage(w, r, "check", map[string]any{"Title": "Cek Key - Vrynet"})
}

// handleKeyInfo: POST {key} -> info budget dari LiteLLM /key/info.
func (a *App) handleKeyInfo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key string `json:"key"`
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.Key) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Tempel dulu API key-nya."})
		return
	}
	info, err := a.litellm.KeyInfoFor(r.Context(), strings.TrimSpace(req.Key))
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	remaining := info.MaxBudget - info.Spend
	if remaining < 0 {
		remaining = 0
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"alias":      info.Alias,
		"spend":      info.Spend,
		"max_budget": info.MaxBudget,
		"remaining":  remaining,
		"models":     info.Models,
		"expires":    info.Expires,
	})
}

// handleWebhook: webhook SumoPod. Verifikasi signature/token, lalu proses
// payment.completed secara idempotent.
//   - mode live: tandai paid -> mint key LiteLLM ASLI (cek pool dulu).
//   - mode sandbox: tandai test_paid + key contoh palsu. TIDAK PERNAH mint key asli.
func (a *App) handleWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	verified := false
	if a.cfg.VerifyMethod == "token" {
		verified = verifyWebhookToken(a.cfg.WebhookToken, r.Header.Get("x-webhook-token"))
	} else {
		verified = verifySvixSignature(a.cfg.WebhookSecret,
			r.Header.Get("svix-id"), r.Header.Get("svix-timestamp"),
			r.Header.Get("svix-signature"), body)
	}
	if !verified {
		log.Printf("webhook ditolak: verifikasi gagal (method=%s)", a.cfg.VerifyMethod)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var payload struct {
		EventType string `json:"event_type"`
		Type      string `json:"type"`
		Data      struct {
			OrderID   string `json:"order_id"`
			PaymentID string `json:"payment_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	event := payload.EventType
	if event == "" {
		event = payload.Type
	}
	switch event {
	case "payment.completed":
		// lanjut di bawah
	case "payment.failed", "payment.cancelled":
		if payload.Data.OrderID != "" {
			_ = a.store.MarkFailed(r.Context(), payload.Data.OrderID)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ignored": false})
		return
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ignored": true})
		return
	}
	orderID := strings.TrimSpace(payload.Data.OrderID)
	paymentID := strings.TrimSpace(payload.Data.PaymentID)
	if orderID == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ignored": true})
		return
	}
	ctx := r.Context()
	if !a.cfg.IsLive() {
		// SANDBOX: simulasi saja. Jangan mint key asli, jangan makan pool.
		testKey := fakeTestKey(orderID)
		claimed, _, err := a.store.MarkTestPaid(ctx, orderID, paymentID, testKey)
		if err != nil {
			log.Printf("webhook sandbox %s gagal: %v", orderID, err)
			http.Error(w, "error", http.StatusInternalServerError)
			return
		}
		if claimed {
			log.Printf("webhook sandbox: order %s ditandai test_paid (tanpa key asli)", orderID)
		} else {
			log.Printf("webhook sandbox: order %s sudah diproses sebelumnya", orderID)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	// LIVE: conditional update pending -> paid (idempotency), lalu mint key.
	claimed, _, err := a.store.MarkPaid(ctx, orderID, paymentID)
	if err != nil {
		log.Printf("webhook live %s gagal: %v", orderID, err)
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	if !claimed {
		log.Printf("webhook live: order %s sudah diproses sebelumnya", orderID)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if err := a.mintRealKey(ctx, orderID); err != nil {
		// Order tetap paid; key bisa dimint ulang dari /admin.
		log.Printf("mint key untuk %s gagal (order tetap paid, bisa retry dari admin): %v", orderID, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

var _ = fmt.Sprintf
