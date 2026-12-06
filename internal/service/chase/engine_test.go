package chase

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/shahparshva72/boundary-bytes-go-backend/internal/models"
)

func testProfile() leagueProfile {
	return newLeagueProfile([4]models.ChaseBandProfile{
		{Balls: 1000, Runs: 1350, Dismissals: 45, Outcomes: [6]int{340, 400, 60, 5, 130, 65}},
		{Balls: 1000, Runs: 1300, Dismissals: 46, Outcomes: [6]int{330, 430, 65, 5, 110, 60}},
		{Balls: 1000, Runs: 1320, Dismissals: 58, Outcomes: [6]int{330, 420, 70, 5, 100, 75}},
		{Balls: 1000, Runs: 1100, Dismissals: 92, Outcomes: [6]int{420, 390, 50, 5, 90, 45}},
	})
}

func testCard(name string, position, balls, runs, dismissals int, bowler bool) Card {
	player := models.ChaseSquadPlayer{
		Player:          name,
		Innings:         10,
		Positions:       []int{position},
		PrimaryPosition: position,
		Balls:           balls,
		Runs:            runs,
		Dismissals:      dismissals,
	}
	// Spread the balls so that the runs add up: sixes, then singles, then dots.
	sixes := runs / 12
	singles := runs - 6*sixes
	player.Outcomes = [6]int{max(0, balls-sixes-singles), singles, 0, 0, 0, sixes}
	if bowler {
		player.BowlBalls = 240
		player.BowlRuns = 300
		player.BowlWickets = 12
	}
	return newCard(player, 14, 1.3, testProfile())
}

func testLineup(bowlers int) []Card {
	lineup := make([]Card, lineupSize)
	for i := range lineup {
		lineup[i] = testCard("P"+string(rune('A'+i)), i+1, 200, 300, 8, i >= lineupSize-bowlers)
	}
	return lineup
}

func TestNewCardBlendsShortRecordsWithTheLeagueAverage(t *testing.T) {
	// The season's average is 1.3 runs a ball, and a number 3 is rated
	// against the average of positions 3-4.
	const baseline = 1.3
	prior := testProfile().bands[1].relative * baseline

	tests := []struct {
		name  string
		balls int
		runs  int
	}{
		{name: "no balls faced", balls: 0, runs: 0},
		{name: "a 20-ball cameo at 300", balls: 20, runs: 60},
		{name: "600 balls at 200", balls: 600, runs: 1200},
	}
	ratings := make([]float64, len(tests))
	for i, tt := range tests {
		card := testCard("X", 3, tt.balls, tt.runs, 1, false)
		want := (float64(tt.runs) + priorBalls*prior) / float64(tt.balls+priorBalls) / baseline
		if math.Abs(card.Rating-want) > 1e-9 {
			t.Errorf("%s: Rating = %v, want %v", tt.name, card.Rating, want)
		}
		ratings[i] = card.Rating
	}

	if !(ratings[0] < ratings[1] && ratings[1] < ratings[2]) {
		t.Fatalf("ratings %v: the cameo should rate above the average and below the long record", ratings)
	}
}

func TestOddsAddUpAndHitTheTargetRate(t *testing.T) {
	card := testCard("X", 3, 300, 480, 10, false)
	for _, scoring := range []float64{1, 0.84, 0.6} {
		odds := card.odds(1.6, scoring)
		total := odds.wicket
		for _, chance := range odds.runs {
			if chance < 0 {
				t.Fatalf("negative chance in %+v", odds)
			}
			total += chance
		}
		if math.Abs(total-1) > 1e-9 {
			t.Fatalf("chances add up to %v, want 1", total)
		}
		want := math.Pow(card.Rating, ratingPower) * 1.6 * scoring
		if got := odds.runsPerBall(); math.Abs(got-want) > 1e-9 {
			t.Fatalf("scoring %v: runs per ball = %v, want %v", scoring, got, want)
		}
	}
}

func TestOddsCapBoundaries(t *testing.T) {
	card := testCard("X", 3, 300, 480, 10, false)
	odds := card.odds(10, 1)
	boundaries := odds.runs[4] + odds.runs[5]
	if limit := maxBoundaryShare * (1 - odds.wicket); boundaries > limit+1e-9 {
		t.Fatalf("boundary chance %v is over the cap %v", boundaries, limit)
	}
}

