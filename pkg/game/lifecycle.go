package game

import "fmt"

const (
	minSetsBeforeFinish = 4
)

// IsSetFinishable returns whether the given SetScore can be confirmed as
// finished. It is the exported equivalent of the unexported isFinishable
// helper used by the scoring layer.
func IsSetFinishable(s SetScore) bool {
	return isFinishable(s)
}

// StartPlannedGame transitions a game from planned to in_progress.
// Set one starts at 0–0 with the planned sides.
func StartPlannedGame(g GameState) (GameState, SetState, error) {
	if g.Phase != PhasePlanned {
		return g, SetState{}, ErrIllegalAction
	}
	g.Status = "in_progress"
	g.Phase = PhaseSetInProgress
	g.CurrentSetNumber = 1
	g.HomeSetsWon, g.GuestSetsWon = 0, 0
	g.SideSwitchedInSet5 = false
	return g, SetState{SetScore: SetScore{SetNumber: 1}}, nil
}

func canStartNextSet(g GameState) bool {
	if g.CurrentSetNumber == 4 {
		return g.HomeSetsWon == 2 && g.GuestSetsWon == 2
	}
	return g.CurrentSetNumber >= 1 && g.CurrentSetNumber < 4 && g.HomeSetsWon+g.GuestSetsWon == g.CurrentSetNumber
}

// ConfirmSetFinished marks the current set as done and updates sets won.
// If the match continues, the game moves into the between-sets phase and the
// next set is not created until StartNextSet is called explicitly.
// Returns an error if the set is not finishable (isFinishable returns false)
// or if the set is already finished.
func ConfirmSetFinished(g GameState, s SetState) (ConfirmSetResult, error) {
	if g.Phase != PhaseSetInProgress {
		return ConfirmSetResult{}, fmt.Errorf(
			"game: ConfirmSetFinished requires phase %q, got %q",
			PhaseSetInProgress, g.Phase,
		)
	}
	if s.IsFinished {
		return ConfirmSetResult{}, fmt.Errorf(
			"game: ConfirmSetFinished: set %d is already finished",
			s.SetNumber,
		)
	}
	if !isFinishable(s.SetScore) {
		return ConfirmSetResult{}, fmt.Errorf(
			"game: ConfirmSetFinished: set %d score %d-%d is not finishable",
			s.SetNumber, s.HomeScore, s.GuestScore,
		)
	}

	// Mark the set finished.
	s.IsFinished = true

	// Increment the winning team's sets won counter.
	if s.HomeScore > s.GuestScore {
		g.HomeSetsWon++
	} else {
		g.GuestSetsWon++
	}

	// We always play at least four sets. A fifth set is played only if the
	// set score is 2-2 after four completed sets.
	g.Phase = PhaseBetweenSets
	if IsGameFinishEligible(g) {
		return ConfirmSetResult{
			Game:         g,
			NextSet:      nil,
			PromptFinish: true,
		}, nil
	}

	return ConfirmSetResult{
		Game:         g,
		NextSet:      nil,
		PromptFinish: false,
	}, nil
}

// StartNextSet transitions a between-sets game into active play again.
// It increments the current set number, swaps sides for the new set, and
// returns the fresh next SetState.
func StartNextSet(g GameState) (GameState, SetState, error) {
	if g.Phase != PhaseBetweenSets {
		return GameState{}, SetState{}, fmt.Errorf(
			"game: StartNextSet requires phase %q, got %q",
			PhaseBetweenSets, g.Phase,
		)
	}
	if !canStartNextSet(g) {
		return GameState{}, SetState{}, ErrIllegalAction
	}

	g.HomeSide, g.GuestSide = g.GuestSide, g.HomeSide
	g.CurrentSetNumber++
	g.Phase = PhaseSetInProgress

	s := SetState{
		SetScore: SetScore{
			SetNumber: g.CurrentSetNumber,
		},
	}
	if g.CurrentSetNumber == 5 {
		s.SideSwitchedInSet5 = g.SideSwitchedInSet5
	}

	return g, s, nil
}

// IsGameFinishEligible reports whether the match can be confirmed finished
// under the competition rule:
//   - at least four completed sets are required
//   - if four sets are completed at 2-2, set 5 must be played
func IsGameFinishEligible(g GameState) bool {
	completedSets := g.HomeSetsWon + g.GuestSetsWon
	if completedSets < minSetsBeforeFinish {
		return false
	}
	if completedSets == minSetsBeforeFinish {
		return !(g.HomeSetsWon == 2 && g.GuestSetsWon == 2)
	}
	return true
}

// ConfirmGameFinished marks the game as finished.
// Returns an error if the game has not met finish eligibility yet, or if the
// game is already finished.
func ConfirmGameFinished(g GameState) (ConfirmGameResult, error) {
	if g.Phase == PhaseFinished || g.Status == "finished" {
		return ConfirmGameResult{}, fmt.Errorf(
			"game: ConfirmGameFinished: game is already finished",
		)
	}
	if g.Phase != PhaseBetweenSets {
		return ConfirmGameResult{}, fmt.Errorf(
			"game: ConfirmGameFinished requires phase %q, got %q",
			PhaseBetweenSets, g.Phase,
		)
	}

	if !IsGameFinishEligible(g) {
		return ConfirmGameResult{}, fmt.Errorf(
			"game: ConfirmGameFinished: not eligible yet (home=%d, guest=%d, completed=%d)",
			g.HomeSetsWon, g.GuestSetsWon, g.HomeSetsWon+g.GuestSetsWon,
		)
	}

	g.Status = "finished"
	g.Phase = PhaseFinished
	return ConfirmGameResult{Game: g}, nil
}

// ReverseOverlaySides swaps HomeSide and GuestSide in the GameState.
// Can be called at any time.
func ReverseOverlaySides(g GameState) ReverseResult {
	g.HomeSide, g.GuestSide = g.GuestSide, g.HomeSide
	return ReverseResult{Game: g}
}
