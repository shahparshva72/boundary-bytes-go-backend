package chase

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/shahparshva72/boundary-bytes-go-backend/internal/leagues"
	"github.com/shahparshva72/boundary-bytes-go-backend/internal/models"
)

// fakeRepository serves a made-up IPL of squads x eleven players, one per
// batting position, and keeps runs in memory.
type fakeRepository struct {
	squads    int
	runs      map[string]*models.ChaseRunRecord
	outcomes  map[string]models.ChaseRunOutcome
	submitted []string
	// loseUpdates makes every save fail as if the run had changed.
	loseUpdates bool
}

func newFakeRepository(squads int) *fakeRepository {
	return &fakeRepository{
		squads:   squads,
		runs:     make(map[string]*models.ChaseRunRecord),
		outcomes: make(map[string]models.ChaseRunOutcome),
	}
}

func (f *fakeRepository) GetChaseSquads(_ context.Context, _ string, _ int) ([]models.ChaseSquadRef, error) {
	squads := make([]models.ChaseSquadRef, f.squads)
	for i := range squads {
		squads[i] = models.ChaseSquadRef{League: "IPL", Season: fmt.Sprintf("20%02d", i), Team: "Team", Matches: 14}
	}
	return squads, nil
}

// Players are named "<season> #<position>"; positions 7-11 bowl.
func (f *fakeRepository) GetChaseSquadPlayers(_ context.Context, _, season, _ string) ([]models.ChaseSquadPlayer, error) {
	players := make([]models.ChaseSquadPlayer, lineupSize)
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
			players[i].BowlRuns = 320
			players[i].BowlWickets = 14
		}
	}
	return players, nil
}

func (f *fakeRepository) GetChaseSeasonBaselines(context.Context, string) (map[string]float64, error) {
	return map[string]float64{}, nil
}

func (f *fakeRepository) GetChaseBandProfiles(context.Context, string) ([4]models.ChaseBandProfile, error) {
	band := models.ChaseBandProfile{Balls: 1000, Runs: 1300, Dismissals: 50, Outcomes: [6]int{350, 400, 60, 5, 120, 65}}
	return [4]models.ChaseBandProfile{band, band, band, band}, nil
}

func (f *fakeRepository) CreateChaseRun(_ context.Context, run models.ChaseRunRecord) error {
	f.runs[run.ID] = &run
	return nil
}

func (f *fakeRepository) GetChaseRun(_ context.Context, id string) (*models.ChaseRunRecord, error) {
	run, ok := f.runs[id]
	if !ok {
		return nil, nil
	}
	copied := *run
	return &copied, nil
}

func (f *fakeRepository) UpdateChaseRunState(_ context.Context, id string, version int, state []byte) (bool, error) {
	run := f.runs[id]
	if f.loseUpdates || run.Version != version || run.Finished {
		return false, nil
	}
	run.State = state
	run.Version++
	return true, nil
}

func (f *fakeRepository) FinishChaseRun(_ context.Context, id string, version int, state, lineup, result []byte, outcome models.ChaseRunOutcome) (bool, error) {
	run := f.runs[id]
	if f.loseUpdates || run.Version != version || run.Finished {
		return false, nil
	}
	run.State, run.Lineup, run.Result = state, lineup, result
	run.Version++
	run.Finished = true
	f.outcomes[id] = outcome
	return true, nil
}

func (f *fakeRepository) SubmitChaseRun(_ context.Context, id string) (bool, error) {
	run := f.runs[id]
	if !run.Finished || run.SubmittedAt != nil {
		return false, nil
	}
	now := time.Now()
	run.SubmittedAt = &now
	f.submitted = append(f.submitted, id)
	return true, nil
}

