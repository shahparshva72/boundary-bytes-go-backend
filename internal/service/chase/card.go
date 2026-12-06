package chase

import (
	"math"

	"github.com/shahparshva72/boundary-bytes-go-backend/internal/models"
)

// outcomeRuns are the runs of each entry of a shape, in the order of
// models.ChaseSquadPlayer.Outcomes.
var outcomeRuns = [6]int{0, 1, 2, 3, 4, 6}

// Card is a player in one squad, with what the engine needs to bat him.
type Card struct {
	Player     string `json:"player"`
	Slug       string `json:"slug,omitempty"`
	Innings    int    `json:"innings"`
	Runs       int    `json:"runs"`
	Balls      int    `json:"balls"`
	Dismissals int    `json:"dismissals"`
	// Fours and Sixes are nil on cards stored before they were recorded.
	Fours       *int  `json:"fours,omitempty"`
	Sixes       *int  `json:"sixes,omitempty"`
	Positions   []int `json:"positions"`
	BowlBalls   int   `json:"bowlBalls"`
	BowlRuns    int   `json:"bowlRuns"`
	BowlWickets int   `json:"bowlWickets"`
	IsBowler    bool  `json:"isBowler"`
	// Role is the label on the card: a description of what he did that
	// season, not something the chase uses. Empty on cards stored before
	// roles existed.
	Role string `json:"role,omitempty"`
	// Rating is his scoring rate relative to the league in that season: 1 is
	// the average batter, 1.4 scores 40% faster.
	Rating float64 `json:"rating"`
	// WicketRate is his chance of getting out on a ball he faces.
	WicketRate float64 `json:"wicketRate"`
	// Shape is how his balls split into 0, 1, 2, 3, 4 and 6 runs.
	Shape [6]float64 `json:"shape"`
}

// bandPrior is the average batter in one band of the order.
type bandPrior struct {
	// relative is the band's scoring rate against the whole league's.
	relative   float64
	wicketRate float64
	shape      [6]float64
}

// leagueProfile is what a player with a short record is assumed to be.
type leagueProfile struct {
	runsPerBall float64
	bands       [4]bandPrior
}

var fallbackPrior = bandPrior{
	relative:   1,
	wicketRate: 0.055,
	shape:      [6]float64{0.36, 0.38, 0.06, 0.005, 0.125, 0.07},
}

func newLeagueProfile(bands [4]models.ChaseBandProfile) leagueProfile {
	var balls, runs int
	for _, band := range bands {
		balls += band.Balls
		runs += band.Runs
	}

	profile := leagueProfile{runsPerBall: 1.3}
	if balls > 0 {
		profile.runsPerBall = float64(runs) / float64(balls)
	}
	for i, band := range bands {
		prior := fallbackPrior
		if band.Balls > 0 {
			prior.relative = float64(band.Runs) / float64(band.Balls) / profile.runsPerBall
			prior.wicketRate = float64(band.Dismissals) / float64(band.Balls)
			for o, count := range band.Outcomes {
				prior.shape[o] = float64(count) / float64(band.Balls)
			}
		}
		profile.bands[i] = prior
	}
	return profile
}

// band is the part of the order a batting position belongs to.
func band(position int) int {
	switch {
	case position <= 2:
		return 0
	case position <= 4:
		return 1
	case position <= 7:
		return 2
	default:
		return 3
	}
}

// newCard rates a player. baseline is the league's runs per ball in his
// season; his record is blended with priorBalls of the average batter in his
// usual part of the order.
func newCard(player models.ChaseSquadPlayer, matches int, baseline float64, profile leagueProfile) Card {
	prior := profile.bands[band(player.PrimaryPosition)]
	weight := float64(player.Balls + priorBalls)

	card := Card{
		Player:      player.Player,
		Slug:        player.Slug,
		Innings:     player.Innings,
		Runs:        player.Runs,
		Balls:       player.Balls,
		Dismissals:  player.Dismissals,
		Fours:       &player.Outcomes[4],
		Sixes:       &player.Outcomes[5],
		Positions:   player.Positions,
		BowlBalls:   player.BowlBalls,
		BowlRuns:    player.BowlRuns,
		BowlWickets: player.BowlWickets,
		IsBowler:    player.BowlBalls >= bowlerMinBalls,
	}

	card.Role = playerRole(player, matches)

	priorRuns := priorBalls * prior.relative * baseline
	card.Rating = (float64(player.Runs) + priorRuns) / weight / baseline
	card.WicketRate = (float64(player.Dismissals) + priorBalls*prior.wicketRate) / weight
	for o, count := range player.Outcomes {
		card.Shape[o] = (float64(count) + priorBalls*prior.shape[o]) / weight
	}
	return card
}

