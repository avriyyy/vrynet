package main

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_init.sql
var migrationSQL string

//go:embed migrations/002_packages.sql
var migrationPackagesSQL string

//go:embed migrations/003_users.sql
var migrationUsersSQL string

//go:embed migrations/004_stop_contributor.sql
var migrationStopContributorSQL string

// User adalah akun pembeli (email + password).
type User struct {
	ID           int64
	Email        string
	PasswordHash string
	CreatedAt    time.Time
}

// Package adalah satu paket kredit untuk satu model AI.
// Harga, budget, limit, dan pool diambil dari sini, bukan konstanta di kode.
type Package struct {
	ID           int64
	Slug         string
	Name         string
	Provider     string
	Model        string
	Description  string
	BudgetUSD    float64
	PriceIDR     int
	RPMLimit     int
	TPMLimit     int
	PoolLimitUSD float64
	Active       bool
	CreatedAt    time.Time
	// Dihitung saat query, bukan kolom DB.
	Sold      int
	Remaining int
}

// PoolTotal adalah jumlah paket yang bisa dijual dari pool (pool $ / budget $).
func (p *Package) PoolTotal() int {
	if p.BudgetUSD <= 0 {
		return 0
	}
	return int(p.PoolLimitUSD / p.BudgetUSD)
}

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
	// Paket yang dibeli (LEFT JOIN packages).
	PackageID    int64
	PackageSlug  string
	PackageName  string
	PackageModel string
}

// Store adalah akses database. Implementasi Postgres dipakai produksi;
// implementasi memory dipakai unit test (lihat app_test.go).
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
	// CountSoldByPackage: order paid + key asli terbit untuk paket itu.
	CountSoldByPackage(ctx context.Context, packageID int64) (int, error)
	ListOrders(ctx context.Context, limit int) ([]*Order, error)
	// Paket.
	ListPackages(ctx context.Context, activeOnly bool) ([]*Package, error)
	GetPackage(ctx context.Context, id int64) (*Package, error)
	GetPackageBySlug(ctx context.Context, slug string) (*Package, error)
	CreatePackage(ctx context.Context, p *Package) error
	SetPackageActive(ctx context.Context, id int64, active bool) error
	// Akun pengguna.
	CreateUser(ctx context.Context, email, passwordHash string) (*User, error)
	GetUserByEmail(ctx context.Context, email string) (*User, error)
	ListOrdersByEmail(ctx context.Context, email string, limit int) ([]*Order, error)
	Ping(ctx context.Context) error
}

var ErrOrderNotFound = errors.New("order tidak ditemukan")
var ErrPackageNotFound = errors.New("paket tidak ditemukan")
var ErrUserNotFound = errors.New("pengguna tidak ditemukan")
var ErrEmailTaken = errors.New("email sudah terdaftar")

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
	for _, m := range []string{migrationSQL, migrationPackagesSQL, migrationUsersSQL, migrationStopContributorSQL} {
		if _, err := pool.Exec(ctx, m); err != nil {
			pool.Close()
			return nil, err
		}
	}
	return &pgStore{pool: pool}, nil
}

func (s *pgStore) Close() { s.pool.Close() }

func (s *pgStore) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func scanOrder(row interface{ Scan(...any) error }) (*Order, error) {
	o := &Order{}
	var paidAt, viewedAt *time.Time
	var payID, alias, keyID, testKey *string
	var pkgID *int64
	var pkgSlug, pkgName, pkgModel *string
	var hasKey bool
	err := row.Scan(&o.ID, &o.OrderID, &o.Email, &o.AmountIDR, &o.Status,
		&payID, &alias, &keyID, &hasKey, &testKey, &o.CreatedAt, &paidAt, &viewedAt,
		&pkgID, &pkgSlug, &pkgName, &pkgModel)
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
	if pkgID != nil {
		o.PackageID = *pkgID
	}
	if pkgSlug != nil {
		o.PackageSlug = *pkgSlug
	}
	if pkgName != nil {
		o.PackageName = *pkgName
	}
	if pkgModel != nil {
		o.PackageModel = *pkgModel
	}
	o.HasKey = hasKey
	o.PaidAt = paidAt
	o.KeyViewedAt = viewedAt
	return o, nil
}

const orderCols = `o.id, o.order_id, o.email, o.amount_idr, o.status,
	o.sumopod_payment_id, o.litellm_key_alias, o.litellm_key_id,
	(o.litellm_key_encrypted IS NOT NULL) AS has_key, o.test_key,
	o.created_at, o.paid_at, o.key_viewed_at,
	o.package_id, p.slug, p.name, p.model`

const orderFrom = `FROM orders o LEFT JOIN packages p ON p.id = o.package_id`

func (s *pgStore) CreateOrder(ctx context.Context, o *Order) error {
	return s.pool.QueryRow(ctx,
		`INSERT INTO orders (order_id, email, amount_idr, status, package_id)
		 VALUES ($1, $2, $3, 'pending', $4) RETURNING id, created_at`,
		o.OrderID, o.Email, o.AmountIDR, o.PackageID).Scan(&o.ID, &o.CreatedAt)
}

