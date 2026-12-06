package chase

import (
	"testing"

	"github.com/shahparshva72/boundary-bytes-go-backend/internal/models"
)

func TestPlayerRole(t *testing.T) {
	tests := []struct {
		name     string
		position int
		balls    int
		bowled   int
		matches  int
		want     string
	}{
		{"Kohli 2016: barely bowled", 2, 640, 6, 16, RoleBatter},
		{"Dube 2026: five overs is not enough", 6, 170, 30, 14, RoleBatter},
		{"Pollard 2009/10: bats six, 37 overs", 6, 147, 222, 16, RoleAllRounder},
		{"Russell 2024", 4, 120, 176, 14, RoleAllRounder},
		{"Narine 2024: opens and bowls four", 2, 270, 330, 14, RoleAllRounder},
		{"Sehwag 2007/08: eleven overs", 2, 250, 66, 14, RolePartTimer},
		{"Maxwell 2021: sixteen overs", 4, 356, 96, 15, RolePartTimer},
		{"Bumrah 2024", 11, 12, 311, 14, RoleBowler},
		{"Cummins 2024: runs from nine", 9, 95, 136, 16, RoleBowler},
		{"Ashwin 2025: sent up the order, 30 balls", 4, 30, 186, 14, RoleBowler},
		{"short season: eight matches", 5, 40, 70, 8, RoleAllRounder},
		{"short season: too little batting", 5, 20, 70, 8, RoleBowler},
		{"never batted", 0, 0, 240, 14, RoleBowler},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			player := models.ChaseSquadPlayer{PrimaryPosition: tt.position, Balls: tt.balls, BowlBalls: tt.bowled}
			if got := playerRole(player, tt.matches); got != tt.want {
				t.Errorf("playerRole() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRoleOfOldCards(t *testing.T) {
	if got := (Card{IsBowler: true}).roleOf(); got != RoleBowler {
		t.Errorf("old bowler card = %q, want %q", got, RoleBowler)
	}
	if got := (Card{}).roleOf(); got != RoleBatter {
		t.Errorf("old batter card = %q, want %q", got, RoleBatter)
	}
}

func TestNewCardUsesExactBoundaryCounts(t *testing.T) {
	player := models.ChaseSquadPlayer{
		Player:          "X",
		Positions:       []int{3},
		PrimaryPosition: 3,
		Balls:           100,
		Runs:            130,
		Dismissals:      5,
		Outcomes:        [6]int{40, 30, 5, 0, 15, 10},
		Fours:           12,
		Sixes:           8,
	}
	card := newCard(player, 14, 1.3, testProfile())
	if card.Fours == nil || *card.Fours != 12 || card.Sixes == nil || *card.Sixes != 8 {
		t.Fatalf("card boundaries = %v/%v, want 12/8", card.Fours, card.Sixes)
	}
}
