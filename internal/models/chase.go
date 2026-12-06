package models

import (
	"encoding/json"
	"time"
)

// ChaseSquadRef is one squad the wheel can land on: a team in one season of
// a league.
type ChaseSquadRef struct {
	League  string
	Season  string
	Team    string
	Matches int
}

// ChaseSquadPlayer is a player's record for one team in one season: what he
// did with the bat, where he batted, and how much he bowled.
type ChaseSquadPlayer struct {
	Player          string
	Slug            string
	Innings         int
	Positions       []int
	PrimaryPosition int
	Balls           int
	Runs            int
	Dismissals      int
	// Outcomes counts the balls faced that brought 0, 1, 2, 3, 4 and 6 runs
	// off the bat (a five counts as a four, seven or more as a six).
	Outcomes [6]int
	// Fours and Sixes are exact boundary counts; Outcomes groups unusual
	// boundary totals with fours and sixes for the simulation.
	Fours       int
	Sixes       int
	BowlBalls   int
	BowlRuns    int
	BowlWickets int
}

// ChaseBandProfile is how a league's batters score in one band of the order
// (openers, 3-4, 5-7, 8-11) across every season.
type ChaseBandProfile struct {
	Balls      int
	Runs       int
	Dismissals int
	Outcomes   [6]int
}

// ChaseRunRecord is a stored game. State, Lineup and Result are JSON owned by
// the chase service.
type ChaseRunRecord struct {
	ID          string
	League      string
	Seed        int64
	Version     int
	State       json.RawMessage
	Lineup      json.RawMessage
	Result      json.RawMessage
	Finished    bool
	SubmittedAt *time.Time
}

// ChaseRunOutcome is what a finished run stores next to its JSON, for the
// leaderboard to sort on.
type ChaseRunOutcome struct {
	Runs    int
	Wickets int
	Balls   int
	Chased  bool
}

// ChaseLeaderboardRow is a submitted run with its rank.
type ChaseLeaderboardRow struct {
	Rank        int
	ID          string
	Runs        int
	Wickets     int
	Balls       int
	Chased      bool
	Lineup      json.RawMessage
	SubmittedAt time.Time
}

type ChaseLeague struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Gender      string `json:"gender"`
	Squads      int    `json:"squads"`
	FirstSeason string `json:"firstSeason"`
	LastSeason  string `json:"lastSeason"`
}

type ChaseLeaguesResponse struct {
	Target          int           `json:"target"`
	BowlersRequired int           `json:"bowlersRequired"`
	Data            []ChaseLeague `json:"data"`
}

// ChasePlayer is a player card: his real record for that team and season,
// and what the chase engine expects from him.
type ChasePlayer struct {
	Player     string   `json:"player"`
	Slug       string   `json:"slug,omitempty"`
	Innings    int      `json:"innings"`
	Runs       int      `json:"runs"`
	Balls      int      `json:"balls"`
	Average    *float64 `json:"average"`
	StrikeRate float64  `json:"strikeRate"`
	Fours      *int     `json:"fours,omitempty"`
	Sixes      *int     `json:"sixes,omitempty"`
	Positions  []int    `json:"positions"`
	IsBowler   bool     `json:"isBowler"`
	// Role is "batter", "all-rounder", "bowler" or "part-timer" (a batter
	// whose bowling counts for the game but was not a regular job).
	Role string `json:"role"`
	// Overs, Wickets and Economy are his bowling for that team and season.
	Overs   string   `json:"overs"`
	Wickets int      `json:"wickets"`
	Economy *float64 `json:"economy"`
	// ChaseStrikeRate is the strike rate he is expected to bat at in the
	// chase; BallsPerWicket is how long he is expected to last.
	ChaseStrikeRate float64 `json:"chaseStrikeRate"`
	BallsPerWicket  float64 `json:"ballsPerWicket"`
}

type ChaseOfferPlayer struct {
	ChasePlayer
	// EligibleSlots are the open batting positions he can take. Empty when
	// he can't be picked (already in the XI, or his positions are filled).
	EligibleSlots []int `json:"eligibleSlots"`
}

