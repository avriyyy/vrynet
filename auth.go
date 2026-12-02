package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// Auth akun pengguna: email + password (bcrypt), sesi stateless HMAC.
// Sesi: cookie "vrynet_user" = email + "." + HMAC(SessionSecret, "vrynet-user:"+email).
// Kata sandi tidak pernah di-log atau ditampilkan.

const (
	userCookieName  = "vrynet_user"
	csrfCookieName  = "vrynet_csrf"
	userSessionDays = 30
	minPasswordLen  = 8
	maxPasswordLen  = 72 // batas bcrypt
)

func hashPassword(pw string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(h), nil
}

func checkPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

func validPassword(pw string) bool {
	return len(pw) >= minPasswordLen && len(pw) <= maxPasswordLen
}

func userSessionToken(secret []byte, email string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("vrynet-user:" + email))
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *App) setUserCookie(w http.ResponseWriter, email string) {
	secure := strings.HasPrefix(a.cfg.BaseURL, "https://")
	http.SetCookie(w, &http.Cookie{
		Name:     userCookieName,
		Value:    email + "." + userSessionToken(a.cfg.SessionSecret, email),
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   userSessionDays * 24 * 3600,
	})
}

func (a *App) clearUserCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     userCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
}

// currentUser membaca sesi dari cookie dan mengembalikan user-nya.
// Nil kalau tidak login / token tidak valid / user tidak ditemukan.
func (a *App) currentUser(r *http.Request) *User {
	if len(a.cfg.SessionSecret) == 0 {
		return nil
	}
	c, err := r.Cookie(userCookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	// Nilai cookie: email + "." + token. Email bisa mengandung titik,
	// jadi pisahkan di titik TERAKHIR (token hex 64 karakter, tanpa titik).
	i := strings.LastIndex(c.Value, ".")
	if i <= 0 {
		return nil
	}
	email, token := c.Value[:i], c.Value[i+1:]
	want := userSessionToken(a.cfg.SessionSecret, email)
	if subtle.ConstantTimeCompare([]byte(token), []byte(want)) != 1 {
		return nil
	}
	u, err := a.store.GetUserByEmail(r.Context(), email)
	if err != nil {
		return nil
	}
	return u
}

// csrfToken: token double-submit untuk form. Disimpan di cookie HttpOnly
// dan dirender sebagai field tersembunyi; POST membandingkan keduanya.
func (a *App) csrfToken(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(csrfCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	tok := hex.EncodeToString(b)
	secure := strings.HasPrefix(a.cfg.BaseURL, "https://")
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   userSessionDays * 24 * 3600,
	})
	return tok
}

func (a *App) validCSRF(r *http.Request) bool {
	if err := r.ParseForm(); err != nil {
		return false
	}
	c, err := r.Cookie(csrfCookieName)
	if err != nil || c.Value == "" {
		return false
	}
	got := r.FormValue("csrf")
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(c.Value)) == 1
}

// maskKey menyembunyikan nilai key: tampilkan awalan + 4 karakter terakhir.
func maskKey(key string) string {
	if len(key) <= 11 {
		return "sk-...XXXX"
	}
	return key[:7] + "..." + key[len(key)-4:]
}
