package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/slim/kubeco/internal/argocd"
	"github.com/slim/kubeco/internal/config"
	"github.com/slim/kubeco/internal/delivery"
	"github.com/slim/kubeco/internal/metrics"
	"github.com/slim/kubeco/internal/storage/clickhouse"
	"github.com/slim/kubeco/internal/version"
)

type Server struct {
	cfg      config.ServerConfig
	envArgo  config.ArgoCDConfig
	clusters []config.ClusterConfig
	store    *clickhouse.Store
	argo     *argocd.Manager
	delivery *delivery.Service
	logger   *slog.Logger
	mux      *http.ServeMux
	http     *http.Server
}

func New(cfg config.ServerConfig, clusters []config.ClusterConfig, store *clickhouse.Store, argo *argocd.Manager, deliverySvc *delivery.Service, envArgo config.ArgoCDConfig, logger *slog.Logger) *Server {
	s := &Server{
		cfg:      cfg,
		envArgo:  envArgo,
		clusters: clusters,
		store:    store,
		argo:     argo,
		delivery: deliverySvc,
		logger:   logger,
		mux:      http.NewServeMux(),
	}
	s.routes()
	s.http = &http.Server{
		Addr:         cfg.Addr,
		Handler:      s.middleware(s.mux),
		ReadTimeout:  cfg.ReadTimeout.Std(),
		WriteTimeout: cfg.WriteTimeout.Std(),
		IdleTimeout:  cfg.IdleTimeout.Std(),
	}
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /readyz", s.handleReady)
	s.mux.Handle("GET /metrics", promhttp.Handler())

	s.mux.HandleFunc("GET /api/v1/costs", s.handleCosts)
	s.mux.HandleFunc("GET /api/v1/summary", s.handleSummary)
	s.mux.HandleFunc("GET /api/v1/clusters", s.handleClusters)
	s.mux.HandleFunc("GET /api/v1/efficiency", s.handleEfficiency)
	s.mux.HandleFunc("GET /api/v1/assets/nodes", s.handleNodes)
	s.mux.HandleFunc("GET /api/v1/assets/pvs", s.handlePVs)
	s.mux.HandleFunc("GET /api/v1/savings", s.handleSavings)
	s.mux.HandleFunc("GET /api/v1/savings/realized", s.handleRealizedSavings)
	s.mux.HandleFunc("GET /api/v1/recommendations/krr", s.handleKRR)
	s.mux.HandleFunc("GET /api/v1/delivery/workloads", s.handleDeliveryWorkloads)
	s.mux.HandleFunc("GET /api/v1/actions/preview", s.handleActionPreview)
	s.mux.HandleFunc("POST /api/v1/actions/scale", s.handleActionScale)
	s.mux.HandleFunc("POST /api/v1/actions/rightsize", s.handleActionRightsize)
	s.mux.HandleFunc("GET /api/v1/eco", s.handleEco)
	s.mux.HandleFunc("GET /api/v1/labels", s.handleLabelKeys)
	s.mux.HandleFunc("GET /api/v1/label-values", s.handleLabelValues)
	s.mux.HandleFunc("GET /api/v1/filter-values", s.handleFilterValues)
	s.mux.HandleFunc("GET /api/v1/settings/labels", s.handleGetLabelSettings)
	s.mux.HandleFunc("PUT /api/v1/settings/labels", s.handleSaveLabelSettings)
	s.mux.HandleFunc("GET /api/v1/settings/exclusions", s.handleGetExclusionSettings)
	s.mux.HandleFunc("PUT /api/v1/settings/exclusions", s.handleSaveExclusionSettings)
	s.mux.HandleFunc("GET /api/v1/settings/savings", s.handleGetSavingsSettings)
	s.mux.HandleFunc("PUT /api/v1/settings/savings", s.handleSaveSavingsSettings)
	s.mux.HandleFunc("GET /api/v1/admin/overview", s.handleAdminOverview)
	s.mux.HandleFunc("GET /api/v1/admin/argocd", s.handleGetArgoSettings)
	s.mux.HandleFunc("PUT /api/v1/admin/argocd", s.handleSaveArgoSettings)
	s.mux.HandleFunc("POST /api/v1/admin/argocd/test", s.handleTestArgoSettings)
	s.mux.HandleFunc("DELETE /api/v1/admin/argocd", s.handleResetArgoSettings)

	s.mux.HandleFunc("GET /api/v1/settings/schedules", s.handleGetSchedules)
	s.mux.HandleFunc("POST /api/v1/settings/schedules", s.handleSaveSchedule)
	s.mux.HandleFunc("DELETE /api/v1/settings/schedules/{id}", s.handleDeleteSchedule)

	s.mux.HandleFunc("GET /api/v1/budgets", s.handleListBudgets)
	s.mux.HandleFunc("POST /api/v1/budgets", s.handleCreateBudget)
	s.mux.HandleFunc("DELETE /api/v1/budgets/{id}", s.handleDeleteBudget)

	s.mux.HandleFunc("GET /api/v1/alerts", s.handleListAlerts)
	s.mux.HandleFunc("GET /api/v1/history/actions", s.handleListActionAudits)
	s.mux.HandleFunc("GET /api/v1/audit/actions", s.handleListActionAudits)

	s.routesUI()
}

func (s *Server) Run(ctx context.Context) error {
	errCh := make(chan error, 1)
	go func() {
		if err := s.http.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	s.logger.Info("api listening", "addr", s.cfg.Addr)
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return s.http.Shutdown(shutdownCtx)
	case err := <-errCh:
		return err
	}
}

func (s *Server) Shutdown(ctx context.Context) error { return s.http.Shutdown(ctx) }

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": version.String()})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "storage unavailable", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.EnableCORS {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		rec := &statusRecorder{ResponseWriter: w}
		started := time.Now()
		defer func() {
			if rec.status == 0 {
				rec.status = http.StatusOK
			}
			metrics.HTTPRequests.WithLabelValues(r.Method, r.Pattern, http.StatusText(rec.status)).Inc()
			if r.URL.Path != "/healthz" && r.URL.Path != "/readyz" && r.URL.Path != "/metrics" {
				s.logger.Info("http request",
					"method", r.Method,
					"path", r.URL.Path,
					"status", rec.status,
					"duration", time.Since(started).String(),
				)
			}
		}()
		defer func() {
			if v := recover(); v != nil {
				s.logger.Error("panic serving request", "path", r.URL.Path, "panic", v)
				http.Error(rec, "internal server error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(rec, r)
	})
}
