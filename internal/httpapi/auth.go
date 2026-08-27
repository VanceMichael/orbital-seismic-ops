package httpapi

import (
	"net/http"
	"strings"
)

func (api *API) login(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(request, &input); err != nil {
		writeError(response, request, err)
		return
	}
	result, err := api.services.Auth.Login(request.Context(), input.Email, input.Password)
	if err != nil {
		writeError(response, request, err)
		return
	}
	writeJSON(response, http.StatusCreated, result)
}

func (api *API) logout(response http.ResponseWriter, request *http.Request) {
	token := ""
	parts := strings.Fields(request.Header.Get("Authorization"))
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		token = parts[1]
	}
	if err := api.services.Auth.Logout(request.Context(), token); err != nil {
		writeError(response, request, err)
		return
	}
	response.WriteHeader(http.StatusNoContent)
}
