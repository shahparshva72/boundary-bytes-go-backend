package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/shahparshva72/boundary-bytes-go-backend/internal/models"
)

// chaseOutcomeColumnsSQL counts balls faced by runs off the bat, in the order
// of models.ChaseSquadPlayer.Outcomes.
const chaseOutcomeColumnsSQL = `
	COUNT(*) FILTER (WHERE d.wides = 0 AND d.runs_off_bat = 0)::int AS c0,
	COUNT(*) FILTER (WHERE d.wides = 0 AND d.runs_off_bat = 1)::int AS c1,
	COUNT(*) FILTER (WHERE d.wides = 0 AND d.runs_off_bat = 2)::int AS c2,
	COUNT(*) FILTER (WHERE d.wides = 0 AND d.runs_off_bat = 3)::int AS c3,
	COUNT(*) FILTER (WHERE d.wides = 0 AND d.runs_off_bat IN (4, 5))::int AS c4,
	COUNT(*) FILTER (WHERE d.wides = 0 AND d.runs_off_bat >= 6)::int AS c6`

// GetChaseSquads lists every team-season of the leagues with at least
// minMatches matches, in a stable order.
func (s *service) GetChaseSquads(ctx context.Context, league string, minMatches int) ([]models.ChaseSquadRef, error) {
	query := `
		SELECT m.league, m.season, t.team_name, COUNT(*)::int AS matches
		FROM wpl_team t
		JOIN wpl_match m ON m.match_id = t.match_id
		WHERE m.league = ANY(string_to_array($1, ','))
		GROUP BY m.league, m.season, t.team_name
		HAVING COUNT(*) >= $2
		ORDER BY m.league, m.season, t.team_name
	`

	rows, err := s.db.QueryContext(ctx, query, league, minMatches)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var squads []models.ChaseSquadRef
	for rows.Next() {
		var squad models.ChaseSquadRef
		if err := rows.Scan(&squad.League, &squad.Season, &squad.Team, &squad.Matches); err != nil {
			return nil, err
		}
		squads = append(squads, squad)
	}

	return squads, rows.Err()
}

