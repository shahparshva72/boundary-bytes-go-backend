package chase

import (
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/shahparshva72/boundary-bytes-go-backend/internal/leagues"
	"github.com/shahparshva72/boundary-bytes-go-backend/internal/models"
)

var (
	ErrLeagueNotAvailable = errors.New("Chase 300 isn't available for this league.")
	ErrRunNotFound        = errors.New("This game no longer exists. Start a new one.")
	ErrRunFinished        = errors.New("This game is already finished.")
	ErrRunNotFinished     = errors.New("Finish the chase before submitting it.")
	ErrAlreadySubmitted   = errors.New("This team is already on the leaderboard.")
	ErrInvalidPick        = errors.New("That pick isn't allowed")
	ErrNoRerolls          = errors.New("You have no re-rolls left.")
	ErrConflict           = errors.New("This game was changed somewhere else, so it has been reloaded. Try again.")
	ErrInvalidPeriod      = errors.New("Period must be all, week or today.")
	ErrNoSquadAvailable   = errors.New("no squad has a player for the open positions")
	ErrNoOtherSquad       = errors.New("No other squad has a player for your open positions.")
)

const (
	// squadsTTL and cardsTTL are how long league data is kept in memory; it
	// only changes when the parser loads new matches.
	squadsTTL = 30 * time.Minute
	cardsTTL  = time.Hour

	// staleRunSeconds is how long a run that was never submitted is kept.
	staleRunSeconds = 2 * 24 * 60 * 60

	leaderboardLimit = 50
	maxTrackedRuns   = 25
	// simulationStream separates the chase's random numbers from the spins',
	// which use the spin number as their stream.
	simulationStream = 1 << 32
)

var runIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

var leaderboardPeriods = map[string]int{
	"all":   0,
	"week":  7 * 24 * 60 * 60,
	"today": 24 * 60 * 60,
}

type Repository interface {
	GetChaseSquads(ctx context.Context, league string, minMatches int) ([]models.ChaseSquadRef, error)
	GetChaseSquadPlayers(ctx context.Context, league, season, team string) ([]models.ChaseSquadPlayer, error)
	GetChaseSeasonBaselines(ctx context.Context, league string) (map[string]float64, error)
	GetChaseBandProfiles(ctx context.Context, league string) ([4]models.ChaseBandProfile, error)
	CreateChaseRun(ctx context.Context, run models.ChaseRunRecord) error
	GetChaseRun(ctx context.Context, id string) (*models.ChaseRunRecord, error)
	UpdateChaseRunState(ctx context.Context, id string, version int, state []byte) (bool, error)
	FinishChaseRun(ctx context.Context, id string, version int, state, lineup, result []byte, outcome models.ChaseRunOutcome) (bool, error)
	SubmitChaseRun(ctx context.Context, id string) (bool, error)
	GetChaseLeaderboard(ctx context.Context, league string, sinceSeconds, limit int, ids []string) ([]models.ChaseLeaderboardRow, int, error)
	DeleteStaleChaseRuns(ctx context.Context, maxAgeSeconds int) error
}

// leagueRatings is what rating a league's players needs.
type leagueRatings struct {
	baselines map[string]float64
	profile   leagueProfile
}

type Service struct {
	repository Repository
	registry   *leagues.Registry
	// newRun returns the id and seed of a new run.
	newRun func() (string, int64, error)

	squads  *ttlCache[map[string][]models.ChaseSquadRef]
	ratings *ttlCache[leagueRatings]
	cards   *ttlCache[[]Card]
}

func New(repository Repository, registry *leagues.Registry) *Service {
	return &Service{
		repository: repository,
		registry:   registry,
		newRun:     randomRun,
		squads:     newTTLCache[map[string][]models.ChaseSquadRef](squadsTTL, time.Now),
		ratings:    newTTLCache[leagueRatings](cardsTTL, time.Now),
		cards:      newTTLCache[[]Card](cardsTTL, time.Now),
	}
}

