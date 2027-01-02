package telegram

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"
	"github.com/smith3v/dash14/pkg/gamelog"
	"github.com/smith3v/dash14/pkg/storage"
)

// TestGameActionsAppendEventLog drives the shared action helpers through a
// set and checks that every committed change is recorded in order.
func TestGameActionsAppendEventLog(t *testing.T) {
	store := openPlanTestStore(t)
	match := createCurrentPlannedGame(t, store, 610)
	repo := store.games

	if _, err := repo.ApplyAction(match, nil, commands[startMatch]); err != nil {
		t.Fatal(err)
	}
	set, err := repo.ApplyAction(match, nil, commands[startSet])
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	for _, action := range []string{scoreHomeUp, scoreGuestUp, scoreHomeUp, scoreHomeDown, switchSides} {
		if _, err := repo.ApplyAction(match, set, commands[action]); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	// A correction at zero changes nothing and must not be logged.
	set.HomeScore, set.GuestScore = 0, 1
	if _, err := repo.ApplyAction(match, set, commands[scoreHomeDown]); err == nil {
		t.Fatal("accepted a correction below zero")
	}
	set.HomeScore, set.GuestScore = 24, 23
	if _, err := repo.ApplyAction(match, set, commands[scoreHomeUp]); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ApplyAction(match, set, commands[finishSet]); err != nil {
		t.Fatalf("finish set: %v", err)
	}

	events, err := repo.ListEventsByGameID(match.ID)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		kind      storage.GameEventKind
		team      string
		set, h, g int
	}
	want := []row{
		{storage.GameEventGameStart, "", 0, 0, 0},
		{storage.GameEventSetStart, "", 1, 0, 0},
		{storage.GameEventPoint, "home", 1, 1, 0},
		{storage.GameEventPoint, "guest", 1, 1, 1},
		{storage.GameEventPoint, "home", 1, 2, 1},
		{storage.GameEventCorrection, "home", 1, 1, 1},
		{storage.GameEventSideSwitch, "", 1, 1, 1},
		{storage.GameEventPoint, "home", 1, 25, 23},
		{storage.GameEventSetEnd, "", 1, 25, 23},
	}
	if len(events) != len(want) {
		t.Fatalf("got %d events, want %d: %+v", len(events), len(want), events)
	}
	for i, w := range want {
		e := events[i]
		got := row{e.Kind, e.Team, e.SetNumber, e.HomeScore, e.GuestScore}
		if got != w {
			t.Errorf("event %d: got %+v, want %+v", i, got, w)
		}
		if e.At.IsZero() {
			t.Errorf("event %d has no timestamp", i)
		}
	}
	if events[6].HomeSide != "right" {
		t.Errorf("side switch should record new home side, got %q", events[6].HomeSide)
	}
}

// TestSet5SideSwitchIsLogged checks the automatic set 5 switch at 8 points.
func TestSet5SideSwitchIsLogged(t *testing.T) {
	store := openPlanTestStore(t)
	match := createCurrentPlannedGame(t, store, 611)
	match.Status = storage.GameStatusInProgress
	match.CurrentSetNumber = 5
	match.HomeSetsWon, match.GuestSetsWon = 2, 2
	if err := store.games.SaveGame(match); err != nil {
		t.Fatal(err)
	}
	set := &storage.GameSet{GameID: match.ID, SetNumber: 5, HomeScore: 7, GuestScore: 3}
	if err := store.games.CreateSet(set); err != nil {
		t.Fatal(err)
	}
	if _, err := store.games.ApplyAction(match, set, commands[scoreHomeUp]); err != nil {
		t.Fatal(err)
	}
	events, err := store.games.ListEventsByGameID(match.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Kind != storage.GameEventPoint || events[1].Kind != storage.GameEventSideSwitch {
		t.Fatalf("expected point then side switch, got %+v", events)
	}
	if events[1].SetNumber != 5 || events[1].HomeScore != 8 {
		t.Fatalf("unexpected side switch event: %+v", events[1])
	}
}

// TestScoringPanelEventLogIsTransactional drives the Mini App endpoint on a
// set that was already underway when event logging was deployed. A failed
// event write must roll back the score, a retried request must be logged
// once, and the log must report the set's history as partial.
func TestScoringPanelEventLogIsTransactional(t *testing.T) {
	store := openPlanTestStore(t)
	fb := &FakeBot{}
	r := NewRouter(nil, discardLogger(), fb, store.users, store.teams)
	r.SetGameServices(store.games, func() {})
	mux := http.NewServeMux()
	runPanel := r.RegisterScoringPanel(mux, testScoringToken, testScoringURL)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runPanel(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	const owner = 620
	store.createAdminUser(t, owner, "owner")
	match := createCurrentPlannedGame(t, store, owner)
	// A set underway before the upgrade has no game_start or set_start event.
	match.Status = storage.GameStatusInProgress
	if err := store.games.SaveGame(match); err != nil {
		t.Fatal(err)
	}
	set := &storage.GameSet{GameID: match.ID, SetNumber: 1, HomeScore: 17, GuestScore: 10}
	if err := store.games.CreateSet(set); err != nil {
		t.Fatal(err)
	}
	open := makeGameMessageUpdate(owner, owner, "/game")
	open.Message.Chat.Type = models.ChatTypePrivate
	r.handleGame(ctx, nil, open)
	auth := signedScoringLaunch(testScoringToken, owner, time.Now())
	events := func() []storage.GameEvent {
		t.Helper()
		events, err := store.games.ListEventsByGameID(match.ID)
		if err != nil {
			t.Fatal(err)
		}
		return events
	}

	cmd := &scoringCommand{GameID: match.ID, SetID: set.ID, RequestID: uuid.New(), Action: scoreHomeUp}
	if err := store.db.Exec(`
		CREATE TRIGGER fail_event_insert BEFORE INSERT ON game_events
		BEGIN SELECT RAISE(ABORT, 'test event failure'); END
	`).Error; err != nil {
		t.Fatal(err)
	}
	scoringRequest(t, mux, auth, cmd, http.StatusServiceUnavailable)
	if state := scoringRequest(t, mux, auth, nil, http.StatusOK); state.Home.Score != 17 {
		t.Fatalf("failed event write kept the score change: %+v", state)
	}
	if got := events(); len(got) != 0 {
		t.Fatalf("failed write left events: %+v", got)
	}
	if err := store.db.Exec("DROP TRIGGER fail_event_insert").Error; err != nil {
		t.Fatal(err)
	}

	// The same request ID was rolled back with the score, so it applies now;
	// retrying it afterwards changes nothing and logs nothing.
	for range 2 {
		if state := scoringRequest(t, mux, auth, cmd, http.StatusOK); state.Home.Score != 18 || state.Guest.Score != 10 {
			t.Fatalf("unexpected state: %+v", state)
		}
	}
	got := events()
	if len(got) != 1 || got[0].Kind != storage.GameEventPoint || got[0].Team != storage.EventTeamHome ||
		got[0].HomeScore != 18 || got[0].GuestScore != 10 {
		t.Fatalf("want one home point at 18-10, got %+v", got)
	}

	sets, err := store.games.ListSetsByGameID(match.ID)
	if err != nil {
		t.Fatal(err)
	}
	log := gamelog.Build(*match, storage.Team{}, storage.Team{}, sets, got)
	if s := log.Sets[0]; s.History != gamelog.HistoryPartial || len(s.Events) != 1 || s.Events[0].Score != [2]int{18, 10} {
		t.Fatalf("mid-set upgrade not reported as partial: %+v", s)
	}
}
