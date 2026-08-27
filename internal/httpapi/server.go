package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/middleware"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
	"github.com/VanceMichael/orbital-seismic-ops/internal/service"
)

type Services struct {
	Auth        *service.AuthService
	Campaigns   *service.CampaignService
	Calibration *service.CalibrationService
	Monitoring  *service.MonitoringService
	Anomalies   *service.AnomalyService
}

type API struct {
	services Services
	store    repository.Store
	logger   *slog.Logger
}

func New(services Services, store repository.Store, logger *slog.Logger) http.Handler {
	api := &API{services: services, store: store, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", api.live)
	mux.HandleFunc("GET /health/ready", api.ready)
	mux.HandleFunc("POST /v1/sessions", api.login)
	mux.HandleFunc("DELETE /v1/sessions/current", api.logout)
	mux.HandleFunc("POST /v1/campaigns", api.createCampaign)
	mux.HandleFunc("POST /v1/campaigns/{id}/transitions", api.transitionCampaign)
	mux.HandleFunc("POST /v1/campaigns/{id}/windows", api.scheduleWindow)
	mux.HandleFunc("POST /v1/stations/{id}/calibrations", api.beginCalibration)
	mux.HandleFunc("POST /v1/calibrations/{id}/complete", api.completeCalibration)
	mux.HandleFunc("POST /v1/windows/{id}/monitoring-runs", api.armMonitoring)
	mux.HandleFunc("POST /v1/monitoring-runs/{id}/observations", api.ingestObservations)
	mux.HandleFunc("POST /v1/observations/{id}/anomalies", api.openAnomaly)
	mux.HandleFunc("GET /v1/anomalies", api.listAnomalies)
	mux.HandleFunc("POST /v1/anomalies/{id}/claim", api.claimAnomaly)
	mux.HandleFunc("POST /v1/anomalies/{id}/actions", api.recordAction)
	mux.HandleFunc("POST /v1/anomalies/{id}/close", api.closeAnomaly)
	public := map[string]bool{"/health/live": true, "/health/ready": true, "/v1/sessions": true}
	return middleware.Chain(mux, middleware.RequestID, middleware.Recover(logger), middleware.Log(logger), middleware.RequireAuth(services.Auth, public))
}

func (api *API) live(response http.ResponseWriter, _ *http.Request) {
	writeJSON(response, http.StatusOK, map[string]string{"status": "alive"})
}

func (api *API) ready(response http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
	defer cancel()
	if err := api.store.Ping(ctx); err != nil {
		writeError(response, request, err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]string{"status": "ready"})
}
