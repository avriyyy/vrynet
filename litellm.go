package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	sellModel      = "meta/muse-spark-1.3-contributor"
	packageBudget  = 3.0
	packageRPM     = 60
	packageTPM     = 100000
	packagePriceID = 10000
	poolLimitUSD   = 99.0
	poolPackages   = 33
)

// LiteLLMClient memanggil proxy LiteLLM milik user.
type LiteLLMClient struct {
	baseURL   string
	masterKey string
	http      *http.Client
}

func newLiteLLMClient(baseURL, masterKey string) *LiteLLMClient {
	return &LiteLLMClient{
		baseURL:   baseURL,
		masterKey: masterKey,
		http:      &http.Client{Timeout: 30 * time.Second},
	}
}

// GenerateKey membuat key jualan: $3 hard cap TANPA budget_duration,
// khusus model contributor, 60 RPM / 100000 TPM. Sama persis dengan
// sell_key.py. JANGAN PERNAH dipanggil untuk testing.
func (c *LiteLLMClient) GenerateKey(ctx context.Context, alias, buyerEmail string) (key, keyID string, err error) {
	if c.masterKey == "" {
		return "", "", fmt.Errorf("LITELLM_MASTER_KEY belum diisi")
	}
	body, _ := json.Marshal(map[string]any{
		"key_alias":  alias,
		"max_budget": packageBudget,
		"models":     []string{sellModel},
		"rpm_limit":  packageRPM,
		"tpm_limit":  packageTPM,
		"metadata":   map[string]any{"purpose": "jual", "buyer": buyerEmail, "price_idr": packagePriceID},
	})
	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/key/generate", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.masterKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("litellm /key/generate HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", "", fmt.Errorf("respons litellm tidak bisa dibaca: %w", err)
	}
	key, _ = parsed["key"].(string)
	keyID, _ = parsed["key_id"].(string)
	if keyID == "" {
		keyID, _ = parsed["id"].(string)
	}
	if key == "" {
		return "", "", fmt.Errorf("litellm tidak mengembalikan key")
	}
	return key, keyID, nil
}

// KeyInfo adalah info key dari LiteLLM /key/info.
type KeyInfo struct {
	Alias     string
	Spend     float64
	MaxBudget float64
	Models    []string
	Expires   string
}

func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}

func toStrings(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// KeyInfoFor memanggil GET /key/info dengan key milik pembeli.
// Respons LiteLLM kadang flat, kadang di dalam "info".
func (c *LiteLLMClient) KeyInfoFor(ctx context.Context, userKey string) (*KeyInfo, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", c.baseURL+"/key/info", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+userKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 {
		return nil, fmt.Errorf("key tidak valid atau tidak ditemukan")
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("litellm /key/info HTTP %d", resp.StatusCode)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("respons litellm tidak bisa dibaca")
	}
	m := parsed
	if inner, ok := parsed["info"].(map[string]any); ok {
		m = inner
	}
	info := &KeyInfo{}
	info.Alias, _ = m["key_alias"].(string)
	info.Spend = toFloat(m["spend"])
	info.MaxBudget = toFloat(m["max_budget"])
	info.Models = toStrings(m["models"])
	if s, ok := m["expires"].(string); ok {
		info.Expires = s
	}
	return info, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