// GetChaseSquadPlayers returns everyone who batted for team in one season of
// league, ordered by their usual batting position.
func (s *service) GetChaseSquadPlayers(ctx context.Context, league, season, team string) ([]models.ChaseSquadPlayer, error) {
	query := fmt.Sprintf(`
		WITH team_matches AS (
			SELECT m.match_id
			FROM wpl_match m
			JOIN wpl_team t ON t.match_id = m.match_id
			WHERE m.league = $1 AND m.season = $2 AND t.team_name = $3
		),
		positions AS (
			SELECT
				bp.player_name AS player,
				COUNT(*)::int AS innings,
				array_to_string(ARRAY_AGG(DISTINCT bp.batting_position ORDER BY bp.batting_position), ',') AS positions,
				MODE() WITHIN GROUP (ORDER BY bp.batting_position) AS primary_position
			FROM wpl_batting_position bp
			WHERE bp.match_id IN (SELECT match_id FROM team_matches) AND bp.batting_team = $3
			GROUP BY bp.player_name
		),
		batting AS (
			SELECT
				d.striker AS player,
				COUNT(*) FILTER (WHERE d.wides = 0)::int AS balls,
				COALESCE(SUM(d.runs_off_bat), 0)::int AS runs,
				COUNT(*) FILTER (WHERE d.wides = 0 AND d.runs_off_bat = 4)::int AS fours,
				COUNT(*) FILTER (WHERE d.wides = 0 AND d.runs_off_bat = 6)::int AS sixes,
				%s
			FROM wpl_delivery d
			WHERE d.match_id IN (SELECT match_id FROM team_matches)
				AND d.batting_team = $3
				AND d.innings <= 2
			GROUP BY d.striker
		),
		dismissals AS (
			SELECT player, COUNT(*)::int AS dismissals
			FROM (
				SELECT d.player_dismissed AS player
				FROM wpl_delivery d
				WHERE d.match_id IN (SELECT match_id FROM team_matches)
					AND d.batting_team = $3
					AND d.innings <= 2
					AND d.player_dismissed IS NOT NULL
					AND d.wicket_type IN %s
				UNION ALL
				SELECT d.other_player_dismissed AS player
				FROM wpl_delivery d
				WHERE d.match_id IN (SELECT match_id FROM team_matches)
					AND d.batting_team = $3
					AND d.innings <= 2
					AND d.other_player_dismissed IS NOT NULL
					AND d.other_wicket_type IN %s
			) out
			GROUP BY player
		),
		bowling AS (
			SELECT
				d.bowler AS player,
				COUNT(*) FILTER (WHERE d.wides = 0 AND d.noballs = 0)::int AS balls,
				COALESCE(SUM(d.runs_off_bat + d.wides + d.noballs), 0)::int AS runs,
				COUNT(*) FILTER (WHERE d.player_dismissed IS NOT NULL AND d.wicket_type IN %s)::int AS wickets
			FROM wpl_delivery d
			WHERE d.match_id IN (SELECT match_id FROM team_matches)
				AND d.bowling_team = $3
				AND d.innings <= 2
			GROUP BY d.bowler
		)
		SELECT
			p.player,
			COALESCE(ps.slug, ''),
			p.innings,
			p.positions,
			p.primary_position,
			COALESCE(b.balls, 0),
			COALESCE(b.runs, 0),
			COALESCE(x.dismissals, 0),
			COALESCE(b.c0, 0), COALESCE(b.c1, 0), COALESCE(b.c2, 0),
			COALESCE(b.c3, 0), COALESCE(b.c4, 0), COALESCE(b.c6, 0),
			COALESCE(b.fours, 0),
			COALESCE(b.sixes, 0),
			COALESCE(w.balls, 0),
			COALESCE(w.runs, 0),
			COALESCE(w.wickets, 0)
		FROM positions p
		LEFT JOIN batting b ON b.player = p.player
		LEFT JOIN dismissals x ON x.player = p.player
		LEFT JOIN bowling w ON w.player = p.player
		LEFT JOIN player_slug ps ON ps.player_name = p.player
		ORDER BY p.primary_position, p.player
	`, chaseOutcomeColumnsSQL, battingDismissalTypesSQL, battingDismissalTypesSQL, bowlerWicketTypesSQL)

	rows, err := s.db.QueryContext(ctx, query, league, season, team)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var players []models.ChaseSquadPlayer
	for rows.Next() {
		var player models.ChaseSquadPlayer
		var positions string
		if err := rows.Scan(
			&player.Player,
			&player.Slug,
			&player.Innings,
			&positions,
			&player.PrimaryPosition,
			&player.Balls,
			&player.Runs,
			&player.Dismissals,
			&player.Outcomes[0], &player.Outcomes[1], &player.Outcomes[2],
			&player.Outcomes[3], &player.Outcomes[4], &player.Outcomes[5],
			&player.Fours,
			&player.Sixes,
			&player.BowlBalls,
			&player.BowlRuns,
			&player.BowlWickets,
		); err != nil {
			return nil, err
		}
		for _, raw := range parsePgTextArray(positions) {
			position, err := strconv.Atoi(raw)
			if err != nil {
				return nil, fmt.Errorf("parse batting position %q: %w", raw, err)
			}
			player.Positions = append(player.Positions, position)
		}
		players = append(players, player)
	}

	return players, rows.Err()
}

// GetChaseSeasonBaselines returns the league's runs per ball faced in each
// season, from league_phase_baseline.
func (s *service) GetChaseSeasonBaselines(ctx context.Context, league string) (map[string]float64, error) {
	query := `
		SELECT season, SUM(runs_off_bat)::float8 / SUM(balls_faced)
		FROM league_phase_baseline
		WHERE league = $1
		GROUP BY season
		HAVING SUM(balls_faced) > 0
	`

	rows, err := s.db.QueryContext(ctx, query, league)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	baselines := make(map[string]float64)
	for rows.Next() {
		var season string
		var runsPerBall float64
		if err := rows.Scan(&season, &runsPerBall); err != nil {
			return nil, err
		}
		baselines[season] = runsPerBall
	}

	return baselines, rows.Err()
}

