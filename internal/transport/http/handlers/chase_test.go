package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/shahparshva72/boundary-bytes-go-backend/internal/leagues"
	"github.com/shahparshva72/boundary-bytes-go-backend/internal/models"
	chaseservice "github.com/shahparshva72/boundary-bytes-go-backend/internal/service/chase"
)

// chaseStore serves twelve made-up IPL squads of one player per batting
// position (positions 7-11 bowl) and keeps runs in memory.
type chaseStore struct {
	runs      map[string]*models.ChaseRunRecord
	outcomes  map[string]models.ChaseRunOutcome
	submitted []string
}

func (s *chaseStore) GetChaseSquads(context.Context, string, int) ([]models.ChaseSquadRef, error) {
	squads := make([]models.ChaseSquadRef, 12)
	for i := range squads {
		squads[i] = models.ChaseSquadRef{League: "IPL", Season: fmt.Sprintf("20%02d", i), Team: "Team", Matches: 14}
	}
	return squads, nil
}

func (s *chaseStore) GetChaseSquadPlayers(_ context.Context, _, season, _ string) ([]models.ChaseSquadPlayer, error) {
	players := make([]models.ChaseSquadPlayer, 11)
	for i := range players {
		position := i + 1
		players[i] = models.ChaseSquadPlayer{
			Player:          fmt.Sprintf("%s #%d", season, position),
			Innings:         10,
			Positions:       []int{position},
			PrimaryPosition: position,
			Balls:           200,
			Runs:            280,
			Dismissals:      8,
			Outcomes:        [6]int{70, 80, 10, 0, 25, 15},
		}
		if position >= 7 {
			players[i].BowlBalls = 240
		}
	}
	return players, nil
}

func (s *chaseStore) GetChaseSeasonBaselines(context.Context, string) (map[string]float64, error) {
	return map[string]float64{}, nil
}

func (s *chaseStore) GetChaseBandProfiles(context.Context, string) ([4]models.ChaseBandProfile, error) {
	band := models.ChaseBandProfile{Balls: 1000, Runs: 1300, Dismissals: 50, Outcomes: [6]int{350, 400, 60, 5, 120, 65}}
	return [4]models.ChaseBandProfile{band, band, band, band}, nil
}

func (s *chaseStore) CreateChaseRun(_ context.Context, run models.ChaseRunRecord) error {
	s.runs[run.ID] = &run
	return nil
}

func (s *chaseStore) GetChaseRun(_ context.Context, id string) (*models.ChaseRunRecord, error) {
	run, ok := s.runs[id]
	if !ok {
		return nil, nil
	}
	copied := *run
	return &copied, nil
}

func (s *chaseStore) UpdateChaseRunState(_ context.Context, id string, version int, state []byte) (bool, error) {
	run := s.runs[id]
	if run.Version != version || run.Finished {
		return false, nil
	}
	run.State = state
	run.Version++
	return true, nil
}

func (s *chaseStore) FinishChaseRun(_ context.Context, id string, version int, state, lineup, result []byte, outcome models.ChaseRunOutcome) (bool, error) {
	run := s.runs[id]
	if run.Version != version || run.Finished {
		return false, nil
	}
	run.State, run.Lineup, run.Result = state, lineup, result
	run.Version++
	run.Finished = true
	s.outcomes[id] = outcome
	return true, nil
}

func (s *chaseStore) SubmitChaseRun(_ context.Context, id string) (bool, error) {
	run := s.runs[id]
	if !run.Finished || run.SubmittedAt != nil {
		return false, nil
	}
	now := time.Now()
	run.SubmittedAt = &now
	s.submitted = append(s.submitted, id)
	return true, nil
}

func (s *chaseStore) GetChaseLeaderboard(_ context.Context, _ string, _, _ int, _ []string) ([]models.ChaseLeaderboardRow, int, error) {
	rows := make([]models.ChaseLeaderboardRow, len(s.submitted))
	for i, id := range s.submitted {
		outcome := s.outcomes[id]
		rows[i] = models.ChaseLeaderboardRow{
			Rank: i + 1, ID: id, Runs: outcome.Runs, Wickets: outcome.Wickets, Balls: outcome.Balls,
			Chased: outcome.Chased, Lineup: s.runs[id].Lineup, SubmittedAt: *s.runs[id].SubmittedAt,
		}
	}
	return rows, len(rows), nil
}

func (s *chaseStore) DeleteStaleChaseRuns(context.Context, int) error { return nil }

