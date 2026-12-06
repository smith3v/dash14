package gamelog

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/smith3v/dash14/pkg/storage"
	"gorm.io/gorm"
)

var t0 = time.Date(2026, 12, 5, 18, 0, 0, 0, time.UTC)

func at(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }

func TestBuild(t *testing.T) {
	game := storage.Game{ID: 7, Status: storage.GameStatusFinished, HomeSetsWon: 1, GuestSetsWon: 0, UpdatedAt: at(999)}
	home := storage.Team{Name: "Home FC", ShortName: "HOM", Hometown: "Town"}
	guest := storage.Team{Name: "Guest FC", ShortName: "GST"}
	sets := []storage.GameSet{
		{SetNumber: 1, HomeScore: 2, GuestScore: 1, IsFinished: true, CreatedAt: at(0), UpdatedAt: at(500)},
		// Legacy set without any events.
		{SetNumber: 2, HomeScore: 20, GuestScore: 25, IsFinished: true, CreatedAt: at(600), UpdatedAt: at(900)},
	}
	events := []storage.GameEvent{
		{Kind: storage.GameEventGameStart, At: at(0)},
		{Kind: storage.GameEventSetStart, SetNumber: 1, HomeSide: "left", At: at(1)},
		{Kind: storage.GameEventPoint, Team: "home", SetNumber: 1, HomeScore: 1, At: at(11)},
		{Kind: storage.GameEventPoint, Team: "guest", SetNumber: 1, HomeScore: 1, GuestScore: 1, At: at(21)},
		{Kind: storage.GameEventPoint, Team: "guest", SetNumber: 1, HomeScore: 1, GuestScore: 2, At: at(31)},
		{Kind: storage.GameEventCorrection, Team: "guest", SetNumber: 1, HomeScore: 1, GuestScore: 1, At: at(32)},
		{Kind: storage.GameEventSideSwitch, SetNumber: 1, HomeScore: 1, GuestScore: 1, HomeSide: "right", At: at(33)},
		{Kind: storage.GameEventPoint, Team: "home", SetNumber: 1, HomeScore: 2, GuestScore: 1, At: at(41)},
		{Kind: storage.GameEventSetEnd, SetNumber: 1, HomeScore: 2, GuestScore: 1, At: at(51)},
		{Kind: storage.GameEventSideSwitch, At: at(55)}, // between sets: not attached to a set
		{Kind: storage.GameEventGameEnd, At: at(1000)},
	}

	got := Build(game, home, guest, sets, events)
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"v":1,"id":7,"status":"finished",` +
		`"home":{"name":"Home FC","short":"HOM","town":"Town"},"guest":{"name":"Guest FC","short":"GST"},` +
		`"start":"2026-12-05T18:00:00Z","end":"2026-12-05T18:16:40Z","setsWon":[1,0],"winner":"home","points":[22,26],"sets":[` +
		`{"number":1,"start":"2026-12-05T18:00:01Z","end":"2026-12-05T18:00:51Z","durationMs":50000,"homeSide":"left","score":[2,1],"winner":"home","history":"full",` +
		`"events":[{"offsetMs":10000,"type":"point","team":"home","score":[1,0]},` +
		`{"offsetMs":20000,"type":"point","team":"guest","score":[1,1]},` +
		`{"offsetMs":30000,"type":"point","team":"guest","score":[1,2]},` +
		`{"offsetMs":31000,"type":"correction","team":"guest","score":[1,1]},` +
		`{"offsetMs":32000,"type":"side_switch","score":[1,1],"homeSide":"right"},` +
		`{"offsetMs":40000,"type":"point","team":"home","score":[2,1]}]},` +
		`{"number":2,"start":"2026-12-05T18:10:00Z","end":"2026-12-05T18:15:00Z","durationMs":300000,"score":[20,25],"winner":"guest","history":"none","events":[]}]}`
	if string(data) != want {
		t.Fatalf("log mismatch\n got: %s\nwant: %s", data, want)
	}
}

func TestBuildSetHistory(t *testing.T) {
	tests := []struct {
		name   string
		events []storage.GameEvent
		want   string
	}{
		{
			name: "full",
			events: []storage.GameEvent{
				{Kind: storage.GameEventSetStart, SetNumber: 1, At: at(0)},
				{Kind: storage.GameEventPoint, Team: "home", SetNumber: 1, HomeScore: 1, At: at(5)},
			},
			want: HistoryFull,
		},
		{
			name:   "started with no points yet",
			events: []storage.GameEvent{{Kind: storage.GameEventSetStart, SetNumber: 1, At: at(0)}},
			want:   HistoryFull,
		},
		{
			// Deployed mid-set: no set_start, then points from 17-10 on.
			name:   "partial",
			events: []storage.GameEvent{{Kind: storage.GameEventPoint, Team: "home", SetNumber: 1, HomeScore: 18, GuestScore: 10, At: at(5)}},
			want:   HistoryPartial,
		},
		{name: "none", want: HistoryNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			game := storage.Game{ID: 1, Status: storage.GameStatusInProgress}
			sets := []storage.GameSet{{SetNumber: 1, HomeScore: 18, GuestScore: 10, CreatedAt: at(0)}}
			got := Build(game, storage.Team{}, storage.Team{}, sets, tt.events)
			if h := got.Sets[0].History; h != tt.want {
				t.Fatalf("history = %q, want %q", h, tt.want)
			}
		})
	}
}

func TestBuildActiveSet(t *testing.T) {
	game := storage.Game{ID: 1, Status: storage.GameStatusInProgress}
	sets := []storage.GameSet{{SetNumber: 1, HomeScore: 3, CreatedAt: at(0)}}
	events := []storage.GameEvent{{Kind: storage.GameEventSetStart, SetNumber: 1, At: at(0)}}
	got := Build(game, storage.Team{}, storage.Team{}, sets, events)
	if got.Winner != "" || got.End != nil || got.Start == nil {
		t.Fatalf("unexpected match result for active game: %+v", got)
	}
	if s := got.Sets[0]; s.Winner != "" || s.End != nil || s.DurationMs != 0 || s.History != HistoryFull {
		t.Fatalf("unexpected active set: %+v", s)
	}
}

func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestHandler(t *testing.T) {
	db := openDB(t)
	teams := storage.NewTeamRepository(db)
	home := &storage.Team{Key: "h", Name: "Home FC", ShortName: "HOM"}
	guest := &storage.Team{Key: "g", Name: "Guest FC", ShortName: "GST"}
	for _, team := range []*storage.Team{home, guest} {
		if err := teams.UpsertTeam(team); err != nil {
			t.Fatal(err)
		}
	}
	games := storage.NewGameRepository(db)
	game := &storage.Game{HomeTeamID: home.ID, GuestTeamID: guest.ID, Status: storage.GameStatusInProgress, CurrentSetNumber: 1}
	if err := games.CreateGame(game); err != nil {
		t.Fatal(err)
	}
	if err := games.CreateSet(&storage.GameSet{GameID: game.ID, SetNumber: 1, HomeScore: 1}); err != nil {
		t.Fatal(err)
	}
	for _, e := range []storage.GameEvent{
		{GameID: game.ID, Kind: storage.GameEventGameStart, At: at(0)},
		{GameID: game.ID, Kind: storage.GameEventSetStart, SetNumber: 1, HomeSide: "left", At: at(0)},
		{GameID: game.ID, Kind: storage.GameEventPoint, Team: "home", SetNumber: 1, HomeScore: 1, At: at(5)},
	} {
		if err := games.AppendEvent(&e); err != nil {
			t.Fatal(err)
		}
	}

	mux := http.NewServeMux()
	Register(mux, db)
	get := func(path string, want int) []byte {
		t.Helper()
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code != want {
			t.Fatalf("%s: status %d, want %d: %s", path, res.Code, want, res.Body)
		}
		if ct := res.Header().Get("Content-Type"); ct != "application/json" {
			t.Fatalf("%s: content type %q", path, ct)
		}
		return res.Body.Bytes()
	}

	for _, path := range []string{"/api/v1/games/latest/log", "/api/v1/games/1/log"} {
		var log Log
		if err := json.Unmarshal(get(path, http.StatusOK), &log); err != nil {
			t.Fatal(err)
		}
		if log.ID != game.ID || log.Home.Short != "HOM" || len(log.Sets) != 1 || len(log.Sets[0].Events) != 1 {
			t.Fatalf("%s: unexpected log %+v", path, log)
		}
	}
	get("/api/v1/games/99/log", http.StatusNotFound)
	get("/api/v1/games/abc/log", http.StatusBadRequest)

	want := `{"v":1,"games":[{"id":1,"status":"in_progress","home":"HOM","guest":"GST","start":"2026-12-05T18:00:00Z","setsWon":[0,0]}]}`
	if got := string(get("/api/v1/games", http.StatusOK)); got != want {
		t.Fatalf("index\n got: %s\nwant: %s", got, want)
	}
}

func TestHandlerPagesStartedGames(t *testing.T) {
	db := openDB(t)
	teams := storage.NewTeamRepository(db)
	home := &storage.Team{Key: "h", Name: "Home FC", ShortName: "HOM"}
	guest := &storage.Team{Key: "g", Name: "Guest FC", ShortName: "GST"}
	for _, team := range []*storage.Team{home, guest} {
		if err := teams.UpsertTeam(team); err != nil {
			t.Fatal(err)
		}
	}
	games := storage.NewGameRepository(db)
	// Games 1-5 are finished and game 6 is planned.
	for i := 1; i <= 6; i++ {
		status := storage.GameStatusFinished
		if i == 6 {
			status = storage.GameStatusPlanned
		}
		game := &storage.Game{HomeTeamID: home.ID, GuestTeamID: guest.ID, Status: status, CurrentSetNumber: 1}
		if err := games.CreateGame(game); err != nil {
			t.Fatal(err)
		}
	}

	mux := http.NewServeMux()
	Register(mux, db)
	get := func(path string, want int) []byte {
		t.Helper()
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code != want {
			t.Fatalf("%s: status %d, want %d: %s", path, res.Code, want, res.Body)
		}
		return res.Body.Bytes()
	}

	var pages [][]uint
	for path := "/api/v1/games?limit=2"; path != ""; {
		var index Index
		if err := json.Unmarshal(get(path, http.StatusOK), &index); err != nil {
			t.Fatal(err)
		}
		var ids []uint
		for _, g := range index.Games {
			ids = append(ids, g.ID)
		}
		pages = append(pages, ids)
		path = index.Next
		if len(pages) > 5 {
			t.Fatalf("pagination does not end: %v", pages)
		}
	}
	if got := fmt.Sprint(pages); got != "[[5 4] [3 2] [1]]" {
		t.Fatalf("pages = %s, want [[5 4] [3 2] [1]]", got)
	}

	var index Index
	if err := json.Unmarshal(get("/api/v1/games", http.StatusOK), &index); err != nil {
		t.Fatal(err)
	}
	if len(index.Games) != 5 || index.Next != "" {
		t.Fatalf("default page = %+v", index)
	}

	// The planned game is not published, and latest skips it.
	get("/api/v1/games/6/log", http.StatusNotFound)
	var log Log
	if err := json.Unmarshal(get("/api/v1/games/latest/log", http.StatusOK), &log); err != nil {
		t.Fatal(err)
	}
	if log.ID != 5 {
		t.Fatalf("latest = game %d, want 5", log.ID)
	}

	for _, path := range []string{
		"/api/v1/games?limit=0",
		"/api/v1/games?limit=101",
		"/api/v1/games?limit=x",
		"/api/v1/games?before=0",
		"/api/v1/games?before=-1",
	} {
		get(path, http.StatusBadRequest)
	}
}

func TestHandlerFallback(t *testing.T) {
	overlay := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	mux := http.NewServeMux()
	mux.Handle("/", overlay)
	Register(mux, openDB(t))

	tests := []struct {
		method, path string
		want         int
		allow        string
	}{
		{http.MethodGet, "/api/v1/games/1", http.StatusNotFound, ""},
		{http.MethodGet, "/api/v1/games/", http.StatusNotFound, ""},
		{http.MethodGet, "/api/v1/games/1/log/extra", http.StatusNotFound, ""},
		{http.MethodPost, "/api/v1/games", http.StatusMethodNotAllowed, "GET, HEAD"},
		{http.MethodDelete, "/api/v1/games/1/log", http.StatusMethodNotAllowed, "GET, HEAD"},
		// The overlay keeps its own endpoint.
		{http.MethodGet, "/api/v1/game", http.StatusTeapot, ""},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			res := httptest.NewRecorder()
			mux.ServeHTTP(res, httptest.NewRequest(tt.method, tt.path, nil))
			if res.Code != tt.want {
				t.Fatalf("status %d, want %d", res.Code, tt.want)
			}
			if tt.want == http.StatusTeapot {
				return
			}
			if ct := res.Header().Get("Content-Type"); ct != "application/json" {
				t.Fatalf("content type %q", ct)
			}
			if got := res.Header().Get("Allow"); got != tt.allow {
				t.Fatalf("Allow %q, want %q", got, tt.allow)
			}
			var body map[string]string
			if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || body["error"] == "" {
				t.Fatalf("body %s", res.Body)
			}
		})
	}
}

func TestHandlerNoGames(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, openDB(t))
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/games/latest/log", nil))
	if res.Code != http.StatusNotFound {
		t.Fatalf("status %d", res.Code)
	}
}
