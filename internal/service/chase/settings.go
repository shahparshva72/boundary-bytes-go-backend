// Package chase is the "Chase 300" game: draft an XI one squad at a time from
// a league's history, then see whether it chases 300 in 20 overs.
//
// The whole game runs here. The API draws each squad, checks each pick and
// plays the chase, so a run on the leaderboard is always a real draft and a
// real simulation. Runs carry nothing that identifies the player.
package chase

const (
	// Target is the score to chase in 20 overs, for every league.
	Target = 300
	// BowlersRequired is how many of the XI must be bowlers. A side short of
	// that bats on, but every missing bowler costs it missingBowlerPenalty of
	// its scoring.
	BowlersRequired = 5

	lineupSize           = 11
	inningsBalls         = 120
	startingRerolls      = 2
	missingBowlerPenalty = 0.08

	// A squad is a team-season with at least minSquadMatches matches; a
	// league needs minLeagueSquads of them to be playable.
	minSquadMatches = 5
	minLeagueSquads = 10

	// bowlerMinBalls is the bowling (10 overs) that makes a player a bowler
	// for that team in that season.
	bowlerMinBalls = 60

	// A regular batter usually batted at allRounderLowestPosition or higher
	// and faced regularBatterBallsPerMatch balls for every match his team
	// played (never more than regularBatterMaxBalls). A regular bowler bowled
	// regularBowlerBallsPerMatch balls a match (never more than
	// regularBowlerMaxBalls). These only decide the label on a card.
	allRounderLowestPosition   = 7
	regularBatterBallsPerMatch = 4
	regularBatterMaxBalls      = 60
	regularBowlerBallsPerMatch = 8
	regularBowlerMaxBalls      = 120

	// priorBalls is how many balls of an average batter in his part of the
	// order are mixed into a player's record, so that a 20-ball cameo is not
	// rated like a 300-ball season.
	priorBalls = 60

	// ratingPower widens the gap between a league's best hitters and the
	// rest, so that who is drafted decides the chase more than luck does.
	ratingPower = 1.5

	// wicketRisk raises every batter's chance of getting out: chasing 15 an
	// over means taking more risks than he did in the real season.
	wicketRisk = 1.1
	// maxWicketChance caps the chance of a wicket on any ball.
	maxWicketChance = 0.5
	// maxBoundaryShare caps how many of a batter's scoring balls can be
	// boundaries.
	maxBoundaryShare = 0.8
	// extraBallChance is the chance that a delivery is a wide or no-ball.
	extraBallChance = 0.04
)

// LeagueSetting makes a league playable.
type LeagueSetting struct {
	Code string
	// Pace is the runs per ball an average batter of the league scores at in
	// the chase. A player's rating is his real scoring rate relative to the
	// league in his season, and he scores at Pace * rating^ratingPower. That
	// makes 300 equally hard in a high-scoring men's league and a
	// lower-scoring women's one. Tune it with cmd/chase-calibrate.
	Pace float64
}

// leagueSettings are the franchise T20 leagues the game is played in, in the
// order they are listed. Domestic competitions (T20 Blast, Syed Mushtaq Ali
// Trophy, Super Smash, ...) and The Hundred, which is not T20, are left out.
//
// Each pace is where a careful player (cmd/chase-calibrate) chases 300 in
// about one draft in forty.
var leagueSettings = []LeagueSetting{
	{Code: "IPL", Pace: 1.58},
	{Code: "BBL", Pace: 1.64},
	{Code: "PSL", Pace: 1.61},
	{Code: "CPL", Pace: 1.54},
	{Code: "SA20", Pace: 1.58},
	{Code: "ILT20", Pace: 1.50},
	{Code: "MLC", Pace: 1.55},
	{Code: "BPL", Pace: 1.56},
	{Code: "LPL", Pace: 1.61},
	{Code: "NPL", Pace: 1.51},
	{Code: "MSL", Pace: 1.63},
	{Code: "WPL", Pace: 1.69},
	{Code: "WBBL", Pace: 1.63},
	{Code: "WSL", Pace: 1.57},
}

// Settings returns the playable leagues in listing order.
func Settings() []LeagueSetting {
	return append([]LeagueSetting(nil), leagueSettings...)
}

func settingFor(code string) (LeagueSetting, bool) {
	for _, setting := range leagueSettings {
		if setting.Code == code {
			return setting, true
		}
	}
	return LeagueSetting{}, false
}