// newChaseRouter mounts the game's routes the way the server does.
func newChaseRouter() http.Handler {
	store := &chaseStore{runs: map[string]*models.ChaseRunRecord{}, outcomes: map[string]models.ChaseRunOutcome{}}
	service := chaseservice.New(store, leagues.Default())

	r := chi.NewRouter()
	r.Get("/api/games/chase/leagues", GetChaseLeagues(service))
	r.Get("/api/games/chase/leaderboard", GetChaseLeaderboard(service))
	r.Post("/api/games/chase/runs", CreateChaseRun(service))
	r.Get("/api/games/chase/runs/{id}", GetChaseRun(service))
	r.Post("/api/games/chase/runs/{id}/pick", PickChasePlayer(service))
	r.Post("/api/games/chase/runs/{id}/reroll", RerollChaseSquad(service))
	r.Post("/api/games/chase/runs/{id}/submit", SubmitChaseRun(service))
	return r
}

func chaseRequest(t *testing.T, router http.Handler, method, path, body string) (int, []byte) {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder.Code, recorder.Body.Bytes()
}

func decodeChaseRun(t *testing.T, body []byte) models.ChaseRunResponse {
	t.Helper()
	var run models.ChaseRunResponse
	if err := json.Unmarshal(body, &run); err != nil {
		t.Fatalf("decode run: %v (%s)", err, body)
	}
	return run
}

func TestChaseHandlersRejectBadRequests(t *testing.T) {
	router := newChaseRouter()
	status, body := chaseRequest(t, router, http.MethodPost, "/api/games/chase/runs", `{"league":"IPL"}`)
	if status != http.StatusCreated {
		t.Fatalf("create run: %d %s", status, body)
	}
	run := decodeChaseRun(t, body)
	runPath := "/api/games/chase/runs/" + run.ID
	missing := "/api/games/chase/runs/" + strings.Repeat("0", 32)

	tests := []struct {
		name   string
		method string
		path   string
		body   string
		want   int
	}{
		{name: "a league that is not a franchise league", method: http.MethodPost, path: "/api/games/chase/runs", body: `{"league":"NTB"}`, want: http.StatusBadRequest},
		{name: "a body that is not JSON", method: http.MethodPost, path: "/api/games/chase/runs", body: `league=IPL`, want: http.StatusBadRequest},
		{name: "a body that is too large", method: http.MethodPost, path: "/api/games/chase/runs", body: `{"league":"` + strings.Repeat("x", maxChaseBodyBytes) + `"}`, want: http.StatusBadRequest},
		{name: "a run id that is not an id", method: http.MethodGet, path: "/api/games/chase/runs/nope", want: http.StatusNotFound},
		{name: "a run that does not exist", method: http.MethodGet, path: missing, want: http.StatusNotFound},
		{name: "a pick in a run that does not exist", method: http.MethodPost, path: missing + "/pick", body: `{"player":"x","slot":1}`, want: http.StatusNotFound},
		{name: "a pick with no body", method: http.MethodPost, path: runPath + "/pick", want: http.StatusBadRequest},
		{name: "a re-roll body that is not JSON", method: http.MethodPost, path: runPath + "/reroll", body: `spin`, want: http.StatusBadRequest},
		{name: "a player who is not on offer", method: http.MethodPost, path: runPath + "/pick", body: `{"player":"nobody","slot":1}`, want: http.StatusBadRequest},
		{name: "a position the player never batted in", method: http.MethodPost, path: runPath + "/pick", body: fmt.Sprintf(`{"player":%q,"slot":9}`, run.Offer.Players[0].Player), want: http.StatusBadRequest},
		{name: "submitting before the chase", method: http.MethodPost, path: runPath + "/submit", want: http.StatusConflict},
		{name: "an unknown leaderboard period", method: http.MethodGet, path: "/api/games/chase/leaderboard?league=IPL&period=year", want: http.StatusBadRequest},
		{name: "a leaderboard with no league", method: http.MethodGet, path: "/api/games/chase/leaderboard", want: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, body := chaseRequest(t, router, tt.method, tt.path, tt.body)
			if status != tt.want {
				t.Fatalf("%s %s = %d %s, want %d", tt.method, tt.path, status, body, tt.want)
			}
			var payload map[string]string
			if err := json.Unmarshal(body, &payload); err != nil || payload["error"] == "" {
				t.Fatalf("error body = %s, want {\"error\": ...}", body)
			}
		})
	}
}

