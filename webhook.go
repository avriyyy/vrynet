package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strings"
)

// Verifikasi webhook SumoPod, mengikuti SDK resminya
// (fadhila36/sumopod-pay-laravel, VerifyWebhookSignature):
//  - mode "signature": header svix-id, svix-timestamp, svix-signature.
//    Konten yang ditandatangani: "{svix-id}.{svix-timestamp}.{raw body}".
//    Secret: buang prefix "whsec_", base64-decode, HMAC-SHA256, base64.
//    Header signature berisi daftar "v1,<base64>" dipisah spasi.
//  - mode "token": header x-webhook-token dibandingkan constant-time.
// Selalu verifikasi terhadap RAW body, bukan JSON yang sudah di-parse ulang.

func verifySvixSignature(secret, svixID, svixTimestamp, sigHeader string, body []byte) bool {
	if secret == "" || svixID == "" || svixTimestamp == "" || sigHeader == "" {
		return false
	}
	key := strings.TrimPrefix(secret, "whsec_")
	secretBytes, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		// Secret bukan base64: pakai byte mentahnya.
		secretBytes = []byte(key)
	}
	signed := svixID + "." + svixTimestamp + "." + string(body)
	mac := hmac.New(sha256.New, secretBytes)
	mac.Write([]byte(signed))
	expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	for _, entry := range strings.Fields(sigHeader) {
		parts := strings.SplitN(entry, ",", 2)
		if len(parts) == 2 && parts[0] == "v1" {
			if hmac.Equal([]byte(expected), []byte(parts[1])) {
				return true
			}
		}
	}
	return false
}

func verifyWebhookToken(configured, headerVal string) bool {
	if configured == "" || headerVal == "" {
		return false
	}
	return hmac.Equal([]byte(configured), []byte(headerVal))
}
