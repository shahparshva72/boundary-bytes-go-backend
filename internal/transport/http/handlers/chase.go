package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/shahparshva72/boundary-bytes-go-backend/internal/models"
	chaseservice "github.com/shahparshva72/boundary-bytes-go-backend/internal/service/chase"
)

// maxChaseBodyBytes caps the small JSON bodies the game posts.
const maxChaseBodyBytes = 4 << 10

type createChaseRunRequest struct {
	League string `json:"league"`
}

type chasePickRequest struct {
	Player string `json:"player"`
	Slot   int    `json:"slot"`
	Spin   *int   `json:"spin"`
}

type chaseRerollRequest struct {
	Spin *int `json:"spin"`
}

func GetChaseLeagues(service *chaseservice.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		response, err := service.Leagues(r.Context())
		if err != nil {
			writeChaseError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func CreateChaseRun(service *chaseservice.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request createChaseRunRequest
		if !decodeChaseBody(w, r, &request) {
			return
		}
		run, err := service.CreateRun(r.Context(), request.League)
		writeChaseRun(w, http.StatusCreated, run, err)
	}
}

func GetChaseRun(service *chaseservice.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		run, err := service.GetRun(r.Context(), chi.URLParam(r, "id"))
		writeChaseRun(w, http.StatusOK, run, err)
	}
}

func PickChasePlayer(service *chaseservice.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request chasePickRequest
		if !decodeChaseBody(w, r, &request) {
			return
		}
		run, err := service.Pick(r.Context(), chi.URLParam(r, "id"), request.Player, request.Slot, request.Spin)
		writeChaseRun(w, http.StatusOK, run, err)
	}
}

func RerollChaseSquad(service *chaseservice.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request chaseRerollRequest
		r.Body = http.MaxBytesReader(w, r.Body, maxChaseBodyBytes)
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "Invalid request body")
			return
		}
		run, err := service.Reroll(r.Context(), chi.URLParam(r, "id"), request.Spin)
		writeChaseRun(w, http.StatusOK, run, err)
	}
}

func SubmitChaseRun(service *chaseservice.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		run, err := service.Submit(r.Context(), chi.URLParam(r, "id"))
		writeChaseRun(w, http.StatusOK, run, err)
	}
}

func GetChaseLeaderboard(service *chaseservice.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		var ids []string
		if raw := query.Get("ids"); raw != "" {
			ids = strings.Split(raw, ",")
		}

		response, err := service.Leaderboard(r.Context(), query.Get("league"), query.Get("period"), ids)
		if err != nil {
			writeChaseError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func decodeChaseBody(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxChaseBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(target); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return false
	}
	return true
}

func writeChaseRun(w http.ResponseWriter, status int, run *models.ChaseRunResponse, err error) {
	if err != nil {
		writeChaseError(w, err)
		return
	}
	writeJSON(w, status, run)
}

func writeChaseError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, chaseservice.ErrLeagueNotAvailable),
		errors.Is(err, chaseservice.ErrInvalidPick),
		errors.Is(err, chaseservice.ErrInvalidPeriod):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, chaseservice.ErrRunNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, chaseservice.ErrRunFinished),
		errors.Is(err, chaseservice.ErrRunNotFinished),
		errors.Is(err, chaseservice.ErrAlreadySubmitted),
		errors.Is(err, chaseservice.ErrNoRerolls),
		errors.Is(err, chaseservice.ErrNoOtherSquad),
		errors.Is(err, chaseservice.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	default:
		log.Printf("chase: %v", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong. Please try again.")
	}
}
