package gamelog

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/smith3v/dash14/pkg/storage"
	"gorm.io/gorm"
)

// Register adds the public, read-only game log API to mux:
//
//	GET /api/v1/games             index of all games, newest first
//	GET /api/v1/games/latest/log  log of the current or last finished game
//	GET /api/v1/games/{id}/log    log of one game
//
// Any other path or method under /api/v1/games gets a JSON error instead of
// falling through to the overlay handler. The fallback does not cover
// /api/v1/game, which the overlay serves.
func Register(mux *http.ServeMux, db *gorm.DB) {
	h := handler{db: db}
	mux.HandleFunc("GET /api/v1/games", h.serveIndex)
	mux.HandleFunc("GET /api/v1/games/latest/log", h.serveLog)
	mux.HandleFunc("GET /api/v1/games/{id}/log", h.serveLog)
	mux.HandleFunc("/api/v1/games", serveFallback)
	mux.HandleFunc("/api/v1/games/", serveFallback)
}

func serveFallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
}

type handler struct {
	db *gorm.DB
}

func (h handler) serveIndex(w http.ResponseWriter, r *http.Request) {
	var summaries []Summary
	err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		games, err := storage.NewGameRepository(tx).ListGames()
		if err != nil {
			return err
		}
		var teams []storage.Team
		if err := tx.Find(&teams).Error; err != nil {
			return err
		}
		short := make(map[uint]string, len(teams))
		for _, t := range teams {
			short[t.ID] = t.ShortName
		}
		events, err := gameStarts(tx)
		if err != nil {
			return err
		}
		summaries = make([]Summary, 0, len(games))
		for _, g := range games {
			s := Summary{
				ID: g.ID, Status: string(g.Status),
				Home: short[g.HomeTeamID], Guest: short[g.GuestTeamID],
				SetsWon: [2]int{g.HomeSetsWon, g.GuestSetsWon},
			}
			if at, ok := events[g.ID]; ok {
				s.Start = &at
			}
			summaries = append(summaries, s)
		}
		return nil
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read games"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"v": Version, "games": summaries})
}

func (h handler) serveLog(w http.ResponseWriter, r *http.Request) {
	var id uint
	if raw := r.PathValue("id"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, strconv.IntSize)
		if err != nil || n == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid game id"})
			return
		}
		id = uint(n)
	}

	var result *Log
	err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		repo := storage.NewGameRepository(tx)
		var game *storage.Game
		var err error
		if id == 0 {
			game, err = repo.GetLatestGame()
		} else {
			game, err = repo.GetGameByID(id)
		}
		if err != nil || game == nil {
			return err
		}
		home, guest, err := repo.GetGameTeams(game)
		if err != nil {
			return err
		}
		sets, err := repo.ListSetsByGameID(game.ID)
		if err != nil {
			return err
		}
		events, err := repo.ListEventsByGameID(game.ID)
		if err != nil {
			return err
		}
		built := Build(*game, *home, *guest, sets, events)
		result = &built
		return nil
	})
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && result == nil):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "game not found"})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read game"})
	default:
		writeJSON(w, http.StatusOK, result)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	data, err := json.Marshal(body)
	if err != nil {
		status, data = http.StatusInternalServerError, []byte(`{"error":"encode failed"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// gameStarts maps game IDs to the time their game_start event was recorded.
func gameStarts(tx *gorm.DB) (map[uint]time.Time, error) {
	var events []storage.GameEvent
	if err := tx.Where("kind = ?", storage.GameEventGameStart).Find(&events).Error; err != nil {
		return nil, err
	}
	starts := make(map[uint]time.Time, len(events))
	for _, e := range events {
		starts[e.GameID] = e.At.UTC().Truncate(time.Millisecond)
	}
	return starts, nil
}
