package config

import (
	"time"

	"github.com/caarlos0/env/v11"
)

type Config struct {
	Port            int           `env:"PORT" envDefault:"8080"`
	LogLevel        string        `env:"LOG_LEVEL" envDefault:"info"`
	MySQLDSN        string        `env:"MYSQL_DSN,required"`
	RedisAddr       string        `env:"REDIS_ADDR" envDefault:"redis:6379"`
	RedisPassword   string        `env:"REDIS_PASSWORD,required"`
	RabbitMQURL     string        `env:"RABBITMQ_URL,required"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"30s"`
	StartupTimeout  time.Duration `env:"STARTUP_TIMEOUT" envDefault:"30s"`
	OTelEndpoint    string        `env:"OTEL_EXPORTER_OTLP_ENDPOINT" envDefault:"otel-collector:4317"`
	RateLimitRPS    float64       `env:"RATE_LIMIT_RPS" envDefault:"100"`
	RateLimitBurst  int           `env:"RATE_LIMIT_BURST" envDefault:"200"`
}

func Load() (*Config, error) {
	cfg := &Config{}
	if err := env.Parse(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
