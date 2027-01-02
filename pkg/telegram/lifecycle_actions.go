package telegram

import (
	"errors"
	"fmt"

	"github.com/smith3v/dash14/pkg/storage"
)

const (
	startSet     = "game:set:start"
	startMatch   = "game:start"
	startNextSet = "game:set:start_next"
	finishSet    = "game:set:finish"
	finishMatch  = "game:finish"
)

var errLifecycleActionUnavailable = errors.New("That match action is no longer available. Check the current match state.")

func isLifecycleAction(action string) bool {
	switch action {
	case startMatch, startSet, startNextSet, finishSet, finishMatch:
		return true
	default:
		return false
	}
}

func nextLifecycleAction(match *storage.Game, set *storage.GameSet) string {
	return callbackFor(match.ControlState(set).Next())
}

// callbackRevision identifies the displayed set and phase within a control message.
func callbackRevision(match *storage.Game, set *storage.GameSet) string {
	revision := fmt.Sprintf("%x/%x/%s", match.CurrentSetNumber, activeSetID(set), match.Status)
	if match.ControlEpoch != 0 {
		revision += fmt.Sprintf("/%x", match.ControlEpoch)
	}
	return revision + firstSetSuffix(match, set)
}

func gameCallbackData(action string, match *storage.Game, set *storage.GameSet) string {
	return action + "|" + callbackRevision(match, set)
}

func activeSetID(set *storage.GameSet) uint {
	if set == nil || set.IsFinished {
		return 0
	}
	return set.ID
}

// The set number identifies intermissions, which have no active set ID.
func lifecycleRevision(match *storage.Game, set *storage.GameSet) string {
	revision := fmt.Sprintf("%d/%d/%d/%d", match.CurrentSetNumber, activeSetID(set), match.HomeTeamID, match.GuestTeamID)
	return revision + firstSetSuffix(match, set)
}

// Distinguish the new opening phase from the break after set one while
// preserving existing Telegram buttons and panel revisions.
func firstSetSuffix(match *storage.Game, set *storage.GameSet) string {
	if match.EffectivePhase(activeSetID(set) != 0) == storage.GamePhaseBeforeFirstSet {
		return "/first"
	}
	return ""
}

func lifecycleActionLabel(action string) string {
	switch action {
	case startMatch:
		return "Start the game"
	case startSet:
		return "Start first set"
	case startNextSet:
		return "Start next set"
	case finishSet:
		return "Finish the set"
	case finishMatch:
		return "Finish the game"
	default:
		return ""
	}
}
