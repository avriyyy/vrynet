package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
)

// Config dibaca dari environment. Secret tidak pernah di-print ke log.
type Config struct {
	Port               string
	BaseURL            string
	DatabaseURL        string
	LiteLLMBaseURL     string
	LiteLLMMasterKey   string
	SumoPodAPIKey      string
	SumoPodBaseURL     string
	PaymentMode        string // "sandbox" atau "live"
	WebhookSecret      string
	WebhookToken       string
	VerifyMethod       string // "signature" (default) atau "token"
	AdminPassword      string
	KeyEncryptionKey   []byte // 32 byte, dari KEY_ENCRYPTION_KEY hex
	AdminSessionSecret []byte
	SessionSecret      []byte // 32 byte, dari SESSION_SECRET hex (sesi akun pengguna)
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func loadConfig() (*Config, error) {
	c := &Config{
		Port:             getenv("PORT", "8080"),
		BaseURL:          strings.TrimRight(getenv("BASE_URL", "https://vrynet.apriyudha.my.id"), "/"),
		DatabaseURL:      os.Getenv("DATABASE_URL"),
		LiteLLMBaseURL:   strings.TrimRight(getenv("LITELLM_BASE_URL", "https://litellm.apriyudha.my.id"), "/"),
		LiteLLMMasterKey: os.Getenv("LITELLM_MASTER_KEY"),
		SumoPodAPIKey:    os.Getenv("SUMOPOD_API_KEY"),
		SumoPodBaseURL:   strings.TrimRight(getenv("SUMOPOD_BASE_URL", "https://api-pay-sandbox.sumopod.com"), "/"),
		WebhookSecret:    os.Getenv("SUMOPOD_WEBHOOK_SECRET"),
		WebhookToken:     os.Getenv("SUMOPOD_WEBHOOK_TOKEN"),
		VerifyMethod:     strings.ToLower(getenv("SUMOPOD_VERIFICATION_METHOD", "signature")),
		AdminPassword:    os.Getenv("ADMIN_PASSWORD"),
	}
	if c.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL wajib diisi")
	}
	encHex := os.Getenv("KEY_ENCRYPTION_KEY")
	if encHex == "" {
		return nil, fmt.Errorf("KEY_ENCRYPTION_KEY wajib diisi (32-byte hex)")
	}
	key, err := hex.DecodeString(encHex)
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("KEY_ENCRYPTION_KEY harus 32-byte hex")
	}
	c.KeyEncryptionKey = key

	sessHex := os.Getenv("SESSION_SECRET")
	if sessHex == "" {
		return nil, fmt.Errorf("SESSION_SECRET wajib diisi (32-byte hex)")
	}
	sessKey, err := hex.DecodeString(sessHex)
	if err != nil || len(sessKey) != 32 {
		return nil, fmt.Errorf("SESSION_SECRET harus 32-byte hex")
	}
	c.SessionSecret = sessKey

	// Mode pembayaran: env PAYMENT_MODE menang; kalau kosong, turunkan dari
	// SUMOPOD_BASE_URL (mengandung "sandbox" -> sandbox, selain itu live).
	mode := strings.ToLower(os.Getenv("PAYMENT_MODE"))
	if mode == "" {
		if strings.Contains(strings.ToLower(c.SumoPodBaseURL), "sandbox") {
			mode = "sandbox"
		} else {
			mode = "live"
		}
	}
	if mode != "sandbox" && mode != "live" {
		return nil, fmt.Errorf("PAYMENT_MODE harus sandbox atau live")
	}
	c.PaymentMode = mode

	if c.VerifyMethod != "signature" && c.VerifyMethod != "token" {
		return nil, fmt.Errorf("SUMOPOD_VERIFICATION_METHOD harus signature atau token")
	}
	if _, err := url.Parse(c.BaseURL); err != nil {
		return nil, fmt.Errorf("BASE_URL tidak valid: %w", err)
	}
	// Secret sesi admin: HMAC key dari password admin (stateless, tidak
	// disimpan di server; ganti password = semua sesi lama batal).
	sum := sha256.Sum256([]byte("vrynet-admin-session:" + c.AdminPassword))
	c.AdminSessionSecret = sum[:]
	return c, nil
}

// PaymentsEnabled: true hanya kalau SUMOPOD_API_KEY sudah diisi nilai asli.
// Placeholder (PASTE_...) atau kosong berarti pembayaran belum aktif.
func (c *Config) PaymentsEnabled() bool {
	k := strings.TrimSpace(c.SumoPodAPIKey)
	if k == "" {
		return false
	}
	if strings.HasPrefix(k, "PASTE_") || strings.HasPrefix(k, "REPLACE_") {
		return false
	}
	return true
}

func (c *Config) IsLive() bool { return c.PaymentMode == "live" }

func (c *Config) LogSafeSummary() {
	log.Printf("vrynet start: port=%s mode=%s payments_enabled=%v litellm=%s sumopod_base=%s verify=%s",
		c.Port, c.PaymentMode, c.PaymentsEnabled(), c.LiteLLMBaseURL, c.SumoPodBaseURL, c.VerifyMethod)
	if c.LiteLLMMasterKey == "" {
		log.Printf("PERINGATAN: LITELLM_MASTER_KEY kosong, mint key akan gagal sampai diisi")
	}
	if c.AdminPassword == "" {
		log.Printf("PERINGATAN: ADMIN_PASSWORD kosong, /admin tidak bisa login")
	}
	if c.WebhookSecret == "" && c.WebhookToken == "" {
		log.Printf("PERINGATAN: SUMOPOD_WEBHOOK_SECRET/TOKEN kosong, webhook akan ditolak (401)")
	}
}