func TestSimulateIsConsistent(t *testing.T) {
	for seed := uint64(1); seed <= 200; seed++ {
		result := Simulate(testLineup(5), 1.6, rand.New(rand.NewPCG(seed, 0)))

		if result.Balls > inningsBalls || result.Wickets > 10 {
			t.Fatalf("seed %d: %d balls, %d wickets", seed, result.Balls, result.Wickets)
		}
		if result.Chased != (result.Runs >= Target) {
			t.Fatalf("seed %d: chased=%v with %d runs", seed, result.Chased, result.Runs)
		}
		if !result.Chased && result.Balls < inningsBalls && result.Wickets < 10 {
			t.Fatalf("seed %d: innings ended early at %d/%d after %d balls", seed, result.Runs, result.Wickets, result.Balls)
		}

		batRuns, batBalls, out := 0, 0, 0
		for _, row := range result.Batting {
			batRuns += row.Runs
			batBalls += row.Balls
			if row.Status == "out" {
				out++
			}
			if row.Status == "did not bat" && row.Balls > 0 {
				t.Fatalf("seed %d: %s did not bat but faced %d balls", seed, row.Player, row.Balls)
			}
		}
		overRuns, extras, legal := 0, 0, 0
		for _, over := range result.OverLog {
			overRuns += over.Runs
			for _, ball := range over.Balls {
				if ball == "wd" {
					extras++
				} else {
					legal++
				}
			}
		}
		last := result.OverLog[len(result.OverLog)-1]
		switch {
		case batRuns+extras != result.Runs:
			t.Fatalf("seed %d: batters %d + extras %d != total %d", seed, batRuns, extras, result.Runs)
		case batBalls != result.Balls || legal != result.Balls:
			t.Fatalf("seed %d: balls faced %d, logged %d, total %d", seed, batBalls, legal, result.Balls)
		case out != result.Wickets || len(result.FallOfWickets) != result.Wickets:
			t.Fatalf("seed %d: %d out, %d in fall of wickets, %d wickets", seed, out, len(result.FallOfWickets), result.Wickets)
		case overRuns != result.Runs || last.Score != result.Runs || last.Out != result.Wickets:
			t.Fatalf("seed %d: over log ends at %d/%d (sum %d), result is %d/%d", seed, last.Score, last.Out, overRuns, result.Runs, result.Wickets)
		}
	}
}

func TestSimulateDoesNotBringInABatterAfterTheFinalBall(t *testing.T) {
	hitFinalBallWicket := false
	for seed := uint64(1); seed <= 500; seed++ {
		result := Simulate(testLineup(5), 1.6, rand.New(rand.NewPCG(seed, 0)))
		notOut := 0
		for _, row := range result.Batting {
			if row.Status == "not out" {
				notOut++
			}
		}
		if notOut > 2 {
			t.Fatalf("seed %d: %d batters not out", seed, notOut)
		}

		lastOver := result.OverLog[len(result.OverLog)-1]
		lastBall := lastOver.Balls[len(lastOver.Balls)-1]
		if result.Balls == inningsBalls && result.Wickets < 10 && lastBall == "W" {
			hitFinalBallWicket = true
			if notOut != 1 {
				t.Fatalf("seed %d: %d batters not out after a wicket on ball 120, want 1", seed, notOut)
			}
		}
	}
	if !hitFinalBallWicket {
		t.Fatal("no seed had a wicket on ball 120 with fewer than ten wickets")
	}
}

func TestSimulateIsRepeatable(t *testing.T) {
	first := Simulate(testLineup(5), 1.6, rand.New(rand.NewPCG(7, 9)))
	second := Simulate(testLineup(5), 1.6, rand.New(rand.NewPCG(7, 9)))
	if first.Runs != second.Runs || first.Balls != second.Balls || first.Wickets != second.Wickets {
		t.Fatalf("same seed gave %d/%d (%d) and %d/%d (%d)", first.Runs, first.Wickets, first.Balls, second.Runs, second.Wickets, second.Balls)
	}
}

func TestMissingBowlersCostRuns(t *testing.T) {
	tests := []struct {
		bowlers     int
		wantFactor  float64
		wantPenalty int
	}{
		{bowlers: 6, wantFactor: 1, wantPenalty: 0},
		{bowlers: 5, wantFactor: 1, wantPenalty: 0},
		{bowlers: 3, wantFactor: 0.84, wantPenalty: 16},
		{bowlers: 0, wantFactor: 0.6, wantPenalty: 40},
	}
	for _, tt := range tests {
		if got := scoringFactor(tt.bowlers); math.Abs(got-tt.wantFactor) > 1e-9 {
			t.Errorf("scoringFactor(%d) = %v, want %v", tt.bowlers, got, tt.wantFactor)
		}
		result := Simulate(testLineup(tt.bowlers), 1.6, rand.New(rand.NewPCG(1, 1)))
		if result.Bowlers != tt.bowlers || result.ScoringPenaltyPct != tt.wantPenalty {
			t.Errorf("%d bowlers: result has %d bowlers and a %d%% penalty, want %d%%", tt.bowlers, result.Bowlers, result.ScoringPenaltyPct, tt.wantPenalty)
		}
	}

	average := func(bowlers int) float64 {
		total := 0
		for seed := uint64(0); seed < 300; seed++ {
			total += Simulate(testLineup(bowlers), 1.6, rand.New(rand.NewPCG(seed, 3))).Runs
		}
		return float64(total) / 300
	}
	if full, short := average(5), average(2); short >= full {
		t.Fatalf("a side with 2 bowlers averaged %v, no less than a full side's %v", short, full)
	}
}

func TestFormatBall(t *testing.T) {
	tests := []struct {
		balls int
		want  string
	}{
		{balls: 1, want: "0.1"},
		{balls: 6, want: "0.6"},
		{balls: 7, want: "1.1"},
		{balls: 120, want: "19.6"},
	}
	for _, tt := range tests {
		if got := formatBall(tt.balls); got != tt.want {
			t.Errorf("formatBall(%d) = %q, want %q", tt.balls, got, tt.want)
		}
	}
	if got := formatOvers(120); got != "20.0" {
		t.Errorf("formatOvers(120) = %q, want 20.0", got)
	}
}