func randomRun() (string, int64, error) {
	buffer := make([]byte, 24)
	if _, err := crand.Read(buffer); err != nil {
		return "", 0, fmt.Errorf("generate run id: %w", err)
	}
	return hex.EncodeToString(buffer[:16]), int64(binary.LittleEndian.Uint64(buffer[16:])), nil
}

// runState is the draft of a run, stored as JSON.
type runState struct {
	// Spins is how many squads have been offered.
	Spins       int `json:"spins"`
	RerollsLeft int `json:"rerollsLeft"`
	// Seen are the squads offered so far; the wheel avoids repeating them.
	Seen  []string `json:"seen"`
	Offer *offer   `json:"offer,omitempty"`
	Picks []pick   `json:"picks"`
}

type offer struct {
	Season  string `json:"season"`
	Team    string `json:"team"`
	Players []Card `json:"players"`
}

type pick struct {
	Slot   int    `json:"slot"`
	Season string `json:"season"`
	Team   string `json:"team"`
	Card   Card   `json:"card"`
}

func squadKey(season, team string) string {
	return season + "|" + team
}

// eligibleSlots are the open batting positions card can take: where he batted
// for that team that season. A player already in the XI has none.
func (st *runState) eligibleSlots(card Card) []int {
	taken := make(map[int]bool, len(st.Picks))
	for _, p := range st.Picks {
		if p.Card.Player == card.Player {
			return []int{}
		}
		taken[p.Slot] = true
	}

	slots := []int{}
	for _, position := range card.Positions {
		if position >= 1 && position <= lineupSize && !taken[position] {
			slots = append(slots, position)
		}
	}
	return slots
}

func (st *runState) hasPick(cards []Card) bool {
	for _, card := range cards {
		if len(st.eligibleSlots(card)) > 0 {
			return true
		}
	}
	return false
}

// lineup is the XI in batting order.
func (st *runState) lineup() []pick {
	picks := slices.Clone(st.Picks)
	sort.Slice(picks, func(i, j int) bool { return picks[i].Slot < picks[j].Slot })
	return picks
}

// playableSetting returns the league's setting when the game can be played in
// it: it is a visible league with enough squads.
func (s *Service) playableSetting(ctx context.Context, code string) (LeagueSetting, error) {
	setting, ok := settingFor(strings.ToUpper(strings.TrimSpace(code)))
	if !ok || !s.registry.IsVisible(setting.Code) {
		return LeagueSetting{}, ErrLeagueNotAvailable
	}
	squads, err := s.Squads(ctx, setting.Code)
	if err != nil {
		return LeagueSetting{}, err
	}
	if len(squads) < minLeagueSquads {
		return LeagueSetting{}, ErrLeagueNotAvailable
	}
	return setting, nil
}

// Squads returns the squads the wheel can land on for a league.
func (s *Service) Squads(ctx context.Context, league string) ([]models.ChaseSquadRef, error) {
	byLeague, err := s.squads.get("all", func() (map[string][]models.ChaseSquadRef, error) {
		codes := make([]string, 0, len(leagueSettings))
		for _, setting := range leagueSettings {
			codes = append(codes, setting.Code)
		}
		squads, err := s.repository.GetChaseSquads(ctx, strings.Join(codes, ","), minSquadMatches)
		if err != nil {
			return nil, fmt.Errorf("load squads: %w", err)
		}
		grouped := make(map[string][]models.ChaseSquadRef)
		for _, squad := range squads {
			grouped[squad.League] = append(grouped[squad.League], squad)
		}
		return grouped, nil
	})
	if err != nil {
		return nil, err
	}
	return byLeague[league], nil
}

