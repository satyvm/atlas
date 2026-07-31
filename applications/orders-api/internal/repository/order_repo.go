package repository

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/XSAM/otelsql"
	_ "github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4"
	migratemysql "github.com/golang-migrate/migrate/v4/database/mysql"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jmoiron/sqlx"
	"github.com/satyvm/atlas/applications/orders-api/internal/model"
	"github.com/satyvm/atlas/applications/orders-api/internal/telemetry"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

type OrderRepository interface {
	CreateOrder(ctx context.Context, order *model.Order) error
	GetOrder(ctx context.Context, id string) (*model.Order, error)
	ListOrders(ctx context.Context, page, perPage int) ([]model.Order, int, error)
	Ping(ctx context.Context) error
	Close() error
}

type mysqlOrderRepository struct {
	db *sqlx.DB
}

//go:embed migrations/*.sql
var migrations embed.FS

func runMigrations(dsn string) error {
	migrationDSN := dsn
	if strings.Contains(migrationDSN, "?") {
		migrationDSN += "&multiStatements=true"
	} else {
		migrationDSN += "?multiStatements=true"
	}
	db, err := sql.Open("mysql", migrationDSN)
	if err != nil {
		return fmt.Errorf("open migration database: %w", err)
	}

	sourceDriver, err := iofs.New(migrations, "migrations")
	if err != nil {
		_ = db.Close()
		return fmt.Errorf("open embedded migrations: %w", err)
	}
	databaseDriver, err := migratemysql.WithInstance(db, &migratemysql.Config{})
	if err != nil {
		_ = sourceDriver.Close()
		_ = db.Close()
		return fmt.Errorf("initialize migration database driver: %w", err)
	}
	migration, err := migrate.NewWithInstance("iofs", sourceDriver, "mysql", databaseDriver)
	if err != nil {
		_ = sourceDriver.Close()
		_ = db.Close()
		return fmt.Errorf("initialize migrations: %w", err)
	}

	if err := migration.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		_, _ = migration.Close()
		return fmt.Errorf("apply database migrations: %w", err)
	}
	if sourceErr, databaseErr := migration.Close(); sourceErr != nil || databaseErr != nil {
		return fmt.Errorf("close migration resources: source=%v database=%v", sourceErr, databaseErr)
	}
	return nil
}

func NewMySQLRepository(dsn string) (OrderRepository, error) {
	if err := runMigrations(dsn); err != nil {
		return nil, err
	}
	standardDB, err := otelsql.Open("mysql", dsn, otelsql.WithAttributes(semconv.DBSystemMySQL))
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}
	db := sqlx.NewDb(standardDB, "mysql")

	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	return &mysqlOrderRepository{db: db}, nil
}

func (r *mysqlOrderRepository) Ping(ctx context.Context) error {
	return r.db.PingContext(ctx)
}

func (r *mysqlOrderRepository) Close() error {
	return r.db.Close()
}

func (r *mysqlOrderRepository) CreateOrder(ctx context.Context, order *model.Order) error {
	start := time.Now()
	defer func() {
		telemetry.DBQueryDuration.WithLabelValues("create_order").Observe(time.Since(start).Seconds())
	}()

	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	orderQuery := `
		INSERT INTO orders (id, user_id, status, total, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`
	_, err = tx.ExecContext(ctx, orderQuery, order.ID, order.UserID, order.Status, order.Total, order.CreatedAt, order.UpdatedAt)
	if err != nil {
		return fmt.Errorf("failed to insert order: %w", err)
	}

	itemQuery := `
		INSERT INTO order_items (id, order_id, product_id, quantity, price)
		VALUES (?, ?, ?, ?, ?)
	`
	for i := range order.Items {
		item := &order.Items[i]
		_, err = tx.ExecContext(ctx, itemQuery, item.ID, order.ID, item.ProductID, item.Quantity, item.Price)
		if err != nil {
			return fmt.Errorf("failed to insert order item: %w", err)
		}
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

func (r *mysqlOrderRepository) GetOrder(ctx context.Context, id string) (*model.Order, error) {
	start := time.Now()
	defer func() {
		telemetry.DBQueryDuration.WithLabelValues("get_order").Observe(time.Since(start).Seconds())
	}()

	var order model.Order
	orderQuery := `
		SELECT id, user_id, status, total, created_at, updated_at
		FROM orders
		WHERE id = ?
	`
	err := r.db.GetContext(ctx, &order, orderQuery, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get order: %w", err)
	}

	var items []model.OrderItem
	itemsQuery := `
		SELECT id, order_id, product_id, quantity, price
		FROM order_items
		WHERE order_id = ?
	`
	err = r.db.SelectContext(ctx, &items, itemsQuery, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get order items: %w", err)
	}

	order.Items = items
	return &order, nil
}

func (r *mysqlOrderRepository) ListOrders(ctx context.Context, page, perPage int) ([]model.Order, int, error) {
	start := time.Now()
	defer func() {
		telemetry.DBQueryDuration.WithLabelValues("list_orders").Observe(time.Since(start).Seconds())
	}()

	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	offset := (page - 1) * perPage

	var total int
	countQuery := `SELECT COUNT(*) FROM orders`
	err := r.db.GetContext(ctx, &total, countQuery)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count orders: %w", err)
	}

	var orders []model.Order
	selectQuery := `
		SELECT id, user_id, status, total, created_at, updated_at
		FROM orders
		ORDER BY created_at DESC
		LIMIT ? OFFSET ?
	`
	err = r.db.SelectContext(ctx, &orders, selectQuery, perPage, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list orders: %w", err)
	}

	for i := range orders {
		var items []model.OrderItem
		itemsQuery := `
			SELECT id, order_id, product_id, quantity, price
			FROM order_items
			WHERE order_id = ?
		`
		if err := r.db.SelectContext(ctx, &items, itemsQuery, orders[i].ID); err != nil {
			return nil, 0, fmt.Errorf("failed to list items for order %s: %w", orders[i].ID, err)
		}
		orders[i].Items = items
	}

	return orders, total, nil
}
