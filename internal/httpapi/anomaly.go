package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func (api *API) listAnomalies(response http.ResponseWriter, request *http.Request) {
	limit := 0
	if raw := request.URL.Query().Get("limit"); raw != "" {
		var err error
		limit, err = strconv.Atoi(raw)
		if err != nil {
			writeError(response, request, domain.ErrValidation)
			return
		}
	}
	page, err := api.services.Anomalies.List(
		request.Context(),
		domain.AnomalyStatus(request.URL.Query().Get("status")),
		domain.Severity(request.URL.Query().Get("severity")),
		request.URL.Query().Get("cursor"),
		limit,
	)
	if err != nil {
		writeError(response, request, err)
		return
	}
	writeJSON(response, http.StatusOK, page)
}

func (api *API) openAnomaly(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Severity domain.Severity `json:"severity"`
		Deadline time.Time       `json:"deadline"`
	}
	if err := decodeJSON(request, &input); err != nil {
		writeError(response, request, err)
		return
	}
	anomaly, err := api.services.Anomalies.Open(request.Context(), request.PathValue("id"), input.Severity, input.Deadline)
	if err != nil {
		writeError(response, request, err)
		return
	}
	writeJSON(response, http.StatusCreated, anomaly)
}

func (api *API) claimAnomaly(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Version int64 `json:"version"`
	}
	if err := decodeJSON(request, &input); err != nil {
		writeError(response, request, err)
		return
	}
	if err := api.services.Anomalies.Claim(request.Context(), request.PathValue("id"), input.Version); err != nil {
		writeError(response, request, err)
		return
	}
	response.WriteHeader(http.StatusNoContent)
}

func (api *API) recordAction(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Version int64  `json:"version"`
		Kind    string `json:"kind"`
		Result  string `json:"result"`
		Notes   string `json:"notes"`
	}
	if err := decodeJSON(request, &input); err != nil {
		writeError(response, request, err)
		return
	}
	anomaly, err := api.services.Anomalies.RecordAction(request.Context(), request.PathValue("id"), input.Kind, input.Result, input.Notes, input.Version)
	if err != nil {
		writeError(response, request, err)
		return
	}
	writeJSON(response, http.StatusOK, anomaly)
}

func (api *API) closeAnomaly(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Version int64 `json:"version"`
	}
	if err := decodeJSON(request, &input); err != nil {
		writeError(response, request, err)
		return
	}
	anomaly, err := api.services.Anomalies.Close(request.Context(), request.PathValue("id"), input.Version)
	if err != nil {
		writeError(response, request, err)
		return
	}
	writeJSON(response, http.StatusOK, anomaly)
}
