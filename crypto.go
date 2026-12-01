package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// encryptKey mengenkripsi API key LiteLLM dengan AES-256-GCM.
// Format: nonce 12 byte + ciphertext. Key enkripsi dari env (32-byte hex).
func encryptKey(encKey, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := gcm.Seal(nonce, nonce, plaintext, nil)
	return out, nil
}

func decryptKey(encKey, data []byte) ([]byte, error) {
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(data) < ns {
		return nil, fmt.Errorf("data terenkripsi terlalu pendek")
	}
	return gcm.Open(nil, data[:ns], data[ns:], nil)
}

// fakeTestKey membuat key contoh yang jelas-jelas palsu untuk mode sandbox.
// Deterministik dari order_id supaya tampil ulang konsisten, dan tidak ada
// nilainya (tidak bisa dipakai ke LiteLLM).
func fakeTestKey(orderID string) string {
	sum := sha256.Sum256([]byte("vrynet-test-key:" + orderID))
	return "sk-test-" + hex.EncodeToString(sum[:16])
}
