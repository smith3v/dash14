package storage

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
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

// ListStartedGames returns up to limit games that have started, newest
// first. A non-zero beforeID returns only games with a lower ID, so callers
// can page through the archive. Planned games are excluded.
func (r *GameRepository) ListStartedGames(beforeID uint, limit int) ([]Game, error) {
	query := r.db.Where("status <> ?", GameStatusPlanned)
	if beforeID != 0 {
		query = query.Where("id < ?", beforeID)
	}
	var games []Game
	if err := query.Order("id DESC").Limit(limit).Find(&games).Error; err != nil {
		return nil, fmt.Errorf("storage: list started games: %w", err)
	}
	return games, nil
}

// GetStartedGameByID returns the game with the given ID if it has started.
// It returns a wrapped gorm.ErrRecordNotFound for a missing or planned game.
func (r *GameRepository) GetStartedGameByID(id uint) (*Game, error) {
	var game Game
	if err := r.db.Where("status <> ?", GameStatusPlanned).First(&game, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("storage: started game %d not found: %w", id, gorm.ErrRecordNotFound)
		}
		return nil, fmt.Errorf("storage: get started game %d: %w", id, err)
	}
	return &game, nil
}

// GetLatestStartedGame returns the game in progress, or the most recently
// finished one when none is in progress. Only one game can be unfinished,
// so the started game with the highest ID is the right one. It returns
// nil, nil when no game has started.
func (r *GameRepository) GetLatestStartedGame() (*Game, error) {
	games, err := r.ListStartedGames(0, 1)
	if err != nil || len(games) == 0 {
		return nil, err
	}
	return &games[0], nil
}
