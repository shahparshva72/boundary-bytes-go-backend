package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/shahparshva72/boundary-bytes-go-backend/internal/models"
)

// Service is the data access layer. Every `league` parameter is a league
// scope: one or more comma-separated league codes ("IPL" or "IPL,PSL,BBL"),
// already validated by the handler. Queries filter it with
// m.league = ANY(string_to_array($n, ',')), so a single code behaves exactly
// like the old m.league = $n.
type Service interface {
	Health() map[string]string
	Close() error
	GetDB() *sql.DB
	GetBattersByLeague(ctx context.Context, league string) ([]string, error)
	GetBowlersByLeague(ctx context.Context, league string) ([]string, error)
	GetAllLeagues(ctx context.Context) ([]string, error)
	GetPlayerBySlug(ctx context.Context, slug string) (string, []string, error)
	ListPlayerSlugs(ctx context.Context, limit, offset int) ([]models.PlayerSlugEntry, int, error)
	GetPlayerStyleByName(ctx context.Context, playerName string) (*models.PlayerProfileBio, error)
	GetPlayerRecentForm(ctx context.Context, league, player string, limit int) (models.PlayerRecentForm, error)
	GetPlayerInningsSplits(ctx context.Context, league, player string) (models.PlayerInningsSplits, error)
	GetPlayerCareer(ctx context.Context, league, player string) (models.PlayerCareer, error)
	GetMatchDetail(ctx context.Context, league string, matchID int) (*models.MatchDetailResponse, error)
	GetVenueStats(ctx context.Context, league string, since, minMatches int, sort string, page, limit int) ([]models.VenueStatsItem, int, error)
	GetLeagueComparison(ctx context.Context, league string, since int) ([]models.LeagueComparisonItem, error)
	GetLeagueConfigStats(ctx context.Context) ([]models.LeagueConfigItem, error)
	GetSeasonsByLeague(ctx context.Context, league string) ([]string, error)
	GetLatestMatchDate(ctx context.Context, league string) (*time.Time, error)
	GetMatchList(ctx context.Context, league string) ([]models.MatchListItem, error)
	GetMatches(ctx context.Context, league string, season *string, page, limit int) ([]models.MatchCard, int, []string, error)
	GetTeamWins(ctx context.Context, league string) ([]models.TeamWinsItem, error)
	GetTeamAverages(ctx context.Context, league string) ([]models.TeamAverageItem, error)
	GetRunRateTrend(ctx context.Context, league string, team *string) ([]models.RunRateTrendItem, error)
	GetRunRateTrendByLeague(ctx context.Context, league string) ([]models.RunRateTrendItem, error)
	GetTeamRunRateProgression(ctx context.Context, league, team, season string) ([]models.TeamRunRateProgressionPoint, models.TeamRunRateProgressionMetadata, error)
	GetPlayerCompare(ctx context.Context, league string, players []string, seasons []string, team *string, statType string) ([]models.PlayerComparePlayer, error)
	GetStatExplorerOptions(ctx context.Context, league, reportType string) (models.StatExplorerFilterOptions, error)
	RunStatExplorer(ctx context.Context, league string, request models.StatExplorerRunRequest) (models.StatExplorerRunResult, error)
	GetBowlingWicketTypes(ctx context.Context, league string, page, limit int) ([]models.BowlingWicketTypesItem, int, error)
	GetMultiMatchup(ctx context.Context, league, player string, opponents []string, mode string) ([]models.MultiMatchupItem, error)
	GetPlayerProgression(ctx context.Context, league, player string, innings *int) ([]models.PlayerProgressionPoint, models.PlayerProgressionMetadata, error)
	GetAdvancedStats(ctx context.Context, league, playerType string, player string, overs []int, phase string) (interface{}, int, error)
	GetFallOfWickets(ctx context.Context, league string, matchID int) (*models.FallOfWicketsResponse, error)
	GetMatchupStats(ctx context.Context, league, batter, bowler string) (*models.MatchupData, error)
	GetLeadingWicketTakers(ctx context.Context, league string, page, limit int) ([]models.WicketTaker, int, error)
	GetLeadingRunScorers(ctx context.Context, league string, page, limit int, battingPositions []int) ([]models.RunScorer, int, error)
	GetEligibleMatchupBatters(ctx context.Context, league, seed string) ([]string, error)
	GetBatterBowlersH2H(ctx context.Context, league, batter string) ([]models.MultiMatchupItem, error)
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
	LogAIRequest(ctx context.Context, params models.LogAIRequestParams) (string, error)
	GetAIRequestByID(ctx context.Context, id string) (*models.AIChatRequestRecord, error)
	MarkAIRequestAccuracy(ctx context.Context, requestID string, isAccurate bool, feedbackNote *string) error
	GetAIAccuracyStats(ctx context.Context) (models.AIFeedbackStats, error)
	ExecuteAIQuery(ctx context.Context, query string) (models.AIQueryResult, error)
}

type service struct {
	db *sql.DB
}

func New(connectionString string) (Service, error) {
	db, err := sql.Open("pgx", connectionString)
	if err != nil {
		return nil, err
	}

	// Set connection pool setgo rtings
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(25)
	db.SetConnMaxLifetime(5 * time.Minute)

	// Verify connection
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	return &service{db: db}, nil
}

func (s *service) GetDB() *sql.DB {
	return s.db
}

func (s *service) Close() error {
	return s.db.Close()
}

func (s *service) Health() map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	stats := make(map[string]string)

	err := s.db.PingContext(ctx)
	if err != nil {
		stats["status"] = "down"
		stats["error"] = fmt.Sprintf("db down: %v", err)
		return stats
	}

	stats["status"] = "up"
	stats["message"] = "It's healthy"
	stats["open_connections"] = fmt.Sprintf("%d", s.db.Stats().OpenConnections)

	return stats
}
