// Command chase-calibrate tunes the Chase 300 game. For each league it plays
// drafts through the real game service the way a careful player would, then
// finds the pace at which that player chases 300 at the wanted rate.
//
// It reads matches from the database in .env and keeps its games in memory,
// so it writes nothing. Copy the paces it prints into
// internal/service/chase/settings.go.
//
//	go run ./cmd/chase-calibrate -league IPL,WPL -drafts 2000
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"slices"
	"sort"
	"strings"

	"github.com/shahparshva72/boundary-bytes-go-backend/internal/config"
	"github.com/shahparshva72/boundary-bytes-go-backend/internal/leagues"
	"github.com/shahparshva72/boundary-bytes-go-backend/internal/models"
	"github.com/shahparshva72/boundary-bytes-go-backend/internal/repository/postgres"
	"github.com/shahparshva72/boundary-bytes-go-backend/internal/service/chase"
)

// memoryRuns serves league data from the database and keeps runs in memory.
type memoryRuns struct {
	chase.Repository
	runs map[string]*models.ChaseRunRecord
}

func (m *memoryRuns) CreateChaseRun(_ context.Context, run models.ChaseRunRecord) error {
	m.runs[run.ID] = &run
	return nil
}

func (m *memoryRuns) GetChaseRun(_ context.Context, id string) (*models.ChaseRunRecord, error) {
	run, ok := m.runs[id]
	if !ok {
		return nil, nil
	}
	copied := *run
	return &copied, nil
}

func (m *memoryRuns) UpdateChaseRunState(_ context.Context, id string, version int, state []byte) (bool, error) {
	run, ok := m.runs[id]
	if !ok || run.Version != version || run.Finished {
		return false, nil
	}
	run.State = state
	run.Version++
	return true, nil
}

func (m *memoryRuns) FinishChaseRun(_ context.Context, id string, version int, state, lineup, result []byte, _ models.ChaseRunOutcome) (bool, error) {
	run, ok := m.runs[id]
	if !ok || run.Version != version || run.Finished {
		return false, nil
	}
	run.State, run.Lineup, run.Result = state, lineup, result
	run.Version++
	run.Finished = true
	return true, nil
}

func (m *memoryRuns) DeleteStaleChaseRuns(context.Context, int) error { return nil }

// draftedState is the part of a stored run the calibration needs: the XI.
type draftedState struct {
	Picks []struct {
		Slot int        `json:"slot"`
		Card chase.Card `json:"card"`
	} `json:"picks"`
}

func main() {
	leagueFlag := flag.String("league", "", "comma-separated league codes (default: every Chase 300 league)")
	drafts := flag.Int("drafts", 2000, "drafts to play per league")
	sims := flag.Int("sims", 5, "chases to simulate per draft")
	wanted := flag.Float64("rate", 0.025, "share of the careful player's drafts that should chase 300")
	flag.Parse()

	cfg := config.Load()
	db, err := postgres.New(cfg.DBConnectionURL())
	if err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	defer db.Close()

	var only []string
	if *leagueFlag != "" {
		only = strings.Split(strings.ToUpper(*leagueFlag), ",")
	}

	ctx := context.Background()
	for _, setting := range chase.Settings() {
		if only != nil && !slices.Contains(only, setting.Code) {
			continue
		}
		store := &memoryRuns{Repository: db, runs: make(map[string]*models.ChaseRunRecord)}
		service := chase.New(store, leagues.Default())

		lineups, err := playDrafts(ctx, service, store, setting.Code, *drafts)
		if err != nil {
			log.Printf("%s: %v", setting.Code, err)
			continue
		}

		rng := rand.New(rand.NewPCG(1, 2))
		pace := findPace(lineups, *sims, *wanted, rng)
		atPace := summarize(lineups, *sims, pace, rng)
		current := summarize(lineups, *sims, setting.Pace, rng)
		weak, strong := draftSpread(lineups, pace, rng)
		fmt.Printf("{Code: %q, Pace: %.2f}, // median %d, best 10%% reach %d, chases 300 in %.1f%% (weaker half of drafts %.1f%%, best tenth %.1f%%; current pace %.2f: %.1f%%)\n",
			setting.Code, pace, atPace.median, atPace.top10, 100*atPace.chased, 100*weak, 100*strong, setting.Pace, 100*current.chased)
	}
}