// GetChaseLeaderboard ranks by runs only, which is enough for these tests.
func (f *fakeRepository) GetChaseLeaderboard(_ context.Context, _ string, _, limit int, ids []string) ([]models.ChaseLeaderboardRow, int, error) {
	ranked := slices.Clone(f.submitted)
	sort.SliceStable(ranked, func(i, j int) bool { return f.outcomes[ranked[i]].Runs > f.outcomes[ranked[j]].Runs })

	var rows []models.ChaseLeaderboardRow
	for i, id := range ranked {
		if i+1 > limit && !slices.Contains(ids, id) {
			continue
		}
		outcome := f.outcomes[id]
		rows = append(rows, models.ChaseLeaderboardRow{
			Rank:        i + 1,
			ID:          id,
			Runs:        outcome.Runs,
			Wickets:     outcome.Wickets,
			Balls:       outcome.Balls,
			Chased:      outcome.Chased,
			Lineup:      f.runs[id].Lineup,
			SubmittedAt: *f.runs[id].SubmittedAt,
		})
	}
	return rows, len(ranked), nil
}

func (f *fakeRepository) DeleteStaleChaseRuns(context.Context, int) error { return nil }

func newTestService(t *testing.T, squads int) (*Service, *fakeRepository) {
	t.Helper()
	repository := newFakeRepository(squads)
	service := New(repository, leagues.Default())
	next := 0
	service.newRun = func() (string, int64, error) {
		next++
		return fmt.Sprintf("%032x", next), int64(next), nil
	}
	return service, repository
}

// firstPick is the first player on offer who can be picked, and his slot.
func firstPick(t *testing.T, run *models.ChaseRunResponse) (string, int) {
	t.Helper()
	for _, player := range run.Offer.Players {
		if len(player.EligibleSlots) > 0 {
			return player.Player, player.EligibleSlots[0]
		}
	}
	t.Fatalf("no player on offer can be picked: %+v", run.Offer)
	return "", 0
}

func playToTheEnd(t *testing.T, service *Service, run *models.ChaseRunResponse) *models.ChaseRunResponse {
	t.Helper()
	ctx := context.Background()
	for run.Status == "drafting" {
		player, slot := firstPick(t, run)
		next, err := service.Pick(ctx, run.ID, player, slot, nil)
		if err != nil {
			t.Fatalf("Pick(%q, %d): %v", player, slot, err)
		}
		run = next
	}
	return run
}

func TestCreateRunRejectsLeaguesThatAreNotPlayable(t *testing.T) {
	tests := []struct {
		name   string
		league string
		squads int
	}{
		{name: "a domestic competition", league: "NTB", squads: 20},
		{name: "The Hundred", league: "HND", squads: 20},
		{name: "an unknown league", league: "XYZ", squads: 20},
		{name: "no league", league: "", squads: 20},
		{name: "a franchise league with too few squads", league: "IPL", squads: minLeagueSquads - 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, _ := newTestService(t, tt.squads)
			if _, err := service.CreateRun(context.Background(), tt.league); !errors.Is(err, ErrLeagueNotAvailable) {
				t.Fatalf("CreateRun(%q) error = %v, want ErrLeagueNotAvailable", tt.league, err)
			}
		})
	}
}

