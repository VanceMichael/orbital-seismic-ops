package httpapi

import (
	"net/http"
	"time"

	"github.com/VanceMichael/orbital-seismic-ops/internal/domain"
	"github.com/VanceMichael/orbital-seismic-ops/internal/repository"
)

func (api *API) beginCalibration(response http.ResponseWriter, request *http.Request) {
	run, err := api.services.Calibration.Begin(request.Context(), request.PathValue("id"))
	if err != nil {
		writeError(response, request, err)
		return
	}
	writeJSON(response, http.StatusCreated, run)
}

func (api *API) completeCalibration(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Passed        bool   `json:"passed"`
		Report        string `json:"report"`
		ValidityHours int    `json:"validity_hours"`
	}
	if err := decodeJSON(request, &input); err != nil {
		writeError(response, request, err)
		return
	}
	var run domain.CalibrationRun
	err := api.store.Read(request.Context(), func(tx repository.Tx) error {
		var err error
		run, err = tx.CalibrationRun(request.Context(), request.PathValue("id"))
		return err
	})
	if err != nil {
		writeError(response, request, err)
		return
	}
	station, err := api.services.Calibration.Complete(request.Context(), run, input.Passed, input.Report, time.Duration(input.ValidityHours)*time.Hour)
	if err != nil {
		writeError(response, request, err)
		return
	}
	writeJSON(response, http.StatusOK, station)
}
