package chase

import (
	"fmt"
	"math/rand/v2"
	"strconv"

	"github.com/shahparshva72/boundary-bytes-go-backend/internal/models"
)

// scoringFactor is what a side keeps of its scoring with that many bowlers.
func scoringFactor(bowlers int) float64 {
	missing := max(0, BowlersRequired-bowlers)
	return 1 - missingBowlerPenalty*float64(missing)
}

func countBowlers(lineup []Card) int {
	bowlers := 0
	for _, card := range lineup {
		if card.IsBowler {
			bowlers++
		}
	}
	return bowlers
}

func formatOvers(balls int) string {
	return fmt.Sprintf("%d.%d", balls/6, balls%6)
}

// formatBall names the ball just bowled the way a scorecard does: the sixth
// ball of the first over is 0.6, not 1.0.
func formatBall(balls int) string {
	if balls > 0 && balls%6 == 0 {
		return fmt.Sprintf("%d.6", balls/6-1)
	}
	return formatOvers(balls)
}

// Simulate plays the chase of Target ball by ball. lineup is the XI in
// batting order; the innings ends when the target is reached, the 20 overs
// are bowled or ten wickets have fallen.
func Simulate(lineup []Card, pace float64, rng *rand.Rand) models.ChaseResult {
	bowlers := countBowlers(lineup)
	scoring := scoringFactor(bowlers)

	odds := make([]ballOdds, len(lineup))
	batting := make([]models.ChaseBattingRow, len(lineup))
	for i, card := range lineup {
		odds[i] = card.odds(pace, scoring)
		batting[i] = models.ChaseBattingRow{Slot: i + 1, Player: card.Player, Status: "did not bat"}
	}

	result := models.ChaseResult{
		Target:            Target,
		Bowlers:           bowlers,
		ScoringPenaltyPct: int((1-scoring)*100 + 0.5),
		OverLog:           []models.ChaseOver{},
		FallOfWickets:     []models.ChaseFallOfWicket{},
	}
	if len(lineup) < 2 {
		result.Batting = batting
		result.Overs = formatOvers(0)
		return result
	}

	striker, nonStriker, next := 0, 1, 2
	batting[striker].Status = "not out"
	batting[nonStriker].Status = "not out"
	over := models.ChaseOver{Over: 1, Balls: []string{}}
	lastWicket := len(lineup) - 1

	closeOver := func() {
		over.Score = result.Runs
		over.Out = result.Wickets
		result.OverLog = append(result.OverLog, over)
	}

	for result.Balls < inningsBalls && result.Wickets < lastWicket && result.Runs < Target {
		if rng.Float64() < extraBallChance {
			result.Runs++
			over.Runs++
			over.Balls = append(over.Balls, "wd")
			continue
		}

		result.Balls++
		row := &batting[striker]
		row.Balls++

		roll := rng.Float64()
		ball := odds[striker]
		if roll < ball.wicket {
			row.Status = "out"
			result.Wickets++
			over.Wickets++
			over.Balls = append(over.Balls, "W")
			result.FallOfWickets = append(result.FallOfWickets, models.ChaseFallOfWicket{
				Wicket: result.Wickets,
				Player: row.Player,
				Score:  result.Runs,
				Over:   formatBall(result.Balls),
			})
			if next < len(lineup) && result.Wickets < lastWicket && result.Balls < inningsBalls {
				striker = next
				batting[striker].Status = "not out"
				next++
			}
		} else {
			roll -= ball.wicket
			outcome := 0
			for outcome < len(ball.runs)-1 && roll >= ball.runs[outcome] {
				roll -= ball.runs[outcome]
				outcome++
			}
			runs := outcomeRuns[outcome]
			row.Runs += runs
			switch runs {
			case 4:
				row.Fours++
			case 6:
				row.Sixes++
			}
			result.Runs += runs
			over.Runs += runs
			over.Balls = append(over.Balls, strconv.Itoa(runs))
			if runs%2 == 1 {
				striker, nonStriker = nonStriker, striker
			}
		}

		if result.Balls%6 == 0 {
			closeOver()
			over = models.ChaseOver{Over: over.Over + 1, Balls: []string{}}
			striker, nonStriker = nonStriker, striker
		}
	}
	if len(over.Balls) > 0 {
		closeOver()
	}

	result.Chased = result.Runs >= Target
	result.Overs = formatOvers(result.Balls)
	result.Batting = batting
	return result
}
