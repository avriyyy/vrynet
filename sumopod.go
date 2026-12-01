package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// SumoPodClient memanggil SumoPod Managed Payment.
// SUMOPOD_BASE_URL boleh berupa host root (https://api-pay-sandbox.sumopod.com)
// atau sudah mengandung /api/v1; keduanya dinormalisasi.
type SumoPodClient struct {
	apiKey  string
	baseURL string
	http    *http.Client
}

func newSumoPodClient(apiKey, baseURL string) *SumoPodClient {
	return &SumoPodClient{
		apiKey:  apiKey,
		baseURL: normalizeSumoPodBase(baseURL),
		http:    &http.Client{Timeout: 30 * time.Second},
	}
}

func normalizeSumoPodBase(raw string) string {
	raw = strings.TrimRight(raw, "/")
	raw = strings.TrimSuffix(raw, "/api/v1")
	return raw
}

type createPaymentRequest struct {
	OrderID       string `json:"order_id"`
	Amount        int    `json:"amount"`
	Currency      string `json:"currency"`
	PaymentMethod string `json:"payment_method_type_code"`
	SuccessURL    string `json:"success_return_url"`
	CancelURL     string `json:"cancel_return_url"`
	Description   string `json:"description,omitempty"`
}

type Payment struct {
	PaymentID      string
	OrderID        string
	PaymentLinkURL string
	PaymentCode    string
	QRCodeURL      string
	Status         string
	Amount         int
	Fee            int
}

func getStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

func getInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			return int(v)
		case int:
			return v
		}
	}
	return 0
}

// unwrapPayment mencari field respons baik di level atas maupun di "data".
func unwrapPayment(raw map[string]any) map[string]any {
	if d, ok := raw["data"].(map[string]any); ok {
		// Gabungkan: field di "data" menang, sisanya dari level atas.
		merged := make(map[string]any, len(raw)+len(d))
		for k, v := range raw {
			merged[k] = v
		}
		for k, v := range d {
			merged[k] = v
		}
		return merged
	}
	return raw
}

// CreatePayment membuat pembayaran QRIS untuk satu paket.
// amount dan description diambil dari paket yang dibeli.
func (c *SumoPodClient) CreatePayment(ctx context.Context, orderID string, amount int, description, successURL, cancelURL string) (*Payment, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("SUMOPOD_API_KEY belum diisi")
	}
	payload, _ := json.Marshal(createPaymentRequest{
		OrderID:       orderID,
		Amount:        amount,
		Currency:      "IDR",
		PaymentMethod: "QRIS",
		SuccessURL:    successURL,
		CancelURL:     cancelURL,
		Description:   description,
	})
	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/api/v1/payments", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Api-Key", c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gagal menghubungi SumoPod: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		var parsed map[string]any
		msg := truncate(string(raw), 300)
		if json.Unmarshal(raw, &parsed) == nil {
			if m := getStr(parsed, "message", "error"); m != "" {
				msg = m
			}
		}
		return nil, fmt.Errorf("sumopod HTTP %d: %s", resp.StatusCode, msg)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("respons sumopod tidak bisa dibaca")
	}
	m := unwrapPayment(parsed)
	p := &Payment{
		PaymentID:      getStr(m, "payment_id", "id"),
		OrderID:        getStr(m, "order_id"),
		PaymentLinkURL: getStr(m, "payment_link_url"),
		PaymentCode:    getStr(m, "payment_code"),
		QRCodeURL:      getStr(m, "qr_code_url"),
		Status:         getStr(m, "status"),
		Amount:         getInt(m, "amount"),
		Fee:            getInt(m, "fee"),
	}
	if p.PaymentLinkURL == "" && p.PaymentCode == "" {
		return nil, fmt.Errorf("sumopod tidak mengembalikan payment_link_url")
	}
	return p, nil
}
