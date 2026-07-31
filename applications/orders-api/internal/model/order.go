package model

import (
	"time"
)

type OrderStatus string

const (
	StatusPending    OrderStatus = "PENDING"
	StatusProcessing OrderStatus = "PROCESSING"
	StatusProcessed  OrderStatus = "PROCESSED"
	StatusFailed     OrderStatus = "FAILED"
)

type Order struct {
	ID        string      `json:"id" db:"id"`
	UserID    string      `json:"user_id" db:"user_id" validate:"required"`
	Status    OrderStatus `json:"status" db:"status"`
	Items     []OrderItem `json:"items" validate:"required,min=1,dive"`
	Total     float64     `json:"total" db:"total"`
	CreatedAt time.Time   `json:"created_at" db:"created_at"`
	UpdatedAt time.Time   `json:"updated_at" db:"updated_at"`
}

type OrderItem struct {
	ID        string  `json:"id,omitempty" db:"id"`
	OrderID   string  `json:"order_id,omitempty" db:"order_id"`
	ProductID string  `json:"product_id" db:"product_id" validate:"required"`
	Quantity  int     `json:"quantity" db:"quantity" validate:"required,min=1"`
	Price     float64 `json:"price" db:"price" validate:"required,gt=0"`
}

type CreateOrderRequest struct {
	UserID string      `json:"user_id" validate:"required"`
	Items  []OrderItem `json:"items" validate:"required,min=1,dive"`
}

type ProblemDetails struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail"`
	Instance string `json:"instance"`
}
