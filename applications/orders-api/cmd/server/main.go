package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/satyvm/atlas/applications/orders-api/internal/cache"
	"github.com/satyvm/atlas/applications/orders-api/internal/config"
	"github.com/satyvm/atlas/applications/orders-api/internal/handler"
	"github.com/satyvm/atlas/applications/orders-api/internal/queue"
	"github.com/satyvm/atlas/applications/orders-api/internal/repository"
	"github.com/satyvm/atlas/applications/orders-api/internal/service"
	"github.com/satyvm/atlas/applications/orders-api/internal/startup"
	"github.com/satyvm/atlas/applications/orders-api/internal/telemetry"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

var (
	version = "dev"
	commit  = "unknown"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Printf("Failed to load configuration: %v\n", err)
		os.Exit(1)
	}

	logger := telemetry.SetupLogger(cfg.LogLevel, "orders-api", version)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// OTel setup
	shutdownTracer, err := telemetry.InitTracer(ctx, "orders-api", cfg.OTelEndpoint)
	if err != nil {
		logger.Warn("Failed to initialize OpenTelemetry tracer", "error", err)
	} else {
		defer func() {
			_ = shutdownTracer(context.Background())
		}()
	}

	// Initialize MySQL Repository
	repoCtx, repoCancel := context.WithTimeout(ctx, cfg.StartupTimeout)
	repo, err := startup.RetryValue(repoCtx, time.Second, 8*time.Second, func() (repository.OrderRepository, error) {
		return repository.NewMySQLRepository(cfg.MySQLDSN)
	})
	repoCancel()
	if err != nil {
		logger.Error("Failed to connect to MySQL", "error", err)
		os.Exit(1)
	}
	defer func() {
		_ = repo.Close()
	}()

	// Initialize Redis Cache
	redisCtx, redisCancel := context.WithTimeout(ctx, cfg.StartupTimeout)
	redisCache, err := startup.RetryValue(redisCtx, time.Second, 8*time.Second, func() (cache.CacheService, error) {
		return cache.NewRedisCache(cfg.RedisAddr, cfg.RedisPassword)
	})
	redisCancel()
	if err != nil {
		logger.Warn("Failed to connect to Redis cache, running with degraded cache", "error", err)
		redisCache = nil
	} else {
		defer func() {
			_ = redisCache.Close()
		}()
	}

	// Initialize RabbitMQ Publisher
	rabbitCtx, rabbitCancel := context.WithTimeout(ctx, cfg.StartupTimeout)
	rabbitPublisher, err := startup.RetryValue(rabbitCtx, time.Second, 8*time.Second, func() (queue.Publisher, error) {
		return queue.NewRabbitPublisher(cfg.RabbitMQURL)
	})
	rabbitCancel()
	if err != nil {
		logger.Warn("Failed to connect to RabbitMQ, publisher unavailable", "error", err)
		rabbitPublisher = nil
	} else {
		defer func() {
			_ = rabbitPublisher.Close()
		}()
	}

	// Order Service & Handlers
	orderSvc := service.NewOrderService(repo, redisCache, rabbitPublisher)
	orderHnd := handler.NewOrderHandler(orderSvc)
	healthHnd := handler.NewHealthHandler(orderSvc)

	// Router configuration
	r := chi.NewRouter()

	// Global Middlewares
	r.Use(handler.RequestIDMiddleware)
	r.Use(handler.LoggingMiddleware)
	r.Use(handler.MetricsMiddleware)
	r.Use(handler.PanicRecoveryMiddleware)
	r.Use(handler.RateLimitMiddleware(cfg.RateLimitRPS, cfg.RateLimitBurst))

	// Infrastructure Endpoints
	r.Get("/healthz", healthHnd.ShallowHealth)
	r.Get("/readyz", healthHnd.DeepReadiness)
	r.Handle("/metrics", promhttp.Handler())
	r.Get("/api/v1/healthz", healthHnd.ShallowHealth)
	r.Get("/api/v1/readyz", healthHnd.DeepReadiness)

	// API Routes
	r.Route("/api/v1", func(r chi.Router) {
		r.Post("/orders", orderHnd.CreateOrder)
		r.Get("/orders", orderHnd.ListOrders)
		r.Get("/orders/{id}", orderHnd.GetOrder)
	})

	serverAddr := fmt.Sprintf(":%d", cfg.Port)
	srv := &http.Server{
		Addr:              serverAddr,
		Handler:           otelhttp.NewHandler(r, "http.server"),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	logger.Info("starting orders-api server",
		"version", version,
		"commit", commit,
		"listen_addr", serverAddr,
	)

	serverErrors := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrors <- err
		}
	}()

	select {
	case err := <-serverErrors:
		logger.Error("server error encountered", "error", err)
	case <-ctx.Done():
		logger.Info("shutting down orders-api server", "reason", ctx.Err().Error())

		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer shutdownCancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Error("server forced to shutdown", "error", err)
			_ = srv.Close()
		}
	}

	logger.Info("orders-api server stopped cleanly")
}
