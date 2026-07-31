package handler

import (
	"encoding/json"
	"net/http"

	"github.com/satyvm/atlas/applications/orders-api/internal/service"
)

type HealthHandler struct {
	svc service.OrderService
}

func NewHealthHandler(svc service.OrderService) *HealthHandler {
	return &HealthHandler{svc: svc}
}

func (h *HealthHandler) ShallowHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (h *HealthHandler) DeepReadiness(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	healthStatus := h.svc.CheckHealth(r.Context())
	isHealthy := true
	for _, v := range healthStatus {
		if v != "healthy" {
			isHealthy = false
			break
		}
	}

	response := map[string]interface{}{
		"status":   "ok",
		"services": healthStatus,
	}

	if !isHealthy {
		response["status"] = "unhealthy"
		w.WriteHeader(http.StatusServiceUnavailable)
	} else {
		w.WriteHeader(http.StatusOK)
	}

	_ = json.NewEncoder(w).Encode(response)
}
