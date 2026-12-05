// Package gamelog builds the machine-readable match log served at
// /api/v1/games/{id}/log. The format is compact and self-describing so that
// analytics tools and AI agents can consume it without extra documentation.
package gamelog

import (
	"time"

	"github.com/smith3v/dash14/pkg/storage"
)

// Version is the log format version. Bump it on incompatible changes.
const Version = 1

// EventFormat describes the event tuples. It is embedded in every log.
const EventFormat = "[t,k,h,g]: t=ms since set start; k=H home point|G guest point|h home point removed|g guest point removed|S sides swapped; h,g=set score after event"

// Event codes used in Set.Events.
const (
	CodeHomePoint   = "H"
	CodeGuestPoint  = "G"
	CodeHomeRemove  = "h"
	CodeGuestRemove = "g"
	CodeSideSwitch  = "S"
)

// Log is the full match log.
type Log struct {
	Version int        `json:"v"`
	Format  string     `json:"fmt"`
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
	N        int        `json:"n"`
	Start    *time.Time `json:"start"`
	End      *time.Time `json:"end"`
	DurMs    int64      `json:"durMs,omitempty"`
	HomeSide string     `json:"homeSide,omitempty"`
	// Score is the final (or current) score as [home, guest].
	Score [2]int `json:"score"`
	// Winner is "home" or "guest" once the set is finished.
	Winner string `json:"winner,omitempty"`
	// NoLog marks sets played before per-point logging existed; only their
	// final score and approximate timestamps are known.
	NoLog bool `json:"noLog,omitempty"`
	// Events holds [t, code, home, guest] tuples, see EventFormat.
	Events [][4]any `json:"e"`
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
		Format:  EventFormat,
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
		N:      row.SetNumber,
		Score:  [2]int{row.HomeScore, row.GuestScore},
		Events: [][4]any{},
	}
	if row.IsFinished {
		set.Winner = winner(row.HomeScore, row.GuestScore)
	}

	var start time.Time
	logged := false
	for _, event := range events {
		switch event.Kind {
		case storage.GameEventSetStart:
			logged = true
			start = event.At
			set.HomeSide = event.HomeSide
		case storage.GameEventSetEnd:
			set.End = utc(event.At)
		default:
			code := eventCode(event)
			if code == "" {
				continue
			}
			if start.IsZero() {
				start = row.CreatedAt
			}
			set.Events = append(set.Events, [4]any{
				event.At.Sub(start).Milliseconds(), code, event.HomeScore, event.GuestScore,
			})
		}
	}

	if start.IsZero() {
		start = row.CreatedAt
	}
	set.Start = utc(start)
	set.NoLog = !logged && len(set.Events) == 0
	if set.End == nil && row.IsFinished {
		set.End = utc(row.UpdatedAt)
	}
	if set.End != nil {
		set.DurMs = set.End.Sub(start).Milliseconds()
	}
	return set
}

func eventCode(event storage.GameEvent) string {
	switch {
	case event.Kind == storage.GameEventPoint && event.Team == storage.EventTeamHome:
		return CodeHomePoint
	case event.Kind == storage.GameEventPoint && event.Team == storage.EventTeamGuest:
		return CodeGuestPoint
	case event.Kind == storage.GameEventCorrection && event.Team == storage.EventTeamHome:
		return CodeHomeRemove
	case event.Kind == storage.GameEventCorrection && event.Team == storage.EventTeamGuest:
		return CodeGuestRemove
	case event.Kind == storage.GameEventSideSwitch:
		return CodeSideSwitch
	}
	return ""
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
