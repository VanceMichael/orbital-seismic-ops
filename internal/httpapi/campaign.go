package httpapi

import (
	"net/http"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
)

func (api *API) createCampaign(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Name     string    `json:"name"`
		StartsAt time.Time `json:"starts_at"`
		EndsAt   time.Time `json:"ends_at"`
	}
	if err := decodeJSON(request, &input); err != nil {
		writeError(response, request, err)
		return
	}
	campaign, err := api.services.Campaigns.Create(request.Context(), input.Name, input.StartsAt, input.EndsAt, request.Header.Get("Idempotency-Key"))
	if err != nil {
		writeError(response, request, err)
		return
	}
	writeJSON(response, http.StatusCreated, campaign)
}

func (api *API) transitionCampaign(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Version int64                 `json:"version"`
		Status  domain.CampaignStatus `json:"status"`
	}
	if err := decodeJSON(request, &input); err != nil {
		writeError(response, request, err)
		return
	}
	campaign, err := api.services.Campaigns.Transition(request.Context(), request.PathValue("id"), input.Version, input.Status)
	if err != nil {
		writeError(response, request, err)
		return
	}
	writeJSON(response, http.StatusOK, campaign)
}

func (api *API) scheduleWindow(response http.ResponseWriter, request *http.Request) {
	var input struct {
		PadCode  string    `json:"pad_code"`
		StartsAt time.Time `json:"starts_at"`
		EndsAt   time.Time `json:"ends_at"`
	}
	if err := decodeJSON(request, &input); err != nil {
		writeError(response, request, err)
		return
	}
	window, err := api.services.Campaigns.ScheduleWindow(request.Context(), request.PathValue("id"), input.PadCode, input.StartsAt, input.EndsAt)
	if err != nil {
		writeError(response, request, err)
		return
	}
	writeJSON(response, http.StatusCreated, window)
}
