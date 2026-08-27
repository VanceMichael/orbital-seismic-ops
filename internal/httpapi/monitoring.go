package httpapi

import (
	"encoding/base64"
	"net/http"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func (api *API) armMonitoring(response http.ResponseWriter, request *http.Request) {
	var input struct {
		StationID string `json:"station_id"`
	}
	if err := decodeJSON(request, &input); err != nil {
		writeError(response, request, err)
		return
	}
	run, err := api.services.Monitoring.Arm(request.Context(), request.PathValue("id"), input.StationID)
	if err != nil {
		writeError(response, request, err)
		return
	}
	writeJSON(response, http.StatusCreated, run)
}

func (api *API) ingestObservations(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Owner   string `json:"owner"`
		Version int64  `json:"version"`
		Items   []struct {
			BatchKey     string    `json:"batch_key"`
			Sequence     int64     `json:"sequence"`
			ObservedAt   time.Time `json:"observed_at"`
			PeakVelocity float64   `json:"peak_velocity"`
			Quality      string    `json:"quality"`
			Payload      string    `json:"payload"`
		} `json:"items"`
	}
	if err := decodeJSON(request, &input); err != nil {
		writeError(response, request, err)
		return
	}
	items := make([]domain.Observation, 0, len(input.Items))
	for _, value := range input.Items {
		payload, err := base64.StdEncoding.DecodeString(value.Payload)
		if err != nil {
			writeError(response, request, domain.ErrValidation)
			return
		}
		items = append(items, domain.Observation{BatchKey: value.BatchKey, Sequence: value.Sequence, ObservedAt: value.ObservedAt, PeakVelocity: value.PeakVelocity, Quality: value.Quality, Payload: payload})
	}
	if err := api.services.Monitoring.Ingest(request.Context(), request.PathValue("id"), input.Owner, input.Version, items); err != nil {
		writeError(response, request, err)
		return
	}
	writeJSON(response, http.StatusAccepted, map[string]int{"accepted": len(items)})
}