// GetChaseBandProfiles returns how the league's batters score in each band of
// the order: 0 openers, 1 positions 3-4, 2 positions 5-7, 3 positions 8-11.
func (s *service) GetChaseBandProfiles(ctx context.Context, league string) ([4]models.ChaseBandProfile, error) {
	query := fmt.Sprintf(`
		SELECT
			CASE
				WHEN bp.batting_position <= 2 THEN 0
				WHEN bp.batting_position <= 4 THEN 1
				WHEN bp.batting_position <= 7 THEN 2
				ELSE 3
			END AS band,
			COUNT(*) FILTER (WHERE d.wides = 0)::int,
			COALESCE(SUM(d.runs_off_bat), 0)::int,
			COUNT(*) FILTER (WHERE d.player_dismissed = d.striker AND d.wicket_type IN %s)::int,
			%s
		FROM wpl_delivery d
		JOIN wpl_match m ON m.match_id = d.match_id
		JOIN wpl_batting_position bp
			ON bp.match_id = d.match_id
			AND bp.innings = d.innings
			AND bp.batting_team = d.batting_team
			AND bp.player_name = d.striker
		WHERE m.league = $1 AND d.innings <= 2
		GROUP BY band
	`, battingDismissalTypesSQL, chaseOutcomeColumnsSQL)

	var profiles [4]models.ChaseBandProfile
	rows, err := s.db.QueryContext(ctx, query, league)
	if err != nil {
		return profiles, err
	}
	defer rows.Close()

	for rows.Next() {
		var band int
		var profile models.ChaseBandProfile
		if err := rows.Scan(
			&band,
			&profile.Balls,
			&profile.Runs,
			&profile.Dismissals,
			&profile.Outcomes[0], &profile.Outcomes[1], &profile.Outcomes[2],
			&profile.Outcomes[3], &profile.Outcomes[4], &profile.Outcomes[5],
		); err != nil {
			return profiles, err
		}
		if band >= 0 && band < len(profiles) {
			profiles[band] = profile
		}
	}

	return profiles, rows.Err()
}

func (s *service) CreateChaseRun(ctx context.Context, run models.ChaseRunRecord) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO chase_run (id, league, seed, state)
		VALUES ($1, $2, $3, $4::jsonb)
	`, run.ID, run.League, run.Seed, string(run.State))
	return err
}

// GetChaseRun returns nil when no run has that id.
func (s *service) GetChaseRun(ctx context.Context, id string) (*models.ChaseRunRecord, error) {
	var run models.ChaseRunRecord
	var state string
	var lineup, result sql.NullString
	var submittedAt sql.NullTime
	err := s.db.QueryRowContext(ctx, `
		SELECT id, league, seed, version, state::text, lineup::text, result::text,
			finished_at IS NOT NULL, submitted_at
		FROM chase_run
		WHERE id = $1
	`, id).Scan(&run.ID, &run.League, &run.Seed, &run.Version, &state, &lineup, &result, &run.Finished, &submittedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	run.State = []byte(state)
	if lineup.Valid {
		run.Lineup = []byte(lineup.String)
	}
	if result.Valid {
		run.Result = []byte(result.String)
	}
	if submittedAt.Valid {
		run.SubmittedAt = &submittedAt.Time
	}

	return &run, nil
}

// UpdateChaseRunState saves the draft of an unfinished run. It reports false
// when the run changed since version was read (or is already finished).
func (s *service) UpdateChaseRunState(ctx context.Context, id string, version int, state []byte) (bool, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE chase_run
		SET state = $3::jsonb, version = version + 1
		WHERE id = $1 AND version = $2 AND finished_at IS NULL
	`, id, version, string(state))
	if err != nil {
		return false, err
	}
	return rowsChanged(result)
}