func TestDraftElevenPlayersThenChase(t *testing.T) {
	service, repository := newTestService(t, 12)
	ctx := context.Background()

	run, err := service.CreateRun(ctx, "ipl")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if run.League != "IPL" || run.Status != "drafting" || run.Target != Target || run.RerollsLeft != startingRerolls {
		t.Fatalf("new run = %+v", run)
	}
	if run.Offer == nil || len(run.Offer.Players) != lineupSize || len(run.Lineup) != lineupSize {
		t.Fatalf("new run has offer %+v and %d lineup slots", run.Offer, len(run.Lineup))
	}
	if run.Offer.Spin != 1 {
		t.Fatalf("first offer spin = %d, want 1", run.Offer.Spin)
	}

	seenSquads := map[string]bool{}
	for picks := 0; run.Status == "drafting"; picks++ {
		if run.PicksMade != picks {
			t.Fatalf("PicksMade = %d after %d picks", run.PicksMade, picks)
		}
		if seenSquads[run.Offer.Season] {
			t.Fatalf("squad %s offered twice with unseen squads left", run.Offer.Season)
		}
		seenSquads[run.Offer.Season] = true

		player, slot := firstPick(t, run)
		if run, err = service.Pick(ctx, run.ID, player, slot, nil); err != nil {
			t.Fatalf("Pick: %v", err)
		}
		if run.Lineup[slot-1].Player == nil || run.Lineup[slot-1].Player.Player != player {
			t.Fatalf("slot %d holds %+v, want %s", slot, run.Lineup[slot-1].Player, player)
		}
	}

	if run.PicksMade != lineupSize || run.Offer != nil || run.Result == nil {
		t.Fatalf("finished run = %+v", run)
	}
	// Positions 7-11 bowl in every fake squad.
	if run.Bowlers != 5 || run.Result.Bowlers != 5 || run.Result.ScoringPenaltyPct != 0 {
		t.Fatalf("bowlers = %d, result %+v", run.Bowlers, run.Result)
	}
	for i, row := range run.Result.Batting {
		if row.Player != run.Lineup[i].Player.Player {
			t.Fatalf("scorecard row %d is %s, lineup has %s", i+1, row.Player, run.Lineup[i].Player.Player)
		}
	}
	if outcome := repository.outcomes[run.ID]; outcome.Runs != run.Result.Runs || outcome.Chased != run.Result.Chased {
		t.Fatalf("stored outcome %+v differs from result %+v", outcome, run.Result)
	}

	reloaded, err := service.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if reloaded.Status != "finished" || reloaded.Result.Runs != run.Result.Runs {
		t.Fatalf("reloaded run = %+v", reloaded)
	}

	if _, err := service.Pick(ctx, run.ID, "anyone", 1, nil); !errors.Is(err, ErrRunFinished) {
		t.Fatalf("Pick on a finished run: %v, want ErrRunFinished", err)
	}
	if _, err := service.Reroll(ctx, run.ID, nil); !errors.Is(err, ErrRunFinished) {
		t.Fatalf("Reroll on a finished run: %v, want ErrRunFinished", err)
	}
}

func TestPickRejectsWhatTheSquadDoesNotAllow(t *testing.T) {
	service, _ := newTestService(t, 12)
	ctx := context.Background()
	run, err := service.CreateRun(ctx, "IPL")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	opener := run.Offer.Players[0].Player

	tests := []struct {
		name   string
		player string
		slot   int
	}{
		{name: "a player from another squad", player: "1999 #1", slot: 1},
		{name: "a position he never batted in", player: opener, slot: 4},
		{name: "a position that does not exist", player: opener, slot: 12},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := service.Pick(ctx, run.ID, tt.player, tt.slot, nil); !errors.Is(err, ErrInvalidPick) {
				t.Fatalf("Pick(%q, %d) error = %v, want ErrInvalidPick", tt.player, tt.slot, err)
			}
		})
	}

	run, err = service.Pick(ctx, run.ID, opener, 1, nil)
	if err != nil {
		t.Fatalf("Pick: %v", err)
	}
	for _, player := range run.Offer.Players {
		if slices.Contains(player.EligibleSlots, 1) {
			t.Fatalf("%s is offered the filled position 1", player.Player)
		}
	}
	if _, err := service.Pick(ctx, run.ID, run.Offer.Players[0].Player, 1, nil); !errors.Is(err, ErrInvalidPick) {
		t.Fatalf("Pick into a filled position: %v, want ErrInvalidPick", err)
	}
}

func TestRunsThatDoNotExist(t *testing.T) {
	service, _ := newTestService(t, 12)
	for _, id := range []string{"", "nope", "'; DROP TABLE chase_run; --", "00000000000000000000000000000099"} {
		if _, err := service.GetRun(context.Background(), id); !errors.Is(err, ErrRunNotFound) {
			t.Errorf("GetRun(%q) error = %v, want ErrRunNotFound", id, err)
		}
	}
}

func TestRerollOffersAnotherSquadUntilNoneAreLeft(t *testing.T) {
	service, _ := newTestService(t, 12)
	ctx := context.Background()
	run, err := service.CreateRun(ctx, "IPL")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	offered := []string{run.Offer.Season}
	for left := startingRerolls - 1; left >= 0; left-- {
		if run, err = service.Reroll(ctx, run.ID, nil); err != nil {
			t.Fatalf("Reroll: %v", err)
		}
		if run.RerollsLeft != left || run.PicksMade != 0 {
			t.Fatalf("after a re-roll: %d left, %d picks", run.RerollsLeft, run.PicksMade)
		}
		if slices.Contains(offered, run.Offer.Season) {
			t.Fatalf("re-roll offered %s again (%v)", run.Offer.Season, offered)
		}
		offered = append(offered, run.Offer.Season)
	}

	if _, err := service.Reroll(ctx, run.ID, nil); !errors.Is(err, ErrNoRerolls) {
		t.Fatalf("Reroll with none left: %v, want ErrNoRerolls", err)
	}
}

