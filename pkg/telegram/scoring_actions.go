package telegram

import (
	"errors"

	"github.com/smith3v/dash14/pkg/game"
	"github.com/smith3v/dash14/pkg/storage"
)

const (
	scoreHomeUp    = "game:home:+1"
	scoreHomeDown  = "game:home:-1"
	scoreGuestUp   = "game:guest:+1"
	scoreGuestDown = "game:guest:-1"
	switchSides    = "game:reverse"
)

var errSetAwaitingConfirmation = errors.New("The set is ready to finish. Confirm the result or correct the score.")

func isScoringAction(action string) bool {
	switch action {
	case scoreHomeUp, scoreHomeDown, scoreGuestUp, scoreGuestDown, switchSides:
		return true
	default:
		return false
	}
}

// saveScoringAction is shared by the inline controls and the scoring panel.
// Callers check authorization and lifecycle in the enclosing transaction.
func saveScoringAction(repo *storage.GameRepository, match *storage.Game, set *storage.GameSet, action string) error {
	if action == switchSides {
		match.Revision++
		phase := match.EffectivePhase(set != nil)
		applyGameState(match, game.ReverseOverlaySides(toGameState(match, phase)).Game)
		if err := repo.SaveGame(match); err != nil {
			return err
		}
		return appendGameEvent(repo, match, set, storage.GameEventSideSwitch, "")
	}

	score := currentSetScore(match, set)
	if (action == scoreHomeUp || action == scoreGuestUp) && game.IsSetFinishable(score) {
		return errSetAwaitingConfirmation
	}
	// Each action maps to its score change and to the event that records it.
	var result game.ScoreResult
	var kind storage.GameEventKind
	var team string
	switch action {
	case scoreHomeUp:
		result, kind, team = game.IncrementHome(score), storage.GameEventPoint, storage.EventTeamHome
	case scoreHomeDown:
		result, kind, team = game.DecrementHome(score), storage.GameEventCorrection, storage.EventTeamHome
	case scoreGuestUp:
		result, kind, team = game.IncrementGuest(score), storage.GameEventPoint, storage.EventTeamGuest
	case scoreGuestDown:
		result, kind, team = game.DecrementGuest(score), storage.GameEventCorrection, storage.EventTeamGuest
	default:
		return errUnhandledGameCallback
	}

	changed := set.HomeScore != result.Set.HomeScore || set.GuestScore != result.Set.GuestScore
	if changed {
		match.Revision++
		set.HomeScore = result.Set.HomeScore
		set.GuestScore = result.Set.GuestScore
		if err := repo.SaveSet(set); err != nil {
			return err
		}
	}
	if result.SideSwitch {
		match.HomeTeamSide, match.GuestTeamSide = match.GuestTeamSide, match.HomeTeamSide
		match.SideSwitchedInSet5 = result.Set.SideSwitchedInSet5
	}
	if changed || result.SideSwitch {
		if err := repo.SaveGame(match); err != nil {
			return err
		}
	}
	if changed {
		if err := appendGameEvent(repo, match, set, kind, team); err != nil {
			return err
		}
	}
	if result.SideSwitch {
		return appendGameEvent(repo, match, set, storage.GameEventSideSwitch, "")
	}
	return nil
}

// appendGameEvent records a committed change in the game log. A nil or
// finished set yields a game-level event with set number 0, except for
// set_end, which always belongs to the set it closes.
func appendGameEvent(repo *storage.GameRepository, match *storage.Game, set *storage.GameSet, kind storage.GameEventKind, team string) error {
	event := &storage.GameEvent{GameID: match.ID, Kind: kind, Team: team, HomeSide: match.HomeTeamSide}
	if set != nil && (!set.IsFinished || kind == storage.GameEventSetEnd) {
		event.SetNumber = set.SetNumber
		event.HomeScore = set.HomeScore
		event.GuestScore = set.GuestScore
	}
	return repo.AppendEvent(event)
}

func currentSetScore(match *storage.Game, set *storage.GameSet) game.SetScore {
	return game.SetScore{
		HomeScore:          set.HomeScore,
		GuestScore:         set.GuestScore,
		SetNumber:          set.SetNumber,
		SideSwitchedInSet5: match.SideSwitchedInSet5,
	}
}