// SquadCards returns the rated players of a squad. The slice is shared: do
// not change it.
func (s *Service) SquadCards(ctx context.Context, squad models.ChaseSquadRef) ([]Card, error) {
	key := squad.League + "|" + squadKey(squad.Season, squad.Team)
	return s.cards.get(key, func() ([]Card, error) {
		ratings, err := s.ratings.get(squad.League, func() (leagueRatings, error) {
			baselines, err := s.repository.GetChaseSeasonBaselines(ctx, squad.League)
			if err != nil {
				return leagueRatings{}, fmt.Errorf("load season baselines: %w", err)
			}
			bands, err := s.repository.GetChaseBandProfiles(ctx, squad.League)
			if err != nil {
				return leagueRatings{}, fmt.Errorf("load league profile: %w", err)
			}
			return leagueRatings{baselines: baselines, profile: newLeagueProfile(bands)}, nil
		})
		if err != nil {
			return nil, err
		}

		players, err := s.repository.GetChaseSquadPlayers(ctx, squad.League, squad.Season, squad.Team)
		if err != nil {
			return nil, fmt.Errorf("load squad: %w", err)
		}

		baseline, ok := ratings.baselines[squad.Season]
		if !ok || baseline <= 0 {
			baseline = ratings.profile.runsPerBall
		}
		cards := make([]Card, 0, len(players))
		for _, player := range players {
			cards = append(cards, newCard(player, squad.Matches, baseline, ratings.profile))
		}
		return cards, nil
	})
}

// Leagues lists the leagues the game can be played in.
func (s *Service) Leagues(ctx context.Context) (models.ChaseLeaguesResponse, error) {
	response := models.ChaseLeaguesResponse{
		Target:          Target,
		BowlersRequired: BowlersRequired,
		Data:            []models.ChaseLeague{},
	}
	for _, setting := range leagueSettings {
		league, ok := s.registry.Get(setting.Code)
		if !ok || !league.Visible {
			continue
		}
		squads, err := s.Squads(ctx, setting.Code)
		if err != nil {
			return response, err
		}
		if len(squads) < minLeagueSquads {
			continue
		}
		// Squads are ordered by season.
		response.Data = append(response.Data, models.ChaseLeague{
			Code:        league.Code,
			Name:        league.Name,
			Gender:      league.Gender,
			Squads:      len(squads),
			FirstSeason: squads[0].Season,
			LastSeason:  squads[len(squads)-1].Season,
		})
	}
	return response, nil
}

// spin puts the next squad on offer: a random one with at least one player
// who can take an open position, preferring squads not offered before.
func (s *Service) spin(ctx context.Context, league string, seed int64, st *runState, exclude string) error {
	squads, err := s.Squads(ctx, league)
	if err != nil {
		return err
	}

	seen := make(map[string]bool, len(st.Seen))
	for _, key := range st.Seen {
		seen[key] = true
	}
	rng := rand.New(rand.NewPCG(uint64(seed), uint64(st.Spins)))
	order := rng.Perm(len(squads))

	for _, wantSeen := range []bool{false, true} {
		for _, i := range order {
			squad := squads[i]
			key := squadKey(squad.Season, squad.Team)
			if key == exclude || seen[key] != wantSeen {
				continue
			}
			cards, err := s.SquadCards(ctx, squad)
			if err != nil {
				return err
			}
			if !st.hasPick(cards) {
				continue
			}

			st.Offer = &offer{Season: squad.Season, Team: squad.Team, Players: cards}
			st.Spins++
			if !wantSeen {
				st.Seen = append(st.Seen, key)
			}
			return nil
		}
	}
	return ErrNoSquadAvailable
}

// CreateRun starts a game in a league and offers the first squad.
func (s *Service) CreateRun(ctx context.Context, league string) (*models.ChaseRunResponse, error) {
	setting, err := s.playableSetting(ctx, league)
	if err != nil {
		return nil, err
	}

	id, seed, err := s.newRun()
	if err != nil {
		return nil, err
	}
	st := runState{RerollsLeft: startingRerolls, Seen: []string{}, Picks: []pick{}}
	if err := s.spin(ctx, setting.Code, seed, &st, ""); err != nil {
		return nil, err
	}

	state, err := json.Marshal(st)
	if err != nil {
		return nil, fmt.Errorf("encode run state: %w", err)
	}
	run := models.ChaseRunRecord{ID: id, League: setting.Code, Seed: seed, State: state}
	if err := s.repository.CreateChaseRun(ctx, run); err != nil {
		return nil, fmt.Errorf("create run: %w", err)
	}

	// Abandoned runs are cleared as new ones are started. A failure only
	// leaves them for the next run to clear.
	if err := s.repository.DeleteStaleChaseRuns(ctx, staleRunSeconds); err != nil {
		log.Printf("chase: delete stale runs: %v", err)
	}

	return s.view(ctx, &run, &st, nil)
}