func TestChaseHandlersPlayAGame(t *testing.T) {
	router := newChaseRouter()

	status, body := chaseRequest(t, router, http.MethodGet, "/api/games/chase/leagues", "")
	var available models.ChaseLeaguesResponse
	if err := json.Unmarshal(body, &available); err != nil || status != http.StatusOK {
		t.Fatalf("leagues: %d %s", status, body)
	}
	if available.Target != chaseservice.Target || len(available.Data) == 0 || available.Data[0].Code != "IPL" {
		t.Fatalf("leagues = %+v", available)
	}

	status, body = chaseRequest(t, router, http.MethodPost, "/api/games/chase/runs", `{"league":"IPL"}`)
	if status != http.StatusCreated {
		t.Fatalf("create run: %d %s", status, body)
	}
	run := decodeChaseRun(t, body)
	path := "/api/games/chase/runs/" + run.ID

	staleSpin := run.Offer.Spin
	pickBody := func(spin int) string {
		t.Helper()
		for _, player := range run.Offer.Players {
			if len(player.EligibleSlots) > 0 {
				return fmt.Sprintf(`{"player":%q,"slot":%d,"spin":%d}`, player.Player, player.EligibleSlots[0], spin)
			}
		}
		t.Fatalf("no player on offer can be picked: %+v", run.Offer)
		return ""
	}
	status, body = chaseRequest(t, router, http.MethodPost, path+"/pick", pickBody(run.Offer.Spin))
	if status != http.StatusOK {
		t.Fatalf("pick with the current spin: %d %s", status, body)
	}
	run = decodeChaseRun(t, body)

	if status, body = chaseRequest(t, router, http.MethodPost, path+"/pick", pickBody(staleSpin)); status != http.StatusConflict {
		t.Fatalf("pick with a stale spin: %d %s, want 409", status, body)
	}
	staleReroll := fmt.Sprintf(`{"spin":%d}`, staleSpin)
	if status, body = chaseRequest(t, router, http.MethodPost, path+"/reroll", staleReroll); status != http.StatusConflict {
		t.Fatalf("re-roll with a stale spin: %d %s, want 409", status, body)
	}

	status, body = chaseRequest(t, router, http.MethodPost, path+"/reroll", "")
	if status != http.StatusOK {
		t.Fatalf("reroll: %d %s", status, body)
	}
	if run = decodeChaseRun(t, body); run.RerollsLeft != 1 {
		t.Fatalf("RerollsLeft = %d after one re-roll", run.RerollsLeft)
	}

	for run.Status == "drafting" {
		var pick string
		for _, player := range run.Offer.Players {
			if len(player.EligibleSlots) > 0 {
				pick = fmt.Sprintf(`{"player":%q,"slot":%d}`, player.Player, player.EligibleSlots[0])
				break
			}
		}
		status, body = chaseRequest(t, router, http.MethodPost, path+"/pick", pick)
		if status != http.StatusOK {
			t.Fatalf("pick %s: %d %s", pick, status, body)
		}
		run = decodeChaseRun(t, body)
	}
	if run.Result == nil || len(run.Result.Batting) != 11 || run.Offer != nil {
		t.Fatalf("finished run = %+v", run)
	}

	if status, body = chaseRequest(t, router, http.MethodPost, path+"/pick", `{"player":"x","slot":1}`); status != http.StatusConflict {
		t.Fatalf("pick after the chase: %d %s, want 409", status, body)
	}
	if status, body = chaseRequest(t, router, http.MethodPost, path+"/submit", ""); status != http.StatusOK {
		t.Fatalf("submit: %d %s", status, body)
	}
	if submitted := decodeChaseRun(t, body); !submitted.Submitted || submitted.Rank == nil || *submitted.Rank != 1 {
		t.Fatalf("submitted run: submitted=%v rank=%v", submitted.Submitted, submitted.Rank)
	}
	if status, body = chaseRequest(t, router, http.MethodPost, path+"/submit", ""); status != http.StatusConflict {
		t.Fatalf("second submit: %d %s, want 409", status, body)
	}

	status, body = chaseRequest(t, router, http.MethodGet, "/api/games/chase/leaderboard?league=IPL&ids="+run.ID+",junk", "")
	var board models.ChaseLeaderboardResponse
	if err := json.Unmarshal(body, &board); err != nil || status != http.StatusOK {
		t.Fatalf("leaderboard: %d %s", status, body)
	}
	if board.Total != 1 || len(board.Data) != 1 || len(board.Mine) != 1 || board.Data[0].Runs != run.Result.Runs || len(board.Data[0].Lineup) != 11 {
		t.Fatalf("leaderboard = %+v", board)
	}
	// An entry carries the XI and the score, nothing about who played.
	var raw struct {
		Data []map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("decode leaderboard: %v", err)
	}
	allowed := map[string]bool{"rank": true, "id": true, "runs": true, "wickets": true, "balls": true, "overs": true, "chased": true, "lineup": true, "submittedAt": true}
	for field := range raw.Data[0] {
		if !allowed[field] {
			t.Errorf("leaderboard entry has unexpected field %q", field)
		}
	}
}
