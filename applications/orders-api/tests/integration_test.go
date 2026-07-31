//go:build integration

package tests

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/satyvm/atlas/applications/orders-api/internal/model"
	"github.com/satyvm/atlas/applications/orders-api/internal/repository"
)

func TestMySQLOrderLifecycle(t *testing.T) {
	dsn := os.Getenv("ATLAS_INTEGRATION_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set ATLAS_INTEGRATION_MYSQL_DSN to run the MySQL integration test")
	}

	repo, err := repository.NewMySQLRepository(dsn)
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}
	t.Cleanup(func() { _ = repo.Close() })

	now := time.Now().UTC().Truncate(time.Microsecond)
	orderID := uuid.NewString()
	order := &model.Order{
		ID:        orderID,
		UserID:    "00000000-0000-0000-0000-000000000001",
		Status:    model.StatusPending,
		Total:     29.99,
		CreatedAt: now,
		UpdatedAt: now,
		Items: []model.OrderItem{{
			ID:        uuid.NewString(),
			OrderID:   orderID,
			ProductID: "integration-product",
			Quantity:  1,
			Price:     29.99,
		}},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := repo.CreateOrder(ctx, order); err != nil {
		t.Fatalf("create order: %v", err)
	}

	stored, err := repo.GetOrder(ctx, orderID)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored == nil || stored.ID != orderID || len(stored.Items) != 1 {
		t.Fatalf("unexpected stored order: %#v", stored)
	}

	orders, total, err := repo.ListOrders(ctx, 1, 20)
	if err != nil {
		t.Fatalf("list orders: %v", err)
	}
	if total < 1 || len(orders) < 1 {
		t.Fatalf("expected at least one order, got total=%d len=%d", total, len(orders))
	}
}