func (s *Service) load(ctx context.Context, id string) (*models.ChaseRunRecord, *runState, error) {
	if !runIDPattern.MatchString(id) {
		return nil, nil, ErrRunNotFound
	}
	run, err := s.repository.GetChaseRun(ctx, id)
	if err != nil {
		return nil, nil, fmt.Errorf("load run: %w", err)
	}
	if run == nil {
		return nil, nil, ErrRunNotFound
	}

	var st runState
	if err := json.Unmarshal(run.State, &st); err != nil {
		return nil, nil, fmt.Errorf("decode run state: %w", err)
	}
	return run, &st, nil
}

// GetRun returns a game: the draft so far, or the played chase.
func (s *Service) GetRun(ctx context.Context, id string) (*models.ChaseRunResponse, error) {
	run, st, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}

	var result *models.ChaseResult
	if run.Finished {
		result = &models.ChaseResult{}
		if err := json.Unmarshal(run.Result, result); err != nil {
			return nil, fmt.Errorf("decode run result: %w", err)
		}
	}
	return s.view(ctx, run, st, result)
}

// Pick puts a player from the squad on offer into a batting position. The
// eleventh pick plays the chase.
func (s *Service) Pick(ctx context.Context, id, player string, slot int, spin *int) (*models.ChaseRunResponse, error) {
	run, st, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if run.Finished || st.Offer == nil {
		return nil, ErrRunFinished
	}
	if spin != nil && *spin != st.Spins {
		return nil, ErrConflict
	}

	index := slices.IndexFunc(st.Offer.Players, func(card Card) bool { return card.Player == player })
	if index < 0 {
		return nil, fmt.Errorf("%w: %s is not in the squad on offer.", ErrInvalidPick, player)
	}
	card := st.Offer.Players[index]
	if !slices.Contains(st.eligibleSlots(card), slot) {
		return nil, fmt.Errorf("%w: %s cannot bat at %d.", ErrInvalidPick, player, slot)
	}

	st.Picks = append(st.Picks, pick{Slot: slot, Season: st.Offer.Season, Team: st.Offer.Team, Card: card})
	st.Offer = nil

	if len(st.Picks) == lineupSize {
		return s.finish(ctx, run, st)
	}
	if err := s.spin(ctx, run.League, run.Seed, st, ""); err != nil {
		return nil, err
	}
	return s.save(ctx, run, st)
}

// Reroll swaps the squad on offer for another one.
func (s *Service) Reroll(ctx context.Context, id string, spin *int) (*models.ChaseRunResponse, error) {
	run, st, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if run.Finished || st.Offer == nil {
		return nil, ErrRunFinished
	}
	if spin != nil && *spin != st.Spins {
		return nil, ErrConflict
	}
	if st.RerollsLeft <= 0 {
		return nil, ErrNoRerolls
	}

	current := squadKey(st.Offer.Season, st.Offer.Team)
	st.RerollsLeft--
	if err := s.spin(ctx, run.League, run.Seed, st, current); err != nil {
		if errors.Is(err, ErrNoSquadAvailable) {
			return nil, ErrNoOtherSquad
		}
		return nil, err
	}
	return s.save(ctx, run, st)
}

func (s *Service) save(ctx context.Context, run *models.ChaseRunRecord, st *runState) (*models.ChaseRunResponse, error) {
	state, err := json.Marshal(st)
	if err != nil {
		return nil, fmt.Errorf("encode run state: %w", err)
	}
	saved, err := s.repository.UpdateChaseRunState(ctx, run.ID, run.Version, state)
	if err != nil {
		return nil, fmt.Errorf("save run: %w", err)
	}
	if !saved {
		return nil, ErrConflict
	}
	return s.view(ctx, run, st, nil)
}

