package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"github.com/satyvm/atlas/applications/orders-api/internal/model"
	"github.com/satyvm/atlas/applications/orders-api/internal/telemetry"
	"github.com/sony/gobreaker"
)

type CacheService interface {
	GetOrder(ctx context.Context, id string) (*model.Order, error)
	SetOrder(ctx context.Context, order *model.Order, ttl time.Duration) error
	Ping(ctx context.Context) error
	Close() error
}

type redisCache struct {
	client *redis.Client
	cb     *gobreaker.CircuitBreaker
}

func NewRedisCache(addr string, password string) (CacheService, error) {
	client := redis.NewClient(&redis.Options{
		Addr:         addr,
		Password:     password,
		PoolSize:     10,
		MinIdleConns: 5,
		DialTimeout:  5 * time.Second,
		ReadTimeout:  3 * time.Second,
	})
	if err := redisotel.InstrumentTracing(client); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("instrument redis tracing: %w", err)
	}
	if err := redisotel.InstrumentMetrics(client); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("instrument redis metrics: %w", err)
	}

	cbSettings := gobreaker.Settings{
		Name:    "redis-cache",
		Timeout: 10 * time.Second,
		ReadyToTrip: func(counts gobreaker.Counts) bool {
			failureRatio := float64(counts.TotalFailures) / float64(counts.Requests)
			return counts.Requests >= 5 && failureRatio >= 0.5
		},
		OnStateChange: func(name string, from gobreaker.State, to gobreaker.State) {
			slog.Warn("Circuit breaker state changed",
				"name", name,
				"from", from.String(),
				"to", to.String(),
			)
		},
	}

	cb := gobreaker.NewCircuitBreaker(cbSettings)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("failed to ping redis: %w", err)
	}

	return &redisCache{
		client: client,
		cb:     cb,
	}, nil
}

func (c *redisCache) Ping(ctx context.Context) error {
	return c.client.Ping(ctx).Err()
}

func (c *redisCache) Close() error {
	return c.client.Close()
}

func (c *redisCache) GetOrder(ctx context.Context, id string) (*model.Order, error) {
	start := time.Now()
	defer func() {
		telemetry.RedisOperationDuration.WithLabelValues("get_order").Observe(time.Since(start).Seconds())
	}()

	key := fmt.Sprintf("order:%s", id)

	result, err := c.cb.Execute(func() (interface{}, error) {
		val, err := c.client.Get(ctx, key).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) {
				return nil, nil
			}
			return nil, err
		}
		return val, nil
	})

	if err != nil {
		if errors.Is(err, gobreaker.ErrOpenState) || errors.Is(err, gobreaker.ErrTooManyRequests) {
			slog.Warn("Redis circuit breaker active, skipping cache lookup", "error", err)
			telemetry.OrdersCacheMissesTotal.Inc()
			return nil, nil
		}
		return nil, err
	}

	if result == nil {
		telemetry.OrdersCacheMissesTotal.Inc()
		return nil, nil
	}

	valStr, ok := result.(string)
	if !ok || valStr == "" {
		telemetry.OrdersCacheMissesTotal.Inc()
		return nil, nil
	}

	var order model.Order
	if err := json.Unmarshal([]byte(valStr), &order); err != nil {
		return nil, err
	}

	telemetry.OrdersCacheHitsTotal.Inc()
	return &order, nil
}

func (c *redisCache) SetOrder(ctx context.Context, order *model.Order, ttl time.Duration) error {
	start := time.Now()
	defer func() {
		telemetry.RedisOperationDuration.WithLabelValues("set_order").Observe(time.Since(start).Seconds())
	}()

	key := fmt.Sprintf("order:%s", order.ID)
	data, err := json.Marshal(order)
	if err != nil {
		return err
	}

	_, cbErr := c.cb.Execute(func() (interface{}, error) {
		return nil, c.client.Set(ctx, key, data, ttl).Err()
	})

	if cbErr != nil {
		if errors.Is(cbErr, gobreaker.ErrOpenState) || errors.Is(cbErr, gobreaker.ErrTooManyRequests) {
			slog.Warn("Redis circuit breaker active, skipping cache write", "error", cbErr)
			return nil
		}
		return cbErr
	}

	return nil
}
