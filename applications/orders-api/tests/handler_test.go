package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/satyvm/atlas/applications/orders-api/internal/handler"
	"github.com/satyvm/atlas/applications/orders-api/internal/model"
)

type mockOrderService struct {
	createOrderFunc func(ctx context.Context, req *model.CreateOrderRequest) (*model.Order, error)
	getOrderFunc    func(ctx context.Context, id string) (*model.Order, error)
	listOrdersFunc  func(ctx context.Context, page, perPage int) ([]model.Order, int, error)
	checkHealthFunc func(ctx context.Context) map[string]string
}

func (m *mockOrderService) CreateOrder(ctx context.Context, req *model.CreateOrderRequest) (*model.Order, error) {
	if m.createOrderFunc != nil {
		return m.createOrderFunc(ctx, req)
	}
	return nil, nil
}

func (m *mockOrderService) GetOrder(ctx context.Context, id string) (*model.Order, error) {
	if m.getOrderFunc != nil {
		return m.getOrderFunc(ctx, id)
	}
	return nil, nil
}

func (m *mockOrderService) ListOrders(ctx context.Context, page, perPage int) ([]model.Order, int, error) {
	if m.listOrdersFunc != nil {
		return m.listOrdersFunc(ctx, page, perPage)
	}
	return []model.Order{}, 0, nil
}

func (m *mockOrderService) CheckHealth(ctx context.Context) map[string]string {
	if m.checkHealthFunc != nil {
		return m.checkHealthFunc(ctx)
	}
	return map[string]string{"mysql": "healthy", "redis": "healthy", "rabbitmq": "healthy"}
}

func TestHealthHandler(t *testing.T) {
	mockSvc := &mockOrderService{}
	hnd := handler.NewHealthHandler(mockSvc)

	t.Run("ShallowHealth returns 200 OK", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/healthz", nil)
		rec := httptest.NewRecorder()

		hnd.ShallowHealth(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("DeepReadiness returns 200 when all healthy", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/readyz", nil)
		rec := httptest.NewRecorder()

		hnd.DeepReadiness(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("DeepReadiness returns 503 when a dependency fails", func(t *testing.T) {
		unhealthy := handler.NewHealthHandler(&mockOrderService{checkHealthFunc: func(context.Context) map[string]string {
			return map[string]string{"mysql": "unhealthy: timeout"}
		}})
		req := httptest.NewRequest("GET", "/readyz", nil)
		rec := httptest.NewRecorder()
		unhealthy.DeepReadiness(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d", rec.Code)
		}
	})
}

func TestCreateOrderValidation(t *testing.T) {
	mockSvc := &mockOrderService{}
	hnd := handler.NewOrderHandler(mockSvc)

	t.Run("Returns 422 for missing user_id", func(t *testing.T) {
		payload := map[string]interface{}{
			"items": []map[string]interface{}{
				{"product_id": "prod-1", "quantity": 1, "price": 10.0},
			},
		}
		body, _ := json.Marshal(payload)
		req := httptest.NewRequest("POST", "/api/v1/orders", bytes.NewBuffer(body))
		rec := httptest.NewRecorder()

		hnd.CreateOrder(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("expected status 422, got %d", rec.Code)
		}
	})
}

func TestOrderHandlersSuccessAndErrors(t *testing.T) {
	created := &model.Order{ID: "order-1", UserID: "user-1", Status: model.StatusPending}
	svc := &mockOrderService{
		createOrderFunc: func(context.Context, *model.CreateOrderRequest) (*model.Order, error) { return created, nil },
		getOrderFunc:    func(context.Context, string) (*model.Order, error) { return created, nil },
		listOrdersFunc:  func(context.Context, int, int) ([]model.Order, int, error) { return []model.Order{*created}, 1, nil },
	}
	hnd := handler.NewOrderHandler(svc)

	body := bytes.NewBufferString(`{"user_id":"user-1","items":[{"product_id":"p1","quantity":1,"price":2}]}`)
	rec := httptest.NewRecorder()
	hnd.CreateOrder(rec, httptest.NewRequest(http.MethodPost, "/api/v1/orders", body))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rec.Code)
	}

	router := chi.NewRouter()
	router.Get("/api/v1/orders/{id}", hnd.GetOrder)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/orders/order-1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	hnd.ListOrders(rec, httptest.NewRequest(http.MethodGet, "/api/v1/orders?page=2&per_page=5", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	errSvc := &mockOrderService{
		createOrderFunc: func(context.Context, *model.CreateOrderRequest) (*model.Order, error) {
			return nil, errors.New("create")
		},
		getOrderFunc:   func(context.Context, string) (*model.Order, error) { return nil, errors.New("get") },
		listOrdersFunc: func(context.Context, int, int) ([]model.Order, int, error) { return nil, 0, errors.New("list") },
	}
	errHandler := handler.NewOrderHandler(errSvc)
	body = bytes.NewBufferString(`{"user_id":"user-1","items":[{"product_id":"p1","quantity":1,"price":2}]}`)
	rec = httptest.NewRecorder()
	errHandler.CreateOrder(rec, httptest.NewRequest(http.MethodPost, "/api/v1/orders", body))
	if rec.Code != http.StatusInternalServerError {
		t.Fatal("expected create error")
	}

	router = chi.NewRouter()
	router.Get("/api/v1/orders/{id}", errHandler.GetOrder)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/orders/order-1", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatal("expected get error")
	}

	rec = httptest.NewRecorder()
	errHandler.ListOrders(rec, httptest.NewRequest(http.MethodGet, "/api/v1/orders", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatal("expected list error")
	}
}

func TestMiddlewareChain(t *testing.T) {
	terminal := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	wrapped := handler.RequestIDMiddleware(handler.LoggingMiddleware(handler.MetricsMiddleware(terminal)))
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Request-ID", "known-id")
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted || rec.Header().Get("X-Request-ID") != "known-id" {
		t.Fatal("middleware did not preserve request ID or status")
	}

	recovery := handler.PanicRecoveryMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))
	rec = httptest.NewRecorder()
	recovery.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatal("expected recovered panic")
	}

	limited := handler.RateLimitMiddleware(0, 0)(terminal)
	rec = httptest.NewRecorder()
	limited.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/limited", nil))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatal("expected rate limit response")
	}
}

func TestGetOrderNotFound(t *testing.T) {
	mockSvc := &mockOrderService{
		getOrderFunc: func(ctx context.Context, id string) (*model.Order, error) {
			return nil, nil
		},
	}
	hnd := handler.NewOrderHandler(mockSvc)

	r := chi.NewRouter()
	r.Get("/api/v1/orders/{id}", hnd.GetOrder)

	req := httptest.NewRequest("GET", "/api/v1/orders/non-existent", nil)
	rec := httptest.NewRecorder()

	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected status 404, got %d", rec.Code)
	}
}
