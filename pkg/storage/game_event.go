package storage

import (
	"fmt"
	"time"
)

// GameEventKind identifies one entry in a game's append-only event log.
type GameEventKind string

const (
	// GameEventGameStart is recorded when a planned game starts.
	GameEventGameStart GameEventKind = "game_start"
	// GameEventSetStart is recorded when a set is created.
	GameEventSetStart GameEventKind = "set_start"
	// GameEventPoint is recorded when a team scores a point.
	GameEventPoint GameEventKind = "point"
	// GameEventCorrection is recorded when an operator removes a point.
	GameEventCorrection GameEventKind = "correction"
	// GameEventSideSwitch is recorded when the overlay sides swap, either
	// manually or by the set 5 rule.
	GameEventSideSwitch GameEventKind = "side_switch"
	// GameEventSetEnd is recorded when an admin confirms a set result.
	GameEventSetEnd GameEventKind = "set_end"
	// GameEventGameEnd is recorded when an admin confirms the match result.
	GameEventGameEnd GameEventKind = "game_end"
)

// Event team values.
const (
	EventTeamHome  = "home"
	EventTeamGuest = "guest"
)

// GameEvent is one timestamped change of a game. Rows are only ever appended,
// in the same transaction as the change they describe, so the log can be
// replayed to reconstruct every rally and lifecycle transition.
type GameEvent struct {
	ID     uint `gorm:"primarykey"`
	GameID uint `gorm:"not null;index:idx_game_events_game,priority:1"`
	// SetNumber is the set the event belongs to, or 0 for game-level events
	// that happen outside a set.
	SetNumber int           `gorm:"not null;default:0"`
	Kind      GameEventKind `gorm:"not null"`
	// Team is "home" or "guest" for points and corrections, empty otherwise.
	Team string `gorm:"not null;default:''"`
	// HomeScore and GuestScore are the set score after the event.
	HomeScore  int `gorm:"not null;default:0"`
	GuestScore int `gorm:"not null;default:0"`
	// HomeSide is the home team's overlay side after the event.
	HomeSide string `gorm:"not null;default:''"`
	// At is the UTC time the change was committed.
	At time.Time `gorm:"not null;index:idx_game_events_game,priority:2"`
}

// AppendEvent adds an event to the game log, stamping it with the current
// time when At is zero.
func (r *GameRepository) AppendEvent(event *GameEvent) error {
	if event.At.IsZero() {
		event.At = time.Now().UTC()
	}
	if err := r.db.Create(event).Error; err != nil {
		return fmt.Errorf("storage: append %s event for game %d: %w", event.Kind, event.GameID, err)
	}
	return nil
}

// ListEventsByGameID returns a game's events in the order they were recorded.
func (r *GameRepository) ListEventsByGameID(gameID uint) ([]GameEvent, error) {
	var events []GameEvent
	if err := r.db.Where("game_id = ?", gameID).Order("id ASC").Find(&events).Error; err != nil {
		return nil, fmt.Errorf("storage: list events for game %d: %w", gameID, err)
	}
	return events, nil
}

// ListGames returns all games, newest first.
func (r *GameRepository) ListGames() ([]Game, error) {
	var games []Game
	if err := r.db.Order("id DESC").Find(&games).Error; err != nil {
		return nil, fmt.Errorf("storage: list games: %w", err)
	}
	return games, nil
}

// GetLatestGame returns the current game, or the most recently finished one
// when none is active. It returns nil, nil when no game exists.
func (r *GameRepository) GetLatestGame() (*Game, error) {
	game, err := r.GetCurrentGame()
	if err != nil || game != nil {
		return game, err
	}
	var games []Game
	if err := r.db.Order("id DESC").Limit(1).Find(&games).Error; err != nil {
		return nil, fmt.Errorf("storage: get latest game: %w", err)
	}
	if len(games) == 0 {
		return nil, nil
	}
	return &games[0], nil
}
