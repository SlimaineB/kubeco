package api

import (
	"net/http"

	"github.com/slim/kubeco/internal/delivery"
)

type deliveryWorkloadsResponse struct {
	Enabled   bool                `json:"enabled"`
	Workloads []delivery.Workload `json:"workloads"`
}

func (s *Server) handleDeliveryWorkloads(w http.ResponseWriter, r *http.Request) {
	if s.delivery == nil || !s.delivery.Enabled() {
		writeJSON(w, http.StatusOK, deliveryWorkloadsResponse{Workloads: []delivery.Workload{}})
		return
	}
	workloads, err := s.delivery.List(r.Context())
	if err != nil {
		if len(workloads) == 0 {
			writeError(w, http.StatusBadGateway, "list delivery workloads", err)
			return
		}
		s.logger.Warn("delivery workload listing partially failed", "err", err)
	}
	writeJSON(w, http.StatusOK, deliveryWorkloadsResponse{Enabled: true, Workloads: workloads})
}