// playDrafts plays whole games and returns each XI in batting order.
func playDrafts(ctx context.Context, service *chase.Service, store *memoryRuns, league string, drafts int) ([][]chase.Card, error) {
	lineups := make([][]chase.Card, 0, drafts)
	for range drafts {
		run, err := service.CreateRun(ctx, league)
		if err != nil {
			return nil, err
		}
		for run.Status == "drafting" {
			player, slot, reroll := choose(run)
			if reroll {
				run, err = service.Reroll(ctx, run.ID, nil)
			} else {
				run, err = service.Pick(ctx, run.ID, player, slot, nil)
			}
			if err != nil {
				return nil, err
			}
		}

		var state draftedState
		if err := json.Unmarshal(store.runs[run.ID].State, &state); err != nil {
			return nil, err
		}
		sort.Slice(state.Picks, func(i, j int) bool { return state.Picks[i].Slot < state.Picks[j].Slot })
		lineup := make([]chase.Card, len(state.Picks))
		for i, pick := range state.Picks {
			lineup[i] = pick.Card
		}
		lineups = append(lineups, lineup)
		delete(store.runs, run.ID)
	}
	return lineups, nil
}

// choose is the careful player: take the fastest scorer on offer, make sure
// the side ends with its five bowlers, and re-roll a squad with nobody good.
func choose(run *models.ChaseRunResponse) (player string, slot int, reroll bool) {
	open := len(run.Lineup) - run.PicksMade
	bowlersNeeded := max(0, run.BowlersRequired-run.Bowlers)
	mustBowl := bowlersNeeded >= open

	best := -1.0
	bestRate := 0.0
	for _, candidate := range run.Offer.Players {
		if len(candidate.EligibleSlots) == 0 || (mustBowl && !candidate.IsBowler) {
			continue
		}
		value := candidate.ChaseStrikeRate
		pickSlot := candidate.EligibleSlots[0]
		if candidate.IsBowler && bowlersNeeded > 0 {
			// A bowler who can bat is worth more than his strike rate, and
			// goes as low in the order as he can.
			value += 20
			pickSlot = candidate.EligibleSlots[len(candidate.EligibleSlots)-1]
		}
		if value > best {
			best, bestRate, player, slot = value, candidate.ChaseStrikeRate, candidate.Player, pickSlot
		}
	}

	if run.RerollsLeft > 0 && (best < 0 || (!mustBowl && bestRate < rerollBelow(run))) {
		return "", 0, true
	}
	if best < 0 {
		// Nobody on offer bowls and there is no re-roll: take the best batter.
		for _, candidate := range run.Offer.Players {
			if len(candidate.EligibleSlots) > 0 && candidate.ChaseStrikeRate > bestRate {
				bestRate, player, slot = candidate.ChaseStrikeRate, candidate.Player, candidate.EligibleSlots[0]
			}
		}
	}
	return player, slot, false
}

// rerollBelow is the strike rate under which the best player of a squad is
// not worth a pick: the median of the squad's eligible players plus a tenth.
func rerollBelow(run *models.ChaseRunResponse) float64 {
	var rates []float64
	for _, candidate := range run.Offer.Players {
		rates = append(rates, candidate.ChaseStrikeRate)
	}
	sort.Float64s(rates)
	return rates[len(rates)/2] * 1.1
}

type summary struct {
	median, top10 int
	chased        float64
}

func summarize(lineups [][]chase.Card, sims int, pace float64, rng *rand.Rand) summary {
	scores := make([]int, 0, len(lineups)*sims)
	chased := 0
	for _, lineup := range lineups {
		for range sims {
			result := chase.Simulate(lineup, pace, rng)
			scores = append(scores, result.Runs)
			if result.Chased {
				chased++
			}
		}
	}
	sort.Ints(scores)
	return summary{
		median: scores[len(scores)/2],
		top10:  scores[len(scores)*9/10],
		chased: float64(chased) / float64(len(scores)),
	}
}

// draftSpread shows how much the draft matters: the chase rate of the weaker
// half of the drafts and of the best tenth, each draft played many times.
func draftSpread(lineups [][]chase.Card, pace float64, rng *rand.Rand) (weak, strong float64) {
	const sims = 60
	rates := make([]float64, len(lineups))
	for i, lineup := range lineups {
		rates[i] = summarize([][]chase.Card{lineup}, sims, pace, rng).chased
	}
	sort.Float64s(rates)
	mean := func(values []float64) float64 {
		total := 0.0
		for _, value := range values {
			total += value
		}
		return total / float64(len(values))
	}
	return mean(rates[:len(rates)/2]), mean(rates[len(rates)*9/10:])
}

// findPace bisects for the pace at which the drafts chase 300 at the wanted
// rate.
func findPace(lineups [][]chase.Card, sims int, wanted float64, rng *rand.Rand) float64 {
	low, high := 1.0, 4.0
	for range 12 {
		mid := (low + high) / 2
		if summarize(lineups, sims, mid, rng).chased < wanted {
			low = mid
		} else {
			high = mid
		}
	}
	return (low + high) / 2
}
