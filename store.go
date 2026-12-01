package main

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_init.sql
var migrationSQL string

// Order adalah satu pembelian paket kredit.
type Order struct {
	ID               int64
	OrderID          string
	Email            string
	AmountIDR        int
	Status           string // pending | paid | test_paid | failed
	SumopodPaymentID string
	LiteLLMKeyAlias  string
	LiteLLMKeyID     string
	HasKey           bool   // litellm_key_encrypted IS NOT NULL
	TestKey          string // key contoh palsu, khusus sandbox
	CreatedAt        time.Time
	PaidAt           *time.Time
	KeyViewedAt      *time.Time
}

// Store adalah akses database. Implementasi Postgres dipakai produksi;
// implementasi memory dipakai unit test (lihat store_test.go).
type Store interface {
	CreateOrder(ctx context.Context, o *Order) error
	GetOrder(ctx context.Context, orderID string) (*Order, error)
	GetOrderByPaymentID(ctx context.Context, paymentID string) (*Order, error)
	SetPaymentID(ctx context.Context, orderID, paymentID string) error
	// MarkPaid / MarkTestPaid hanya berhasil kalau status masih pending
	// (conditional update = idempotency webhook). Mengembalikan false kalau
	// order sudah diproses sebelumnya.
	MarkPaid(ctx context.Context, orderID, paymentID string) (bool, *Order, error)
	MarkTestPaid(ctx context.Context, orderID, paymentID, testKey string) (bool, *Order, error)
	MarkFailed(ctx context.Context, orderID string) error
	StoreKey(ctx context.Context, orderID, alias, keyID string, encrypted []byte) error
	MarkKeyViewed(ctx context.Context, orderID string) error
	GetEncryptedKey(ctx context.Context, orderID string) ([]byte, error)
	CountSold(ctx context.Context) (int, error) // order paid + key asli terbit
	ListOrders(ctx context.Context, limit int) ([]*Order, error)
	Ping(ctx context.Context) error
}

var ErrOrderNotFound = errors.New("order tidak ditemukan")

type pgStore struct {
	pool *pgxpool.Pool
}

func newPGStore(ctx context.Context, databaseURL string) (*pgStore, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	if _, err := pool.Exec(ctx, migrationSQL); err != nil {
		pool.Close()
		return nil, err
	}
	return &pgStore{pool: pool}, nil
}

func (s *pgStore) Close() { s.pool.Close() }

func (s *pgStore) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func scanOrder(row interface{ Scan(...any) error }) (*Order, error) {
	o := &Order{}
	var paidAt, viewedAt *time.Time
	var payID, alias, keyID, testKey *string
	var hasKey bool
	err := row.Scan(&o.ID, &o.OrderID, &o.Email, &o.AmountIDR, &o.Status,
		&payID, &alias, &keyID, &hasKey, &testKey, &o.CreatedAt, &paidAt, &viewedAt)
	if err != nil {
		return nil, err
	}
	if payID != nil {
		o.SumopodPaymentID = *payID
	}
	if alias != nil {
		o.LiteLLMKeyAlias = *alias
	}
	if keyID != nil {
		o.LiteLLMKeyID = *keyID
	}
	if testKey != nil {
		o.TestKey = *testKey
	}
	o.HasKey = hasKey
	o.PaidAt = paidAt
	o.KeyViewedAt = viewedAt
	return o, nil
}

const orderCols = `id, order_id, email, amount_idr, status,
	sumopod_payment_id, litellm_key_alias, litellm_key_id,
	(litellm_key_encrypted IS NOT NULL) AS has_key, test_key,
	created_at, paid_at, key_viewed_at`

func (s *pgStore) CreateOrder(ctx context.Context, o *Order) error {
	return s.pool.QueryRow(ctx,
		`INSERT INTO orders (order_id, email, amount_idr, status)
		 VALUES ($1, $2, $3, 'pending') RETURNING id, created_at`,
		o.OrderID, o.Email, o.AmountIDR).Scan(&o.ID, &o.CreatedAt)
}

func (s *pgStore) GetOrder(ctx context.Context, orderID string) (*Order, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+orderCols+` FROM orders WHERE order_id = $1`, orderID)
	o, err := scanOrder(row)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return nil, ErrOrderNotFound
		}
		return nil, err
	}
	return o, nil
}

func (s *pgStore) GetOrderByPaymentID(ctx context.Context, paymentID string) (*Order, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+orderCols+` FROM orders WHERE sumopod_payment_id = $1`, paymentID)
	o, err := scanOrder(row)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return nil, ErrOrderNotFound
		}
		return nil, err
	}
	return o, nil
}

func (s *pgStore) SetPaymentID(ctx context.Context, orderID, paymentID string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE orders SET sumopod_payment_id = $2 WHERE order_id = $1`, orderID, paymentID)
	return err
}

func (s *pgStore) MarkPaid(ctx context.Context, orderID, paymentID string) (bool, *Order, error) {
	var ok bool
	err := s.pool.QueryRow(ctx,
		`UPDATE orders SET status = 'paid', paid_at = now(), sumopod_payment_id = $2
		 WHERE order_id = $1 AND status = 'pending'
		 RETURNING TRUE`, orderID, paymentID).Scan(&ok)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return false, nil, nil
		}
		return false, nil, err
	}
	o, err := s.GetOrder(ctx, orderID)
	return true, o, err
}

func (s *pgStore) MarkTestPaid(ctx context.Context, orderID, paymentID, testKey string) (bool, *Order, error) {
	var ok bool
	err := s.pool.QueryRow(ctx,
		`UPDATE orders SET status = 'test_paid', paid_at = now(),
		 sumopod_payment_id = $2, test_key = $3
		 WHERE order_id = $1 AND status = 'pending'
		 RETURNING TRUE`, orderID, paymentID, testKey).Scan(&ok)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return false, nil, nil
		}
		return false, nil, err
	}
	o, err := s.GetOrder(ctx, orderID)
	return true, o, err
}

func (s *pgStore) MarkFailed(ctx context.Context, orderID string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE orders SET status = 'failed' WHERE order_id = $1 AND status = 'pending'`, orderID)
	return err
}

func (s *pgStore) StoreKey(ctx context.Context, orderID, alias, keyID string, encrypted []byte) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE orders SET litellm_key_alias = $2, litellm_key_id = $3,
		 litellm_key_encrypted = $4 WHERE order_id = $1 AND litellm_key_encrypted IS NULL`,
		orderID, alias, keyID, encrypted)
	return err
}

func (s *pgStore) MarkKeyViewed(ctx context.Context, orderID string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE orders SET key_viewed_at = now() WHERE order_id = $1 AND key_viewed_at IS NULL`, orderID)
	return err
}

func (s *pgStore) GetEncryptedKey(ctx context.Context, orderID string) ([]byte, error) {
	var enc []byte
	err := s.pool.QueryRow(ctx,
		`SELECT litellm_key_encrypted FROM orders WHERE order_id = $1`, orderID).Scan(&enc)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return nil, ErrOrderNotFound
		}
		return nil, err
	}
	return enc, nil
}

func (s *pgStore) CountSold(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM orders WHERE status = 'paid' AND litellm_key_encrypted IS NOT NULL`).Scan(&n)
	return n, err
}

func (s *pgStore) ListOrders(ctx context.Context, limit int) ([]*Order, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+orderCols+` FROM orders ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Order
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