// FinishChaseRun saves the final draft and the played chase. It reports false
// when the run changed since version was read (or is already finished).
func (s *service) FinishChaseRun(ctx context.Context, id string, version int, state, lineup, result []byte, outcome models.ChaseRunOutcome) (bool, error) {
	updated, err := s.db.ExecContext(ctx, `
		UPDATE chase_run
		SET state = $3::jsonb,
			lineup = $4::jsonb,
			result = $5::jsonb,
			runs = $6,
			wickets = $7,
			balls = $8,
			chased = $9,
			version = version + 1,
			finished_at = CURRENT_TIMESTAMP
		WHERE id = $1 AND version = $2 AND finished_at IS NULL
	`, id, version, string(state), string(lineup), string(result), outcome.Runs, outcome.Wickets, outcome.Balls, outcome.Chased)
	if err != nil {
		return false, err
	}
	return rowsChanged(updated)
}

// SubmitChaseRun puts a finished run on the leaderboard. It reports false
// when the run is unfinished, already submitted or unknown.
func (s *service) SubmitChaseRun(ctx context.Context, id string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE chase_run
		SET submitted_at = CURRENT_TIMESTAMP
		WHERE id = $1 AND finished_at IS NOT NULL AND submitted_at IS NULL
	`, id)
	if err != nil {
		return false, err
	}
	return rowsChanged(result)
}

// GetChaseLeaderboard ranks a league's submitted runs: successful chases
// first, fastest first, then the highest totals. It returns the top limit
// runs plus the runs in ids wherever they rank, and how many runs were
// ranked. sinceSeconds limits it to recent submissions (0 for all time).
func (s *service) GetChaseLeaderboard(ctx context.Context, league string, sinceSeconds, limit int, ids []string) ([]models.ChaseLeaderboardRow, int, error) {
	query := `
		WITH ranked AS (
			SELECT
				id, runs, wickets, balls, chased, lineup::text AS lineup, submitted_at,
				ROW_NUMBER() OVER (
					ORDER BY chased DESC, CASE WHEN chased THEN balls END ASC NULLS LAST,
						runs DESC, wickets ASC, submitted_at ASC, id ASC
				)::int AS rank,
				COUNT(*) OVER ()::int AS total
			FROM chase_run
			WHERE league = $1
				AND submitted_at IS NOT NULL
				AND ($2 = 0 OR submitted_at >= CURRENT_TIMESTAMP - make_interval(secs => $2))
		)
		SELECT rank, id, runs, wickets, balls, chased, lineup, submitted_at, total
		FROM ranked
		WHERE rank <= $3 OR id = ANY(string_to_array($4, ','))
		ORDER BY rank
	`

	rows, err := s.db.QueryContext(ctx, query, league, sinceSeconds, limit, strings.Join(ids, ","))
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var entries []models.ChaseLeaderboardRow
	total := 0
	for rows.Next() {
		var entry models.ChaseLeaderboardRow
		var lineup string
		if err := rows.Scan(&entry.Rank, &entry.ID, &entry.Runs, &entry.Wickets, &entry.Balls, &entry.Chased, &lineup, &entry.SubmittedAt, &total); err != nil {
			return nil, 0, err
		}
		entry.Lineup = []byte(lineup)
		entries = append(entries, entry)
	}

	return entries, total, rows.Err()
}

// DeleteStaleChaseRuns removes runs that were never submitted and are older
// than maxAgeSeconds: abandoned drafts and chases nobody kept.
func (s *service) DeleteStaleChaseRuns(ctx context.Context, maxAgeSeconds int) error {
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM chase_run
		WHERE submitted_at IS NULL
			AND created_at < CURRENT_TIMESTAMP - make_interval(secs => $1)
	`, maxAgeSeconds)
	return err
}

func rowsChanged(result sql.Result) (bool, error) {
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}
