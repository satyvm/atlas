package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"
	"github.com/satyvm/atlas/applications/orders-api/internal/model"
	"github.com/satyvm/atlas/applications/orders-api/internal/service"
)

type OrderHandler struct {
	svc      service.OrderService
	validate *validator.Validate
}

func NewOrderHandler(svc service.OrderService) *OrderHandler {
	return &OrderHandler{
		svc:      svc,
		validate: validator.New(),
	}
}

func respondProblem(w http.ResponseWriter, r *http.Request, status int, title, detail, problemType string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)

	if problemType == "" {
		problemType = "https://atlas.example.com/errors/general"
	}

	problem := model.ProblemDetails{
		Type:     problemType,
		Title:    title,
		Status:   status,
		Detail:   detail,
		Instance: r.URL.Path,
	}

	_ = json.NewEncoder(w).Encode(problem)
}

func (h *OrderHandler) CreateOrder(w http.ResponseWriter, r *http.Request) {
	var req model.CreateOrderRequest
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		respondProblem(w, r, http.StatusUnprocessableEntity, "Malformed JSON", "Failed to parse request body JSON", "https://atlas.example.com/errors/validation")
		return
	}

	if err := h.validate.Struct(&req); err != nil {
		var valErrs validator.ValidationErrors
		detail := err.Error()
		if errors.As(err, &valErrs) {
			detail = "Validation failed: " + valErrs.Error()
		}
		respondProblem(w, r, http.StatusUnprocessableEntity, "Validation Error", detail, "https://atlas.example.com/errors/validation")
		return
	}

	order, err := h.svc.CreateOrder(r.Context(), &req)
	if err != nil {
		respondProblem(w, r, http.StatusInternalServerError, "Internal Server Error", err.Error(), "https://atlas.example.com/errors/internal")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(order)
}

func (h *OrderHandler) GetOrder(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		respondProblem(w, r, http.StatusBadRequest, "Invalid Request", "Order ID parameter is required", "https://atlas.example.com/errors/invalid-param")
		return
	}

	order, err := h.svc.GetOrder(r.Context(), id)
	if err != nil {
		respondProblem(w, r, http.StatusInternalServerError, "Internal Server Error", err.Error(), "https://atlas.example.com/errors/internal")
		return
	}

	if order == nil {
		respondProblem(w, r, http.StatusNotFound, "Order Not Found", "No order found with the provided ID", "https://atlas.example.com/errors/not-found")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(order)
}

func (h *OrderHandler) ListOrders(w http.ResponseWriter, r *http.Request) {
	pageStr := r.URL.Query().Get("page")
	perPageStr := r.URL.Query().Get("per_page")

	page := 1
	if pageStr != "" {
		if p, err := strconv.Atoi(pageStr); err == nil && p > 0 {
			page = p
		}
	}

	perPage := 20
	if perPageStr != "" {
		if pp, err := strconv.Atoi(perPageStr); err == nil && pp > 0 {
			perPage = pp
		}
	}

	orders, total, err := h.svc.ListOrders(r.Context(), page, perPage)
	if err != nil {
		respondProblem(w, r, http.StatusInternalServerError, "Internal Server Error", err.Error(), "https://atlas.example.com/errors/internal")
		return
	}

	if orders == nil {
		orders = []model.Order{}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"data":     orders,
		"total":    total,
		"page":     page,
		"per_page": perPage,
	})
}
