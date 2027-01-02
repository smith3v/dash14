package game

import "testing"

func TestControlMatch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		winners []Action
	}{
		{"four straight sets", []Action{AddHome, AddHome, AddHome, AddHome}},
		{"four sets with one loss", []Action{AddGuest, AddHome, AddHome, AddHome}},
		{"decider", []Action{AddHome, AddGuest, AddGuest, AddHome, AddGuest}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := State{Game: GameState{Phase: PhasePlanned, Status: "planned", CurrentSetNumber: 1, HomeSide: "left", GuestSide: "right"}}
			play := func(a Action) {
				t.Helper()
				next, err := s.Apply(a)
				if err != nil {
					t.Fatalf("%s from %+v: %v", a, s, err)
				}
				s = next
			}
			reject := func(a Action) {
				t.Helper()
				if next, err := s.Apply(a); err != ErrIllegalAction || next != s {
					t.Fatalf("expected rejection of %s from %+v", a, s)
				}
			}
			reject(StartSet)
			play(StartMatch)
			reject(AddHome)
			reject(NextSet)
			play(StartSet)
			for i, winner := range tc.winners {
				if i > 0 {
					reject(FinishMatch)
					play(NextSet)
				}
				if s.Set.SetNumber != i+1 {
					t.Fatal(s)
				}
				reject(RemoveHome)
				reject(FinishSet)
				target := 25
				if i == 4 {
					target = 15
				}
				for range target - 1 {
					play(AddHome)
					play(AddGuest)
				}
				play(winner)
				reject(FinishSet)
				play(winner)
				reject(AddHome)
				reject(AddGuest)
				reject(NextSet)
				play(FinishSet)
				reject(FinishSet)
				reject(AddHome)
			}
			reject(NextSet)
			play(FinishMatch)
			reject(StartMatch)
			reject(SwitchSides)
		})
	}
}
