package gamelog

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/smith3v/dash14/pkg/storage"
	"gorm.io/gorm"
)

// Index page sizes for GET /api/v1/games.
const (
	DefaultPageSize = 50
	MaxPageSize     = 100
)

// Register adds the public, read-only game log API to mux:
//
//	GET /api/v1/games             index of started games, newest first
//	GET /api/v1/games/latest/log  log of the game in progress or last finished
//	GET /api/v1/games/{id}/log    log of one game
//
// Planned games are not published. Any other path or method under
// /api/v1/games gets a JSON error instead of falling through to the overlay
// handler. The fallback does not cover /api/v1/game, which the overlay serves.
func Register(mux *http.ServeMux, db *gorm.DB) {
	h := handler{db: db}
	mux.HandleFunc("GET /api/v1/games", h.serveIndex)
	mux.HandleFunc("GET /api/v1/games/latest/log", h.serveLog)
	mux.HandleFunc("GET /api/v1/games/{id}/log", h.serveLog)
	mux.HandleFunc("/api/v1/games", serveFallback)
	mux.HandleFunc("/api/v1/games/", serveFallback)
}

type handler struct {
	db *gorm.DB
}

// Index is the body of GET /api/v1/games.
type Index struct {
	Version int       `json:"v"`
	Games   []Summary `json:"games"`
	// Next is the URL of the next, older page. It is omitted on the last page.
	Next string `json:"next,omitempty"`
}

func (h handler) serveIndex(w http.ResponseWriter, r *http.Request) {
	limit, before, ok := pageParams(r.URL.Query())
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid limit or before"})
		return
	}
	index := Index{Version: Version}
	err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		// Read one extra game to learn whether an older page exists.
		games, err := storage.NewGameRepository(tx).ListStartedGames(before, limit+1)
		if err != nil {
			return err
		}
		if len(games) > limit {
			games = games[:limit]
			index.Next = fmt.Sprintf("/api/v1/games?before=%d&limit=%d", games[limit-1].ID, limit)
		}
		short, starts, err := pageDetails(tx, games)
		if err != nil {
			return err
		}
		index.Games = make([]Summary, 0, len(games))
		for _, g := range games {
			s := Summary{
				ID: g.ID, Status: string(g.Status),
				Home: short[g.HomeTeamID], Guest: short[g.GuestTeamID],
				SetsWon: [2]int{g.HomeSetsWon, g.GuestSetsWon},
			}
			if at, ok := starts[g.ID]; ok {
				s.Start = &at
			}
			index.Games = append(index.Games, s)
		}
		return nil
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read games"})
		return
	}
	writeJSON(w, http.StatusOK, index)
}

// pageParams reads ?limit= and ?before= from an index request.
func pageParams(query url.Values) (limit int, before uint, ok bool) {
	limit = DefaultPageSize
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > MaxPageSize {
			return 0, 0, false
		}
		limit = n
	}
	if raw := query.Get("before"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, strconv.IntSize)
		if err != nil || n == 0 {
			return 0, 0, false
		}
		before = uint(n)
	}
	return limit, before, true
}

// pageDetails reads team short names and start times for one index page only.
func pageDetails(tx *gorm.DB, games []storage.Game) (map[uint]string, map[uint]time.Time, error) {
	if len(games) == 0 {
		return nil, nil, nil
	}
	gameIDs := make([]uint, 0, len(games))
	teamIDs := make([]uint, 0, 2*len(games))
	for _, g := range games {
		gameIDs = append(gameIDs, g.ID)
		teamIDs = append(teamIDs, g.HomeTeamID, g.GuestTeamID)
	}
	var teams []storage.Team
	if err := tx.Where("id IN ?", teamIDs).Find(&teams).Error; err != nil {
		return nil, nil, err
	}
	short := make(map[uint]string, len(teams))
	for _, t := range teams {
		short[t.ID] = t.ShortName
	}
	var events []storage.GameEvent
	if err := tx.Where("game_id IN ? AND kind = ?", gameIDs, storage.GameEventGameStart).
		Find(&events).Error; err != nil {
		return nil, nil, err
	}
	starts := make(map[uint]time.Time, len(events))
	for _, e := range events {
		starts[e.GameID] = e.At.UTC().Truncate(time.Millisecond)
	}
	return short, starts, nil
}

func serveFallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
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
			game, err = repo.GetLatestStartedGame()
		} else {
			game, err = repo.GetStartedGameByID(id)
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
