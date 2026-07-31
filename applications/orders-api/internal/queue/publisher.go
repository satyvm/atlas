package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/satyvm/atlas/applications/orders-api/internal/model"
	"github.com/satyvm/atlas/applications/orders-api/internal/telemetry"
)

type Publisher interface {
	PublishOrderCreated(ctx context.Context, order *model.Order) error
	Ping(ctx context.Context) error
	Close() error
}

type rabbitPublisher struct {
	url      string
	conn     *amqp.Connection
	ch       *amqp.Channel
	confirms chan amqp.Confirmation
	mu       sync.RWMutex
	isClosed bool
}

func NewRabbitPublisher(url string) (Publisher, error) {
	p := &rabbitPublisher{url: url}

	if err := p.connect(); err != nil {
		return nil, err
	}

	go p.handleReconnect()

	return p, nil
}

func (p *rabbitPublisher) connect() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn != nil && !p.conn.IsClosed() {
		_ = p.conn.Close()
	}

	conn, err := amqp.Dial(p.url)
	if err != nil {
		return fmt.Errorf("failed to dial rabbitmq: %w", err)
	}

	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("failed to open rabbitmq channel: %w", err)
	}

	if err := ch.Confirm(false); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return fmt.Errorf("failed to enable publisher confirms: %w", err)
	}

	// Declare DLX and DLQ
	dlxName := "order-created.dlx"
	dlqName := "order-created.dlq"
	if err := ch.ExchangeDeclare(dlxName, "direct", true, false, false, false, nil); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return fmt.Errorf("failed to declare dlx exchange: %w", err)
	}

	if _, err := ch.QueueDeclare(dlqName, true, false, false, false, nil); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return fmt.Errorf("failed to declare dlq queue: %w", err)
	}

	if err := ch.QueueBind(dlqName, dlqName, dlxName, false, nil); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return fmt.Errorf("failed to bind dlq: %w", err)
	}

	// Declare main queue with DLX arguments
	queueArgs := amqp.Table{
		"x-dead-letter-exchange":    dlxName,
		"x-dead-letter-routing-key": dlqName,
	}

	if _, err := ch.QueueDeclare("order-created", true, false, false, false, queueArgs); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return fmt.Errorf("failed to declare main queue: %w", err)
	}

	confirms := ch.NotifyPublish(make(chan amqp.Confirmation, 100))

	p.conn = conn
	p.ch = ch
	p.confirms = confirms

	slog.Info("Successfully connected to RabbitMQ")
	return nil
}

func (p *rabbitPublisher) handleReconnect() {
	backoff := 1 * time.Second
	maxBackoff := 30 * time.Second

	for {
		p.mu.RLock()
		if p.isClosed {
			p.mu.RUnlock()
			return
		}
		connClosed := p.conn == nil || p.conn.IsClosed() || p.ch == nil || p.ch.IsClosed()
		p.mu.RUnlock()

		if connClosed {
			slog.Warn("RabbitMQ connection lost, attempting reconnect...", "backoff", backoff)
			time.Sleep(backoff)
			if err := p.connect(); err != nil {
				slog.Error("RabbitMQ reconnect failed", "error", err)
				backoff *= 2
				if backoff > maxBackoff {
					backoff = maxBackoff
				}
				continue
			}
			backoff = 1 * time.Second
		}
		time.Sleep(5 * time.Second)
	}
}

func (p *rabbitPublisher) Ping(ctx context.Context) error {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.conn == nil || p.conn.IsClosed() || p.ch == nil || p.ch.IsClosed() {
		return fmt.Errorf("rabbitmq channel/connection closed")
	}
	return nil
}

func (p *rabbitPublisher) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.isClosed = true
	if p.ch != nil {
		_ = p.ch.Close()
	}
	if p.conn != nil {
		return p.conn.Close()
	}
	return nil
}

func (p *rabbitPublisher) PublishOrderCreated(ctx context.Context, order *model.Order) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	ch := p.ch
	confirms := p.confirms

	if ch == nil {
		telemetry.RabbitMQPublishErrorsTotal.Inc()
		return fmt.Errorf("rabbitmq channel unavailable")
	}

	body, err := json.Marshal(order)
	if err != nil {
		telemetry.RabbitMQPublishErrorsTotal.Inc()
		return fmt.Errorf("failed to marshal order json: %w", err)
	}

	msg := amqp.Publishing{
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		MessageId:    order.ID,
		Timestamp:    time.Now(),
		Body:         body,
	}

	err = ch.PublishWithContext(ctx,
		"",              // exchange
		"order-created", // routing key
		false,           // mandatory
		false,           // immediate
		msg,
	)

	if err != nil {
		telemetry.RabbitMQPublishErrorsTotal.Inc()
		return fmt.Errorf("failed to publish message: %w", err)
	}

	select {
	case confirm := <-confirms:
		if confirm.Ack {
			telemetry.RabbitMQPublishedTotal.Inc()
			return nil
		}
		telemetry.RabbitMQPublishErrorsTotal.Inc()
		return fmt.Errorf("nack received for message %s", order.ID)
	case <-ctx.Done():
		telemetry.RabbitMQPublishErrorsTotal.Inc()
		return ctx.Err()
	case <-time.After(5 * time.Second):
		telemetry.RabbitMQPublishErrorsTotal.Inc()
		return fmt.Errorf("publish confirmation timeout for message %s", order.ID)
	}
}
