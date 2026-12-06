// Package gamelog builds the machine-readable match log served at
// /api/v1/games/{id}/log. Fields are named so that analytics tools and AI
// agents can read the log without extra documentation.
package gamelog

import (
	"time"

	"github.com/smith3v/dash14/pkg/storage"
)

// Version is the log format version. Bump it on incompatible changes.
const Version = 1

// Event types used in Event.Type. They match the stored event kinds.
const (
	TypePoint      = string(storage.GameEventPoint)
	TypeCorrection = string(storage.GameEventCorrection)
	TypeSideSwitch = string(storage.GameEventSideSwitch)
)

// Set history values.
const (
	// HistoryFull means every change since the set started was recorded.
	HistoryFull = "full"
	// HistoryPartial means the set started before event logging existed, so
	// Events lacks the earliest changes.
	HistoryPartial = "partial"
	// HistoryNone means no change of the set was recorded.
	HistoryNone = "none"
)

// Log is the full match log.
type Log struct {
	Version int        `json:"v"`
	ID      uint       `json:"id"`
	Status  string     `json:"status"`
	Home    Team       `json:"home"`
	Guest   Team       `json:"guest"`
	Start   *time.Time `json:"start"`
	End     *time.Time `json:"end"`
	// SetsWon is [home, guest].
	SetsWon [2]int `json:"setsWon"`
	// Winner is "home" or "guest" once the match is finished.
	Winner string `json:"winner,omitempty"`
	// Points is the total points over all sets as [home, guest].
	Points [2]int `json:"points"`
	Sets   []Set  `json:"sets"`
}

// Team identifies one side of the match.
type Team struct {
	Name  string `json:"name"`
	Short string `json:"short"`
	Town  string `json:"town,omitempty"`
}

// Set is one played or active set.
type Set struct {
	Number     int        `json:"number"`
	Start      *time.Time `json:"start"`
	End        *time.Time `json:"end"`
	DurationMs int64      `json:"durationMs,omitempty"`
	HomeSide   string     `json:"homeSide,omitempty"`
	// Score is the final (or current) score as [home, guest].
	Score [2]int `json:"score"`
	// Winner is "home" or "guest" once the set is finished.
	Winner string `json:"winner,omitempty"`
	// History says how much of the set Events covers: HistoryFull,
	// HistoryPartial or HistoryNone.
	History string  `json:"history"`
	Events  []Event `json:"events"`
}

// Event is one recorded change within a set.
type Event struct {
	// OffsetMs is the time since the set's start in milliseconds.
	OffsetMs int64 `json:"offsetMs"`
	// Type is TypePoint, TypeCorrection (a point removed by the operator) or
	// TypeSideSwitch (overlay sides swapped).
	Type string `json:"type"`
	// Team is "home" or "guest" for points and corrections.
	Team string `json:"team,omitempty"`
	// Score is the set score after the event as [home, guest].
	Score [2]int `json:"score"`
	// HomeSide is the home team's overlay side after a side switch.
	HomeSide string `json:"homeSide,omitempty"`
}

// Summary is one entry in the games index.
type Summary struct {
	ID      uint       `json:"id"`
	Status  string     `json:"status"`
	Home    string     `json:"home"`
	Guest   string     `json:"guest"`
	Start   *time.Time `json:"start"`
	SetsWon [2]int     `json:"setsWon"`
}

// Build assembles a Log from persisted rows. sets must be ordered by set
// number and events by insertion order.
func Build(game storage.Game, home, guest storage.Team, sets []storage.GameSet, events []storage.GameEvent) Log {
	log := Log{
		Version: Version,
		ID:      game.ID,
		Status:  string(game.Status),
		Home:    team(home),
		Guest:   team(guest),
		SetsWon: [2]int{game.HomeSetsWon, game.GuestSetsWon},
		Sets:    make([]Set, 0, len(sets)),
	}
	if game.Status == storage.GameStatusFinished {
		log.Winner = winner(game.HomeSetsWon, game.GuestSetsWon)
	}

	bySet := map[int][]storage.GameEvent{}
	for _, event := range events {
		switch event.Kind {
		case storage.GameEventGameStart:
			log.Start = utc(event.At)
		case storage.GameEventGameEnd:
			log.End = utc(event.At)
		default:
			if event.SetNumber > 0 {
				bySet[event.SetNumber] = append(bySet[event.SetNumber], event)
			}
		}
	}

	for _, row := range sets {
		set := buildSet(row, bySet[row.SetNumber])
		log.Points[0] += set.Score[0]
		log.Points[1] += set.Score[1]
		log.Sets = append(log.Sets, set)
	}

	// Games recorded before the event log existed fall back to row timestamps.
	if log.Start == nil && game.Status != storage.GameStatusPlanned && len(log.Sets) > 0 {
		log.Start = log.Sets[0].Start
	}
	if log.End == nil && game.Status == storage.GameStatusFinished {
		log.End = utc(game.UpdatedAt)
	}
	return log
}

func buildSet(row storage.GameSet, events []storage.GameEvent) Set {
	set := Set{
		Number: row.SetNumber,
		Score:  [2]int{row.HomeScore, row.GuestScore},
		Events: []Event{},
	}
	if row.IsFinished {
		set.Winner = winner(row.HomeScore, row.GuestScore)
	}

	start := row.CreatedAt
	started := false
	for _, event := range events {
		switch event.Kind {
		case storage.GameEventSetStart:
			started = true
			start = event.At
			set.HomeSide = event.HomeSide
		case storage.GameEventSetEnd:
			set.End = utc(event.At)
		case storage.GameEventPoint, storage.GameEventCorrection, storage.GameEventSideSwitch:
			e := Event{
				OffsetMs: event.At.Sub(start).Milliseconds(),
				Type:     string(event.Kind),
				Team:     event.Team,
				Score:    [2]int{event.HomeScore, event.GuestScore},
			}
			if event.Kind == storage.GameEventSideSwitch {
				e.HomeSide = event.HomeSide
			}
			set.Events = append(set.Events, e)
		}
	}

	switch {
	case started:
		set.History = HistoryFull
	case len(set.Events) > 0:
		set.History = HistoryPartial
	default:
		set.History = HistoryNone
	}
	set.Start = utc(start)
	if set.End == nil && row.IsFinished {
		set.End = utc(row.UpdatedAt)
	}
	if set.End != nil {
		set.DurationMs = set.End.Sub(start).Milliseconds()
	}
	return set
}

func team(t storage.Team) Team {
	return Team{Name: t.Name, Short: t.ShortName, Town: t.Hometown}
}

func winner(home, guest int) string {
	switch {
	case home > guest:
		return "home"
	case guest > home:
		return "guest"
	}
	return ""
}

func utc(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC().Truncate(time.Millisecond)
	return &t
}