type ChaseOffer struct {
	Team    string             `json:"team"`
	Season  string             `json:"season"`
	Spin    int                `json:"spin"`
	Players []ChaseOfferPlayer `json:"players"`
}

type ChaseLineupSlot struct {
	Slot   int          `json:"slot"`
	Team   string       `json:"team,omitempty"`
	Season string       `json:"season,omitempty"`
	Player *ChasePlayer `json:"player"`
}

type ChaseBattingRow struct {
	Slot   int    `json:"slot"`
	Player string `json:"player"`
	Runs   int    `json:"runs"`
	Balls  int    `json:"balls"`
	Fours  int    `json:"fours"`
	Sixes  int    `json:"sixes"`
	// Status is "out", "not out" or "did not bat".
	Status string `json:"status"`
}

type ChaseOver struct {
	Over    int `json:"over"`
	Runs    int `json:"runs"`
	Wickets int `json:"wickets"`
	// Score and Out are the innings totals at the end of the over.
	Score int `json:"score"`
	Out   int `json:"out"`
	// Balls are the deliveries in order: "0"-"6", "W" or "wd".
	Balls []string `json:"balls"`
}

type ChaseFallOfWicket struct {
	Wicket int    `json:"wicket"`
	Player string `json:"player"`
	Score  int    `json:"score"`
	Over   string `json:"over"`
}

type ChaseResult struct {
	Target  int    `json:"target"`
	Runs    int    `json:"runs"`
	Wickets int    `json:"wickets"`
	Balls   int    `json:"balls"`
	Overs   string `json:"overs"`
	Chased  bool   `json:"chased"`
	// Bowlers is how many of the XI were bowlers; ScoringPenaltyPct is what
	// a shortfall cost every batter.
	Bowlers           int                 `json:"bowlers"`
	ScoringPenaltyPct int                 `json:"scoringPenaltyPct"`
	Batting           []ChaseBattingRow   `json:"batting"`
	OverLog           []ChaseOver         `json:"overLog"`
	FallOfWickets     []ChaseFallOfWicket `json:"fallOfWickets"`
}

type ChaseRunResponse struct {
	ID     string `json:"id"`
	League string `json:"league"`
	Target int    `json:"target"`
	// Status is "drafting" or "finished".
	Status          string            `json:"status"`
	PicksMade       int               `json:"picksMade"`
	RerollsLeft     int               `json:"rerollsLeft"`
	Bowlers         int               `json:"bowlers"`
	BowlersRequired int               `json:"bowlersRequired"`
	Lineup          []ChaseLineupSlot `json:"lineup"`
	Offer           *ChaseOffer       `json:"offer"`
	Result          *ChaseResult      `json:"result"`
	Submitted       bool              `json:"submitted"`
	Rank            *int              `json:"rank"`
}

type ChaseLeaderboardPlayer struct {
	Slot     int    `json:"slot"`
	Player   string `json:"player"`
	Team     string `json:"team"`
	Season   string `json:"season"`
	IsBowler bool   `json:"isBowler"`
	Role     string `json:"role,omitempty"`
}

type ChaseLeaderboardEntry struct {
	Rank        int                      `json:"rank"`
	ID          string                   `json:"id"`
	Runs        int                      `json:"runs"`
	Wickets     int                      `json:"wickets"`
	Balls       int                      `json:"balls"`
	Overs       string                   `json:"overs"`
	Chased      bool                     `json:"chased"`
	Lineup      []ChaseLeaderboardPlayer `json:"lineup"`
	SubmittedAt time.Time                `json:"submittedAt"`
}

type ChaseLeaderboardResponse struct {
	League string `json:"league"`
	Period string `json:"period"`
	Target int    `json:"target"`
	// Total is every submitted run in the period, not just those listed.
	Total int                     `json:"total"`
	Data  []ChaseLeaderboardEntry `json:"data"`
	// Mine are the requested runs (ids=...), wherever they rank.
	Mine []ChaseLeaderboardEntry `json:"mine"`
}
