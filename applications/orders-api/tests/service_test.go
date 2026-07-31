package tests

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/satyvm/atlas/applications/orders-api/internal/cache"
	"github.com/satyvm/atlas/applications/orders-api/internal/model"
	"github.com/satyvm/atlas/applications/orders-api/internal/queue"
	"github.com/satyvm/atlas/applications/orders-api/internal/service"
)

type mockRepo struct {
	createdOrder *model.Order
	createErr    error
	getErr       error
	listErr      error
	pingErr      error
}

func (m *mockRepo) CreateOrder(ctx context.Context, order *model.Order) error {
	if m.createErr != nil {
		return m.createErr
	}
	m.createdOrder = order
	return nil
}
func (m *mockRepo) GetOrder(ctx context.Context, id string) (*model.Order, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	if m.createdOrder != nil && m.createdOrder.ID == id {
		return m.createdOrder, nil
	}
	return nil, nil
}
func (m *mockRepo) ListOrders(ctx context.Context, page, perPage int) ([]model.Order, int, error) {
	if m.listErr != nil {
		return nil, 0, m.listErr
	}
	if m.createdOrder != nil {
		return []model.Order{*m.createdOrder}, 1, nil
	}
	return []model.Order{}, 0, nil
}
func (m *mockRepo) Ping(ctx context.Context) error { return m.pingErr }
func (m *mockRepo) Close() error                   { return nil }

type mockCache struct {
	order   *model.Order
	getErr  error
	setErr  error
	pingErr error
	set     bool
}

var _ cache.CacheService = (*mockCache)(nil)

func (m *mockCache) GetOrder(context.Context, string) (*model.Order, error) { return m.order, m.getErr }
func (m *mockCache) SetOrder(context.Context, *model.Order, time.Duration) error {
	m.set = true
	return m.setErr
}
func (m *mockCache) Ping(context.Context) error { return m.pingErr }
func (m *mockCache) Close() error               { return nil }

type mockPublisher struct {
	publishErr error
	pingErr    error
	published  bool
}

var _ queue.Publisher = (*mockPublisher)(nil)

func (m *mockPublisher) PublishOrderCreated(context.Context, *model.Order) error {
	m.published = true
	return m.publishErr
}
func (m *mockPublisher) Ping(context.Context) error { return m.pingErr }
func (m *mockPublisher) Close() error               { return nil }

func TestOrderServiceCreate(t *testing.T) {
	repo := &mockRepo{}
	svc := service.NewOrderService(repo, nil, nil)

	req := &model.CreateOrderRequest{
		UserID: "user-123",
		Items: []model.OrderItem{
			{ProductID: "prod-1", Quantity: 2, Price: 15.0},
			{ProductID: "prod-2", Quantity: 1, Price: 20.0},
		},
	}

	order, err := svc.CreateOrder(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if order.UserID != "user-123" {
		t.Errorf("expected UserID user-123, got %s", order.UserID)
	}
	if order.Status != model.StatusPending {
		t.Errorf("expected Status PENDING, got %s", order.Status)
	}
	if order.Total != 50.0 {
		t.Errorf("expected Total 50.0, got %f", order.Total)
	}
}

func TestOrderServiceDependenciesAndErrors(t *testing.T) {
	request := &model.CreateOrderRequest{
		UserID: "user-1",
		Items:  []model.OrderItem{{ProductID: "product-1", Quantity: 1, Price: 5}},
	}

	t.Run("uses cache and publisher", func(t *testing.T) {
		repo := &mockRepo{}
		orderCache := &mockCache{}
		publisher := &mockPublisher{}
		svc := service.NewOrderService(repo, orderCache, publisher)
		if _, err := svc.CreateOrder(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		if !orderCache.set || !publisher.published {
			t.Fatal("expected cache write and event publication")
		}
	})

	t.Run("returns repository failure", func(t *testing.T) {
		svc := service.NewOrderService(&mockRepo{createErr: errors.New("db down")}, nil, nil)
		if _, err := svc.CreateOrder(context.Background(), request); err == nil {
			t.Fatal("expected create error")
		}
	})

	t.Run("returns publisher failure after persistence", func(t *testing.T) {
		svc := service.NewOrderService(&mockRepo{}, &mockCache{setErr: errors.New("cache down")}, &mockPublisher{publishErr: errors.New("broker down")})
		order, err := svc.CreateOrder(context.Background(), request)
		if err == nil || order == nil {
			t.Fatal("expected persisted order and publisher error")
		}
	})
}

func TestOrderServiceGetListAndHealth(t *testing.T) {
	ctx := context.Background()
	cached := &model.Order{ID: "cached"}
	svc := service.NewOrderService(&mockRepo{}, &mockCache{order: cached}, &mockPublisher{})
	order, err := svc.GetOrder(ctx, "cached")
	if err != nil || order != cached {
		t.Fatal("expected cache hit")
	}

	repo := &mockRepo{createdOrder: &model.Order{ID: "db"}}
	orderCache := &mockCache{getErr: errors.New("cache down")}
	svc = service.NewOrderService(repo, orderCache, &mockPublisher{})
	order, err = svc.GetOrder(ctx, "db")
	if err != nil || order == nil || !orderCache.set {
		t.Fatal("expected database fallback and cache population")
	}

	if order, err = svc.GetOrder(ctx, "missing"); err != nil || order != nil {
		t.Fatal("expected missing order")
	}

	svc = service.NewOrderService(&mockRepo{getErr: errors.New("db down")}, nil, nil)
	if _, err = svc.GetOrder(ctx, "id"); err == nil {
		t.Fatal("expected get error")
	}

	svc = service.NewOrderService(repo, nil, nil)
	orders, total, err := svc.ListOrders(ctx, 1, 20)
	if err != nil || total != 1 || len(orders) != 1 {
		t.Fatal("expected listed order")
	}

	health := svc.CheckHealth(ctx)
	if health["mysql"] != "healthy" || health["redis"] == "healthy" || health["rabbitmq"] == "healthy" {
		t.Fatalf("unexpected degraded health: %#v", health)
	}

	svc = service.NewOrderService(
		&mockRepo{pingErr: errors.New("mysql down")},
		&mockCache{pingErr: errors.New("redis down")},
		&mockPublisher{pingErr: errors.New("rabbit down")},
	)
	health = svc.CheckHealth(ctx)
	for _, dependency := range []string{"mysql", "redis", "rabbitmq"} {
		if health[dependency] == "healthy" {
			t.Fatalf("expected %s unhealthy", dependency)
		}
	}
}