// ballOdds are the chances of each outcome of a ball a batter faces.
type ballOdds struct {
	wicket float64
	runs   [6]float64
}

func (o ballOdds) runsPerBall() float64 {
	total := 0.0
	for i, chance := range o.runs {
		total += chance * float64(outcomeRuns[i])
	}
	return total
}

// odds turns a card into ball-by-ball chances for the chase. The batter aims
// at pace * Rating^ratingPower * scoring runs per ball and gets there by
// hitting more (or fewer) boundaries than he really did, keeping his own mix
// of dots, ones, twos and threes, and of fours against sixes.
func (c Card) odds(pace, scoring float64) ballOdds {
	wicket := math.Min(maxWicketChance, c.WicketRate*wicketRisk)
	live := 1 - wicket
	target := math.Pow(c.Rating, ratingPower) * pace * scoring

	rotation := c.Shape[0] + c.Shape[1] + c.Shape[2] + c.Shape[3]
	boundaries := c.Shape[4] + c.Shape[5]
	if rotation <= 0 || boundaries <= 0 {
		// Only possible for a hand-built card: the league prior always has
		// both.
		return fallbackCard(c).odds(pace, scoring)
	}

	rotationRuns := (c.Shape[1] + 2*c.Shape[2] + 3*c.Shape[3]) / rotation
	boundaryRuns := (4*c.Shape[4] + 6*c.Shape[5]) / boundaries

	// share is the chance that a ball goes for four or six.
	share := (target - live*rotationRuns) / (boundaryRuns - rotationRuns)
	share = math.Max(0, math.Min(share, maxBoundaryShare*live))

	odds := ballOdds{wicket: wicket}
	for o := 0; o < 4; o++ {
		odds.runs[o] = (live - share) * c.Shape[o] / rotation
	}
	odds.runs[4] = share * c.Shape[4] / boundaries
	odds.runs[5] = share * c.Shape[5] / boundaries
	return odds
}

func fallbackCard(c Card) Card {
	c.Shape = fallbackPrior.shape
	return c
}

// Roles a card can carry.
const (
	RoleBatter     = "batter"
	RoleAllRounder = "all-rounder"
	RoleBowler     = "bowler"
	// RolePartTimer is a batter who bowled enough to count as a bowler in
	// the game without it being a real part of his job: Sehwag's seven overs
	// of off-spin, not Pollard's forty.
	RolePartTimer = "part-timer"
)

// playerRole labels a player from his season for a team that played matches
// games. Anyone with bowlerMinBalls is a bowler for the game's five-bowler
// rule; the label says which kind. He is a regular batter if he usually
// batted in the top seven and faced about four balls a match, and a regular
// bowler if he bowled about eight balls a match. Both make an all-rounder; a
// regular batter with less bowling than that is a part-timer.
func playerRole(player models.ChaseSquadPlayer, matches int) string {
	if player.BowlBalls < bowlerMinBalls {
		return RoleBatter
	}
	regularBatter := player.PrimaryPosition >= 1 && player.PrimaryPosition <= allRounderLowestPosition &&
		player.Balls >= seasonShare(matches, regularBatterBallsPerMatch, regularBatterMaxBalls)
	if !regularBatter {
		return RoleBowler
	}
	if player.BowlBalls >= seasonShare(matches, regularBowlerBallsPerMatch, regularBowlerMaxBalls) {
		return RoleAllRounder
	}
	return RolePartTimer
}

// seasonShare is perMatch balls for every match the team played, capped so
// that a long season does not ask for more than limit.
func seasonShare(matches, perMatch, limit int) int {
	return min(matches*perMatch, limit)
}

// roleOf is a card's label, falling back on what cards stored before roles
// could say.
func (c Card) roleOf() string {
	if c.Role != "" {
		return c.Role
	}
	if c.IsBowler {
		return RoleBowler
	}
	return RoleBatter
}
