package telegram

import "github.com/smith3v/dash14/pkg/game"

const (
	scoreHomeUp    = "game:home:+1"
	scoreHomeDown  = "game:home:-1"
	scoreGuestUp   = "game:guest:+1"
	scoreGuestDown = "game:guest:-1"
	switchSides    = "game:reverse"
)

func isScoringAction(action string) bool {
	switch action {
	case scoreHomeUp, scoreHomeDown, scoreGuestUp, scoreGuestDown, switchSides:
		return true
	default:
		return false
	}
}

// Callback strings are part of the Telegram and Mini App wire format.
var commands = map[string]game.Action{
	startMatch: game.StartMatch, startSet: game.StartSet, startNextSet: game.NextSet,
	finishSet: game.FinishSet, finishMatch: game.FinishMatch, switchSides: game.SwitchSides,
	scoreHomeUp: game.AddHome, scoreGuestUp: game.AddGuest,
	scoreHomeDown: game.RemoveHome, scoreGuestDown: game.RemoveGuest,
}

func callbackFor(a game.Action) string {
	for callback, action := range commands {
		if action == a {
			return callback
		}
	}
	return ""
}