func TestRerollDoesNotOfferTheSameSquadAfterEverySquadWasSeen(t *testing.T) {
	service, _ := newTestService(t, minLeagueSquads)
	ctx := context.Background()
	run, err := service.CreateRun(ctx, "IPL")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	for range minLeagueSquads - 1 {
		player, slot := firstPick(t, run)
		if run, err = service.Pick(ctx, run.ID, player, slot, nil); err != nil {
			t.Fatalf("Pick: %v", err)
		}
	}
	before := run.Offer.Season + "|" + run.Offer.Team
	if run, err = service.Reroll(ctx, run.ID, nil); err != nil {
		t.Fatalf("Reroll: %v", err)
	}
	if after := run.Offer.Season + "|" + run.Offer.Team; after == before {
		t.Fatalf("re-roll offered %s again", after)
	}
}

type oneLegalSquadRepository struct {
	*fakeRepository
}

func (r *oneLegalSquadRepository) GetChaseSquadPlayers(ctx context.Context, league, season, team string) ([]models.ChaseSquadPlayer, error) {
	players, err := r.fakeRepository.GetChaseSquadPlayers(ctx, league, season, team)
	if season != "2000" {
		for i := range players {
			players[i].Positions = nil
		}
	}
	return players, err
}

func TestRerollWithNoOtherSquadIsNotSpent(t *testing.T) {
	repository := &oneLegalSquadRepository{newFakeRepository(minLeagueSquads)}
	service := New(repository, leagues.Default())
	service.newRun = func() (string, int64, error) { return "00000000000000000000000000000001", 1, nil }
	ctx := context.Background()

	run, err := service.CreateRun(ctx, "IPL")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if run.Offer.Season != "2000" {
		t.Fatalf("first offer is %s, want the only legal squad 2000", run.Offer.Season)
	}
	if _, err := service.Reroll(ctx, run.ID, nil); !errors.Is(err, ErrNoOtherSquad) {
		t.Fatalf("Reroll error = %v, want ErrNoOtherSquad", err)
	}

	reloaded, err := service.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if reloaded.RerollsLeft != startingRerolls || reloaded.Offer.Spin != run.Offer.Spin {
		t.Fatalf("after failed re-roll: rerolls %d, spin %d (started at %d)", reloaded.RerollsLeft, reloaded.Offer.Spin, run.Offer.Spin)
	}
}

func TestStaleSpinIsAConflict(t *testing.T) {
	service, _ := newTestService(t, 12)
	ctx := context.Background()
	run, err := service.CreateRun(ctx, "IPL")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	stale := run.Offer.Spin
	current := run.Offer.Spin
	if run, err = service.Reroll(ctx, run.ID, &current); err != nil {
		t.Fatalf("Reroll: %v", err)
	}
	player, slot := firstPick(t, run)
	if _, err := service.Pick(ctx, run.ID, player, slot, &stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("Pick with a stale spin: %v, want ErrConflict", err)
	}
	current = run.Offer.Spin
	if _, err := service.Pick(ctx, run.ID, player, slot, &current); err != nil {
		t.Fatalf("Pick with the current spin: %v", err)
	}

	run, err = service.CreateRun(ctx, "IPL")
	if err != nil {
		t.Fatalf("second CreateRun: %v", err)
	}
	stale = run.Offer.Spin
	current = run.Offer.Spin
	player, slot = firstPick(t, run)
	if run, err = service.Pick(ctx, run.ID, player, slot, &current); err != nil {
		t.Fatalf("Pick before Reroll: %v", err)
	}
	if _, err := service.Reroll(ctx, run.ID, &stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("Reroll with a stale spin: %v, want ErrConflict", err)
	}
	current = run.Offer.Spin
	if _, err := service.Reroll(ctx, run.ID, &current); err != nil {
		t.Fatalf("Reroll with the current spin: %v", err)
	}
}