func (s *pgStore) GetOrder(ctx context.Context, orderID string) (*Order, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+orderCols+` `+orderFrom+` WHERE o.order_id = $1`, orderID)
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
		`SELECT `+orderCols+` `+orderFrom+` WHERE o.sumopod_payment_id = $1`, paymentID)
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

func (s *pgStore) CountSoldByPackage(ctx context.Context, packageID int64) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM orders
		 WHERE package_id = $1 AND status = 'paid' AND litellm_key_encrypted IS NOT NULL`,
		packageID).Scan(&n)
	return n, err
}

func (s *pgStore) ListOrders(ctx context.Context, limit int) ([]*Order, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+orderCols+` `+orderFrom+` ORDER BY o.created_at DESC LIMIT $1`, limit)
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

// ---------- packages ----------

const packageCols = `id, slug, name, provider, model, description,
	budget_usd, price_idr, rpm_limit, tpm_limit, pool_limit_usd, active, created_at,
	(SELECT COUNT(*) FROM orders o WHERE o.package_id = packages.id
	 AND o.status = 'paid' AND o.litellm_key_encrypted IS NOT NULL) AS sold`

func scanPackage(row interface{ Scan(...any) error }) (*Package, error) {
	p := &Package{}
	err := row.Scan(&p.ID, &p.Slug, &p.Name, &p.Provider, &p.Model, &p.Description,
		&p.BudgetUSD, &p.PriceIDR, &p.RPMLimit, &p.TPMLimit, &p.PoolLimitUSD,
		&p.Active, &p.CreatedAt, &p.Sold)
	if err != nil {
		return nil, err
	}
	p.Remaining = p.PoolTotal() - p.Sold
	if p.Remaining < 0 {
		p.Remaining = 0
	}
	return p, nil
}

func (s *pgStore) ListPackages(ctx context.Context, activeOnly bool) ([]*Package, error) {
	q := `SELECT ` + packageCols + ` FROM packages`
	if activeOnly {
		q += ` WHERE active = true`
	}
	q += ` ORDER BY created_at ASC`
	rows, err := s.pool.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Package
	for rows.Next() {
		p, err := scanPackage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *pgStore) GetPackage(ctx context.Context, id int64) (*Package, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+packageCols+` FROM packages WHERE id = $1`, id)
	p, err := scanPackage(row)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return nil, ErrPackageNotFound
		}
		return nil, err
	}
	return p, nil
}

func (s *pgStore) GetPackageBySlug(ctx context.Context, slug string) (*Package, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+packageCols+` FROM packages WHERE slug = $1`, slug)
	p, err := scanPackage(row)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return nil, ErrPackageNotFound
		}
		return nil, err
	}
	return p, nil
}

func (s *pgStore) CreatePackage(ctx context.Context, p *Package) error {
	return s.pool.QueryRow(ctx,
		`INSERT INTO packages (slug, name, provider, model, description,
		 budget_usd, price_idr, rpm_limit, tpm_limit, pool_limit_usd, active)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, true)
		 RETURNING id, created_at`,
		p.Slug, p.Name, p.Provider, p.Model, p.Description,
		p.BudgetUSD, p.PriceIDR, p.RPMLimit, p.TPMLimit, p.PoolLimitUSD,
	).Scan(&p.ID, &p.CreatedAt)
}

func (s *pgStore) SetPackageActive(ctx context.Context, id int64, active bool) error {
	ct, err := s.pool.Exec(ctx,
		`UPDATE packages SET active = $2 WHERE id = $1`, id, active)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrPackageNotFound
	}
	return nil
}

// ---------- users ----------

func (s *pgStore) CreateUser(ctx context.Context, email, passwordHash string) (*User, error) {
	u := &User{Email: email, PasswordHash: passwordHash}
	err := s.pool.QueryRow(ctx,
		`INSERT INTO users (email, password_hash) VALUES ($1, $2)
		 RETURNING id, created_at`, email, passwordHash).Scan(&u.ID, &u.CreatedAt)
	if err != nil {
		// 23505 = unique_violation (email sudah terdaftar).
		if strings.Contains(err.Error(), "23505") || strings.Contains(err.Error(), "duplicate key") {
			return nil, ErrEmailTaken
		}
		return nil, err
	}
	return u, nil
}

func (s *pgStore) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	u := &User{}
	err := s.pool.QueryRow(ctx,
		`SELECT id, email, password_hash, created_at FROM users WHERE email = $1`, email).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.CreatedAt)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	return u, nil
}

func (s *pgStore) ListOrdersByEmail(ctx context.Context, email string, limit int) ([]*Order, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+orderCols+` `+orderFrom+` WHERE o.email = $1 ORDER BY o.created_at DESC LIMIT $2`,
		email, limit)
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
