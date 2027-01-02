package game

import "errors"

// Action is a logical match command, independent of transport and storage.
type Action string

const (
	StartMatch  Action = "start_match"
	StartSet    Action = "start_set"
	NextSet     Action = "start_next_set"
	FinishSet   Action = "finish_set"
	FinishMatch Action = "finish_match"
	SwitchSides Action = "switch_sides"
	AddHome     Action = "add_home"
	AddGuest    Action = "add_guest"
	RemoveHome  Action = "remove_home"
	RemoveGuest Action = "remove_guest"
)

var ErrIllegalAction = errors.New("game: action unavailable")

// State contains a snapshot. A zero SetNumber in Set means no active set.
type State struct {
	Game GameState
	Set  SetState
}

// Next returns the only available lifecycle command, if any.
func (s State) Next() Action {
	g := s.Game
	switch g.Phase {
	case PhasePlanned:
		return StartMatch
	case PhaseBeforeFirstSet:
		return StartSet
	case PhaseSetInProgress:
		if s.Set.SetNumber == g.CurrentSetNumber && !s.Set.IsFinished && IsSetFinishable(s.Set.SetScore) {
			return FinishSet
		}
	case PhaseBetweenSets:
		if IsGameFinishEligible(g) {
			return FinishMatch
		}
		if canStartNextSet(g) {
			return NextSet
		}
	}
	return ""
}

func (s State) Allows(a Action) bool {
	if a == SwitchSides {
		return s.Game.Phase != PhaseFinished
	}
	switch a {
	case AddHome, AddGuest, RemoveHome, RemoveGuest:
		if s.Game.Phase != PhaseSetInProgress || s.Set.IsFinished || s.Set.SetNumber != s.Game.CurrentSetNumber {
			return false
		}
		switch a {
		case RemoveHome:
			return s.Set.canRemove(s.Set.HomeScore, s.Set.GuestScore)
		case RemoveGuest:
			return s.Set.canRemove(s.Set.GuestScore, s.Set.HomeScore)
		default:
			return !IsSetFinishable(s.Set.SetScore)
		}
	default:
		return a != "" && s.Next() == a
	}
}

// Apply computes the next snapshot without writing history or mutating the caller.
func (s State) Apply(a Action) (State, error) {
	if !s.Allows(a) {
		return s, ErrIllegalAction
	}
	var err error
	switch a {
	case StartMatch:
		s.Game, err = StartPlannedGame(s.Game)
	case StartSet:
		s.Game.Phase = PhaseSetInProgress
		s.Set = SetState{SetScore: SetScore{SetNumber: 1}}
	case NextSet:
		s.Game, s.Set, err = StartNextSet(s.Game)
	case FinishSet:
		result, e := ConfirmSetFinished(s.Game, s.Set)
		if e != nil {
			return s, e
		}
		s.Game = result.Game
		s.Set = SetState{}
	case FinishMatch:
		result, e := ConfirmGameFinished(s.Game)
		if e != nil {
			return s, e
		}
		s.Game = result.Game
	case SwitchSides:
		s.Game = ReverseOverlaySides(s.Game).Game
	default:
		var result ScoreResult
		switch a {
		case AddHome:
			result = IncrementHome(s.Set.SetScore)
		case AddGuest:
			result = IncrementGuest(s.Set.SetScore)
		case RemoveHome:
			result = DecrementHome(s.Set.SetScore)
		case RemoveGuest:
			result = DecrementGuest(s.Set.SetScore)
		}
		s.Set.SetScore = result.Set
		if result.SideSwitch {
			s.Game = ReverseOverlaySides(s.Game).Game
			s.Game.SideSwitchedInSet5 = true
		}
	}
	return s, err
}
