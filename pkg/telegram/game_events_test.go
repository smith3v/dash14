package telegram

import (
	"testing"

	"github.com/smith3v/dash14/pkg/storage"
)

// TestGameActionsAppendEventLog drives the shared action helpers through a
// set and checks that every committed change is recorded in order.
func TestGameActionsAppendEventLog(t *testing.T) {
	store := openPlanTestStore(t)
	match := createCurrentPlannedGame(t, store, 610)
	repo := store.games

	set, err := saveLifecycleAction(repo, match, nil, startMatch)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	for _, action := range []string{scoreHomeUp, scoreGuestUp, scoreHomeUp, scoreHomeDown, switchSides} {
		if err := saveScoringAction(repo, match, set, action); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	// A correction at zero changes nothing and must not be logged.
	set.HomeScore, set.GuestScore = 0, 1
	if err := saveScoringAction(repo, match, set, scoreHomeDown); err != nil {
		t.Fatal(err)
	}
	set.HomeScore, set.GuestScore = 24, 23
	if err := saveScoringAction(repo, match, set, scoreHomeUp); err != nil {
		t.Fatal(err)
	}
	if _, err := saveLifecycleAction(repo, match, set, finishSet); err != nil {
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
	if err := store.games.SaveGame(match); err != nil {
		t.Fatal(err)
	}
	set := &storage.GameSet{GameID: match.ID, SetNumber: 5, HomeScore: 7, GuestScore: 3}
	if err := store.games.CreateSet(set); err != nil {
		t.Fatal(err)
	}
	if err := saveScoringAction(store.games, match, set, scoreHomeUp); err != nil {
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