// finish plays the chase for a complete XI and stores it.
func (s *Service) finish(ctx context.Context, run *models.ChaseRunRecord, st *runState) (*models.ChaseRunResponse, error) {
	picks := st.lineup()
	cards := make([]Card, len(picks))
	board := make([]models.ChaseLeaderboardPlayer, len(picks))
	for i, p := range picks {
		cards[i] = p.Card
		board[i] = models.ChaseLeaderboardPlayer{
			Slot:     p.Slot,
			Player:   p.Card.Player,
			Team:     p.Team,
			Season:   p.Season,
			IsBowler: p.Card.IsBowler,
			Role:     p.Card.roleOf(),
		}
	}

	rng := rand.New(rand.NewPCG(uint64(run.Seed), simulationStream))
	result := Simulate(cards, s.pace(run.League), rng)

	state, err := json.Marshal(st)
	if err != nil {
		return nil, fmt.Errorf("encode run state: %w", err)
	}
	lineup, err := json.Marshal(board)
	if err != nil {
		return nil, fmt.Errorf("encode lineup: %w", err)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encode result: %w", err)
	}

	saved, err := s.repository.FinishChaseRun(ctx, run.ID, run.Version, state, lineup, encoded, models.ChaseRunOutcome{
		Runs:    result.Runs,
		Wickets: result.Wickets,
		Balls:   result.Balls,
		Chased:  result.Chased,
	})
	if err != nil {
		return nil, fmt.Errorf("save chase: %w", err)
	}
	if !saved {
		return nil, ErrConflict
	}

	run.Finished = true
	return s.view(ctx, run, st, &result)
}

// Submit puts a finished game on its league's leaderboard. The entry is the
// XI and the score, nothing about who played it.
func (s *Service) Submit(ctx context.Context, id string) (*models.ChaseRunResponse, error) {
	run, _, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if !run.Finished {
		return nil, ErrRunNotFinished
	}
	if run.SubmittedAt != nil {
		return nil, ErrAlreadySubmitted
	}

	submitted, err := s.repository.SubmitChaseRun(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("submit run: %w", err)
	}
	if !submitted {
		return nil, ErrAlreadySubmitted
	}
	return s.GetRun(ctx, id)
}

// Leaderboard returns the top runs of a league for a period ("all", "week"
// or "today"), plus the runs in ids wherever they rank.
func (s *Service) Leaderboard(ctx context.Context, league, period string, ids []string) (*models.ChaseLeaderboardResponse, error) {
	setting, err := s.playableSetting(ctx, league)
	if err != nil {
		return nil, err
	}
	if period == "" {
		period = "all"
	}
	sinceSeconds, ok := leaderboardPeriods[period]
	if !ok {
		return nil, ErrInvalidPeriod
	}

	tracked := make([]string, 0, len(ids))
	for _, id := range ids {
		if runIDPattern.MatchString(id) && !slices.Contains(tracked, id) && len(tracked) < maxTrackedRuns {
			tracked = append(tracked, id)
		}
	}

	rows, total, err := s.repository.GetChaseLeaderboard(ctx, setting.Code, sinceSeconds, leaderboardLimit, tracked)
	if err != nil {
		return nil, fmt.Errorf("load leaderboard: %w", err)
	}

	response := &models.ChaseLeaderboardResponse{
		League: setting.Code,
		Period: period,
		Target: Target,
		Total:  total,
		Data:   []models.ChaseLeaderboardEntry{},
		Mine:   []models.ChaseLeaderboardEntry{},
	}
	for _, row := range rows {
		entry := models.ChaseLeaderboardEntry{
			Rank:        row.Rank,
			ID:          row.ID,
			Runs:        row.Runs,
			Wickets:     row.Wickets,
			Balls:       row.Balls,
			Overs:       formatOvers(row.Balls),
			Chased:      row.Chased,
			Lineup:      []models.ChaseLeaderboardPlayer{},
			SubmittedAt: row.SubmittedAt,
		}
		if err := json.Unmarshal(row.Lineup, &entry.Lineup); err != nil {
			return nil, fmt.Errorf("decode lineup of run %s: %w", row.ID, err)
		}
		if row.Rank <= leaderboardLimit {
			response.Data = append(response.Data, entry)
		}
		if slices.Contains(tracked, row.ID) {
			response.Mine = append(response.Mine, entry)
		}
	}
	return response, nil
}

