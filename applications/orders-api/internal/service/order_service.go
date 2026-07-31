package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/satyvm/atlas/applications/orders-api/internal/cache"
	"github.com/satyvm/atlas/applications/orders-api/internal/model"
	"github.com/satyvm/atlas/applications/orders-api/internal/queue"
	"github.com/satyvm/atlas/applications/orders-api/internal/repository"
	"github.com/satyvm/atlas/applications/orders-api/internal/telemetry"
)

type OrderService interface {
	CreateOrder(ctx context.Context, req *model.CreateOrderRequest) (*model.Order, error)
	GetOrder(ctx context.Context, id string) (*model.Order, error)
	ListOrders(ctx context.Context, page, perPage int) ([]model.Order, int, error)
	CheckHealth(ctx context.Context) map[string]string
}

type orderService struct {
	repo      repository.OrderRepository
	cache     cache.CacheService
	publisher queue.Publisher
}

func NewOrderService(repo repository.OrderRepository, cache cache.CacheService, publisher queue.Publisher) OrderService {
	return &orderService{
		repo:      repo,
		cache:     cache,
		publisher: publisher,
	}
}

func (s *orderService) CreateOrder(ctx context.Context, req *model.CreateOrderRequest) (*model.Order, error) {
	now := time.Now()
	orderID := uuid.New().String()

	var total float64
	items := make([]model.OrderItem, len(req.Items))
	for i, itemReq := range req.Items {
		itemID := uuid.New().String()
		itemTotal := float64(itemReq.Quantity) * itemReq.Price
		total += itemTotal
		items[i] = model.OrderItem{
			ID:        itemID,
			OrderID:   orderID,
			ProductID: itemReq.ProductID,
			Quantity:  itemReq.Quantity,
			Price:     itemReq.Price,
		}
	}

	order := &model.Order{
		ID:        orderID,
		UserID:    req.UserID,
		Status:    model.StatusPending,
		Items:     items,
		Total:     total,
		CreatedAt: now,
		UpdatedAt: now,
	}

	if err := s.repo.CreateOrder(ctx, order); err != nil {
		return nil, fmt.Errorf("failed to persist order: %w", err)
	}

	if s.cache != nil {
		if err := s.cache.SetOrder(ctx, order, 5*time.Minute); err != nil {
			slog.WarnContext(ctx, "Failed to cache order after creation", "order_id", order.ID, "error", err)
		}
	}

	if s.publisher != nil {
		if err := s.publisher.PublishOrderCreated(ctx, order); err != nil {
			slog.ErrorContext(ctx, "Failed to publish order created event", "order_id", order.ID, "error", err)
			return order, fmt.Errorf("order created but failed to publish event: %w", err)
		}
	}

	telemetry.OrdersCreatedTotal.Inc()
	return order, nil
}

func (s *orderService) GetOrder(ctx context.Context, id string) (*model.Order, error) {
	if s.cache != nil {
		cachedOrder, err := s.cache.GetOrder(ctx, id)
		if err == nil && cachedOrder != nil {
			return cachedOrder, nil
		}
	}

	order, err := s.repo.GetOrder(ctx, id)
	if err != nil {
		return nil, err
	}
	if order == nil {
		return nil, nil
	}

	if s.cache != nil {
		_ = s.cache.SetOrder(ctx, order, 5*time.Minute)
	}

	return order, nil
}

func (s *orderService) ListOrders(ctx context.Context, page, perPage int) ([]model.Order, int, error) {
	return s.repo.ListOrders(ctx, page, perPage)
}

func (s *orderService) CheckHealth(ctx context.Context) map[string]string {
	status := make(map[string]string)

	if err := s.repo.Ping(ctx); err != nil {
		status["mysql"] = fmt.Sprintf("unhealthy: %v", err)
	} else {
		status["mysql"] = "healthy"
	}

	if s.cache != nil {
		if err := s.cache.Ping(ctx); err != nil {
			status["redis"] = fmt.Sprintf("unhealthy: %v", err)
		} else {
			status["redis"] = "healthy"
		}
	} else {
		status["redis"] = "unhealthy: cache unavailable"
	}

	if s.publisher != nil {
		if err := s.publisher.Ping(ctx); err != nil {
			status["rabbitmq"] = fmt.Sprintf("unhealthy: %v", err)
		} else {
			status["rabbitmq"] = "healthy"
		}
	} else {
		status["rabbitmq"] = "unhealthy: publisher unavailable"
	}

	return status
}