func TestAStaleSaveIsAConflict(t *testing.T) {
	service, repository := newTestService(t, 12)
	ctx := context.Background()
	run, err := service.CreateRun(ctx, "IPL")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	repository.loseUpdates = true
	player, slot := firstPick(t, run)
	if _, err := service.Pick(ctx, run.ID, player, slot, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("Pick error = %v, want ErrConflict", err)
	}
	if _, err := service.Reroll(ctx, run.ID, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("Reroll error = %v, want ErrConflict", err)
	}
}

func TestSubmitAndLeaderboard(t *testing.T) {
	service, _ := newTestService(t, 12)
	ctx := context.Background()

	drafting, err := service.CreateRun(ctx, "IPL")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if _, err := service.Submit(ctx, drafting.ID); !errors.Is(err, ErrRunNotFinished) {
		t.Fatalf("Submit before the chase: %v, want ErrRunNotFinished", err)
	}

	var finished []*models.ChaseRunResponse
	for range 3 {
		run, err := service.CreateRun(ctx, "IPL")
		if err != nil {
			t.Fatalf("CreateRun: %v", err)
		}
		finished = append(finished, playToTheEnd(t, service, run))
	}
	if finished[0].Submitted || finished[0].Rank != nil {
		t.Fatalf("an unsubmitted run has submitted=%v rank=%v", finished[0].Submitted, finished[0].Rank)
	}

	for _, run := range finished[:2] {
		submitted, err := service.Submit(ctx, run.ID)
		if err != nil {
			t.Fatalf("Submit: %v", err)
		}
		if !submitted.Submitted || submitted.Rank == nil {
			t.Fatalf("submitted run has submitted=%v rank=%v", submitted.Submitted, submitted.Rank)
		}
	}
	if _, err := service.Submit(ctx, finished[0].ID); !errors.Is(err, ErrAlreadySubmitted) {
		t.Fatalf("Submit twice: %v, want ErrAlreadySubmitted", err)
	}

	board, err := service.Leaderboard(ctx, "IPL", "", []string{finished[1].ID, finished[2].ID, "not-an-id"})
	if err != nil {
		t.Fatalf("Leaderboard: %v", err)
	}
	if board.Period != "all" || board.Total != 2 || len(board.Data) != 2 {
		t.Fatalf("leaderboard = %+v", board)
	}
	if board.Data[0].Runs < board.Data[1].Runs || board.Data[0].Rank != 1 {
		t.Fatalf("leaderboard is not ranked: %+v", board.Data)
	}
	// Only the submitted one of the two tracked runs is on the board.
	if len(board.Mine) != 1 || board.Mine[0].ID != finished[1].ID {
		t.Fatalf("Mine = %+v, want only %s", board.Mine, finished[1].ID)
	}
	entry := board.Data[0]
	if len(entry.Lineup) != lineupSize || entry.Lineup[0].Slot != 1 || entry.Lineup[0].Team != "Team" || entry.Lineup[0].Season == "" {
		t.Fatalf("entry lineup = %+v", entry.Lineup)
	}

	if _, err := service.Leaderboard(ctx, "IPL", "year", nil); !errors.Is(err, ErrInvalidPeriod) {
		t.Fatalf("Leaderboard(period=year): %v, want ErrInvalidPeriod", err)
	}
	if _, err := service.Leaderboard(ctx, "NTB", "all", nil); !errors.Is(err, ErrLeagueNotAvailable) {
		t.Fatalf("Leaderboard(NTB): %v, want ErrLeagueNotAvailable", err)
	}
}

func TestTheWheelOnlyLandsOnSquadsWithAPick(t *testing.T) {
	// With eleven squads of one player per position, the last open position
	// can only be filled by players who bat there: every offer must have one.
	service, _ := newTestService(t, 11)
	run, err := service.CreateRun(context.Background(), "IPL")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	finished := playToTheEnd(t, service, run)

	names := map[string]bool{}
	for _, slot := range finished.Lineup {
		if slot.Player == nil {
			t.Fatalf("position %d is empty", slot.Slot)
		}
		if names[slot.Player.Player] {
			t.Fatalf("%s is in the XI twice", slot.Player.Player)
		}
		names[slot.Player.Player] = true
	}
}