// pace is the league's pace, or the slowest one for a league that is no
// longer listed but still has stored runs.
func (s *Service) pace(league string) float64 {
	if setting, ok := settingFor(league); ok {
		return setting.Pace
	}
	slowest := leagueSettings[0].Pace
	for _, setting := range leagueSettings {
		slowest = math.Min(slowest, setting.Pace)
	}
	return slowest
}

// view is the run as the client sees it.
func (s *Service) view(ctx context.Context, run *models.ChaseRunRecord, st *runState, result *models.ChaseResult) (*models.ChaseRunResponse, error) {
	pace := s.pace(run.League)
	response := &models.ChaseRunResponse{
		ID:              run.ID,
		League:          run.League,
		Target:          Target,
		Status:          "drafting",
		PicksMade:       len(st.Picks),
		RerollsLeft:     st.RerollsLeft,
		BowlersRequired: BowlersRequired,
		Lineup:          make([]models.ChaseLineupSlot, lineupSize),
		Result:          result,
		Submitted:       run.SubmittedAt != nil,
	}
	if run.Finished {
		response.Status = "finished"
	}

	for i := range response.Lineup {
		response.Lineup[i].Slot = i + 1
	}
	for _, p := range st.Picks {
		player := playerView(p.Card, pace)
		response.Lineup[p.Slot-1] = models.ChaseLineupSlot{Slot: p.Slot, Team: p.Team, Season: p.Season, Player: &player}
		if p.Card.IsBowler {
			response.Bowlers++
		}
	}

	if st.Offer != nil && !run.Finished {
		response.Offer = &models.ChaseOffer{
			Team:    st.Offer.Team,
			Season:  st.Offer.Season,
			Spin:    st.Spins,
			Players: make([]models.ChaseOfferPlayer, len(st.Offer.Players)),
		}
		for i, card := range st.Offer.Players {
			response.Offer.Players[i] = models.ChaseOfferPlayer{
				ChasePlayer:   playerView(card, pace),
				EligibleSlots: st.eligibleSlots(card),
			}
		}
	}

	if run.SubmittedAt != nil {
		rows, _, err := s.repository.GetChaseLeaderboard(ctx, run.League, 0, 0, []string{run.ID})
		if err != nil {
			return nil, fmt.Errorf("load rank: %w", err)
		}
		if len(rows) > 0 {
			response.Rank = &rows[0].Rank
		}
	}
	return response, nil
}

func playerView(card Card, pace float64) models.ChasePlayer {
	odds := card.odds(pace, 1)
	player := models.ChasePlayer{
		Player:          card.Player,
		Slug:            card.Slug,
		Innings:         card.Innings,
		Runs:            card.Runs,
		Balls:           card.Balls,
		Fours:           card.Fours,
		Sixes:           card.Sixes,
		Positions:       card.Positions,
		IsBowler:        card.IsBowler,
		Role:            card.roleOf(),
		Overs:           formatOvers(card.BowlBalls),
		Wickets:         card.BowlWickets,
		ChaseStrikeRate: round1(100 * odds.runsPerBall()),
		BallsPerWicket:  round1(1 / odds.wicket),
	}
	if card.Balls > 0 {
		player.StrikeRate = round1(100 * float64(card.Runs) / float64(card.Balls))
	}
	if card.Dismissals > 0 {
		average := round1(float64(card.Runs) / float64(card.Dismissals))
		player.Average = &average
	}
	if card.BowlBalls > 0 {
		economy := round1(6 * float64(card.BowlRuns) / float64(card.BowlBalls))
		player.Economy = &economy
	}
	return player
}

func round1(value float64) float64 {
	return math.Round(value*10) / 10
}
