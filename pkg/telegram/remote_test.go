package telegram

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/smith3v/dash14/pkg/storage"
)

type remoteFixture struct {
	*planTestStore
	r       *Router
	mux     *http.ServeMux
	token   string
	path    string
	changes atomic.Int32
}

func (f *remoteFixture) restart() {
	f.r = NewRouter(nil, discardLogger(), &FakeBot{}, f.users, f.teams)
	f.r.SetGameServices(f.games, func() { f.changes.Add(1) })
	f.mux = http.NewServeMux()
	f.r.RegisterRemote(f.mux)
	f.r.RegisterScoringPanel(f.mux, testScoringToken, testScoringURL)
}

func (f *remoteFixture) reopen(t *testing.T) {
	t.Helper()
	var path string
	if err := f.db.Raw("SELECT file FROM pragma_database_list WHERE name = 'main'").Row().Scan(&path); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := f.db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err = sqlDB.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = storage.Migrate(db); err != nil {
		t.Fatal(err)
	}
	f.planTestStore = &planTestStore{
		testStore: &testStore{db: db, users: storage.NewUserRepository(db)},
		teams:     storage.NewTeamRepository(db), games: storage.NewGameRepository(db),
	}
	f.restart()
}

func newRemote(t *testing.T) *remoteFixture {
	f := &remoteFixture{planTestStore: openPlanTestStore(t)}
	f.createAdminUser(t, 11, "owner")
	f.restart()
	f.call(t, "/game", "", 401)
	f.token = f.pair(t)
	if f.call(t, "/game", "", 200)["game"] != nil {
		t.Fatal("unexpected match")
	}
	m := createCurrentPlannedGame(t, f.planTestStore, 11)
	f.path = fmt.Sprintf("/games/%d/", m.ID)
	if err := f.games.SetGameControl(m, 11, 11, 42); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *remoteFixture) pair(t *testing.T) string {
	p := f.call(t, "/pair", `{"name":"court1"}`, 200)
	body := fmt.Sprintf(`{"code":%q,"secret":%q}`, p["code"], p["secret"])
	f.call(t, "/redeem", body, 409)
	f.r.handleDevice(t.Context(), nil, makeTextUpdate(11, 11, "/pair "+p["code"].(string)+" court1"))
	token := f.call(t, "/redeem", body, 200)["token"].(string)
	f.call(t, "/redeem", body, 401)
	return token
}

func (f *remoteFixture) request(token, path, body string) *httptest.ResponseRecorder {
	method := "POST"
	if body == "" {
		method = "GET"
	}
	req := httptest.NewRequest(method, controlPath+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, req)
	return w
}

func (f *remoteFixture) call(t *testing.T, path, body string, status int) map[string]any {
	t.Helper()
	w := f.request(f.token, path, body)
	if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s: got %d %s, want %d", path, w.Code, w.Body, status)
	}
	var result map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func (f *remoteFixture) claim(t *testing.T, id string) string {
	return f.call(t, f.path+"claim", fmt.Sprintf(`{"claim_id":%q}`, id), 200)["game"].(map[string]any)["session_id"].(string)
}

func eventBody(session string, revision int, action, team string) string {
	return fmt.Sprintf(`{"session_id":%q,"event_id":"e%d","expected_revision":%d,"set_number":1,"type":%q,"team":%q,"source":"score14","occurred_at":"2026-12-26T14:32:18Z"}`, session, revision, revision, action, team)
}

func TestRemoteDeviceSelfUnpair(t *testing.T) {
	f := newRemote(t)
	f.claim(t, "before-unpair")
	other := f.pair(t)
	info := f.call(t, "/device", "", 200)
	if info["id"] != "1" {
		t.Fatal("wrong authenticated device ID")
	}
	if got := f.request("", "/unpair", `{}`).Code; got != 401 {
		t.Fatalf("unpair without token returned %d", got)
	}
	f.call(t, "/unpair", `{"id":"2"}`, 400)
	f.call(t, "/unpair", `null`, 400)
	f.call(t, "/device", "", 200)
	result := f.call(t, "/unpair", `{}`, 200)
	if result["unpaired"] != true || result["notified"] != true {
		t.Fatal("unpair did not confirm revocation and notification")
	}
	messages := f.r.client.(*FakeBot).SentMessages()
	if len(messages) == 0 || messages[len(messages)-1].ChatID != 11 ||
		!strings.Contains(messages[len(messages)-1].Text, "unpaired at the device's request") {
		t.Fatal("owner did not receive the unpair notice")
	}
	f.call(t, "/unpair", `{}`, 401)
	f.call(t, "/device", "", 401)
	f.call(t, "/game", "", 401)
	f.token = other
	f.claim(t, "after-unpair")
}

func TestRemoteFiveDigitPairing(t *testing.T) {
	f := newRemote(t)
	f.call(t, "/pair", `{"name":"court1","code_format":"bad"}`, 400)
	p := f.call(t, "/pair", `{"name":"court2","code_format":"digits"}`, 200)
	code := p["code"].(string)
	if len(code) != 5 || strings.Trim(code, "0123456789") != "" {
		t.Fatal("pairing code is not five decimal digits")
	}
	body := fmt.Sprintf(`{"code":%q,"secret":%q}`, code, p["secret"])
	f.call(t, "/redeem", body, 409)
	for range 6 {
		f.call(t, "/redeem", fmt.Sprintf(`{"code":%q,"secret":"incorrect"}`, code), 401)
	}
	f.r.handleDevice(t.Context(), nil, makeTextUpdate(11, 11, "/pair "+code))
	f.call(t, "/redeem", body, 200)
	f.call(t, "/redeem", body, 401)
}

func TestRemoteReplay(t *testing.T) {
	f := newRemote(t)
	s := f.claim(t, "a")
	if f.claim(t, "a") != s {
		t.Fatal("claim changed")
	}
	path := f.path + "events"
	start := eventBody(s, 0, "start_match", "")
	for range 2 {
		res := f.call(t, path, start, 200)
		g := res["game"].(map[string]any)
		if res["revision"] != float64(1) || g["phase"] != "set_in_progress" || g["set_number"] != float64(1) ||
			g["home_score"] != float64(0) || g["guest_score"] != float64(0) {
			t.Fatal(res)
		}
	}
	events, err := f.games.ListEventsByGameID(1)
	if err != nil || len(events) != 2 || events[0].Kind != storage.GameEventGameStart ||
		events[1].Kind != storage.GameEventSetStart || events[1].SetNumber != 1 {
		t.Fatal(events, err)
	}
	f.call(t, path, eventBody(s, 1, "point_removed", "guest"), 422)
	f.call(t, path, eventBody(s, 3, "point_added", "home"), 409)
	f.call(t, f.path+"heartbeat", fmt.Sprintf(`{"session_id":%q,"battery":90}`, s), 200)
	point := eventBody(s, 1, "point_added", "guest")
	f.call(t, path, point, 200)
	f.reopen(t)
	for i, team := range []string{"home", "guest", "home", "home", "guest"} {
		f.call(t, path, eventBody(s, i+2, "point_added", team), 200)
	}
	replay := f.call(t, path, point, 200)
	if replay["revision"] != float64(2) || f.changes.Load() != 7 {
		t.Fatal(replay)
	}
	f.call(t, path, eventBody(s, 1, "point_added", "home"), 409)
	set, err := f.games.GetActiveSet(1)
	if err != nil || set.HomeScore != 3 || set.GuestScore != 3 {
		t.Fatal(set, err)
	}
	events, err = f.games.ListEventsByGameID(1)
	if err != nil || len(events) != 8 {
		t.Fatal(events, err)
	}
	f.r.handleGameCallback(t.Context(), nil, makeCurrentGameCallbackUpdate(t, f.games, 11, 11, 42, "id", scoreHomeUp))
	scoringRequest(t, f.mux, signedScoringLaunch(testScoringToken, 11, time.Now()), &scoringCommand{GameID: 1, SetID: set.ID, Action: scoreHomeUp, RequestID: uuid.New()}, 403)
	f.createAdminUser(t, 12, "other")
	f.r.handleTakeover(t.Context(), nil, makeTextUpdate(12, 12, "/takeover"))
	f.call(t, path, point, 200)
	f.call(t, path, eventBody(s, 7, "point_added", "home"), 403)
	m, _ := f.games.GetCurrentGame()
	if m.Revision != 7 || m.RemoteDeviceID != 0 || m.CurrentAdminUserID != 12 {
		t.Fatal(m)
	}
}

func TestRemoteDisconnect(t *testing.T) {
	f := newRemote(t)
	s := f.claim(t, "a")
	click := func(action string) {
		f.r.handleDisconnect(t.Context(), nil, makeGameCallbackUpdate(11, 11, 42, "id", "remote:"+action+":"+s))
	}
	click("ask")
	click("cancel")
	click("confirm")
	if f.claim(t, "a") != s {
		t.Fatal("cancel failed")
	}
	click("ask")
	f.call(t, f.path+"heartbeat", fmt.Sprintf(`{"session_id":%q}`, s), 200)
	click("confirm")
	f.call(t, f.path+"claim", `{"claim_id":"a"}`, 409)
	s2 := f.claim(t, "b")
	click("confirm")
	f.call(t, f.path+"release", fmt.Sprintf(`{"session_id":%q}`, s), 409)
	if f.claim(t, "b") != s2 {
		t.Fatal("stale confirmation")
	}
	f.r.handleDevice(t.Context(), nil, makeTextUpdate(11, 11, "/unpair 1"))
	f.call(t, "/game", "", 401)
	m, _ := f.games.GetCurrentGame()
	if m.RemoteDeviceID != 0 || m.RemoteSession != "" {
		t.Fatal(m)
	}
}

func TestRemoteConcurrentClaims(t *testing.T) {
	f := newRemote(t)
	tokens := []string{f.token, f.pair(t)}
	var wg sync.WaitGroup
	status := [2]int{}
	for i, token := range tokens {
		wg.Go(func() { status[i] = f.request(token, f.path+"claim", `{"claim_id":"same"}`).Code })
	}
	wg.Wait()
	if status != [2]int{200, 409} && status != [2]int{409, 200} {
		t.Fatal(status)
	}
	if err := f.games.ReplacePlannedGame(1, 1, 2, 2, 1, 11); err == nil {
		t.Fatal("replaced claimed game")
	}
	f.createAdminUser(t, 12, "another")
	if ok, err := f.users.RevokeAdminAccess(12, 0, 11, 0); err != nil || !ok {
		t.Fatal(err)
	}
	f.call(t, "/game", "", 401)
	m, _ := f.games.GetCurrentGame()
	if m.RemoteDeviceID != 0 {
		t.Fatal("claim survived revocation")
	}
}

func TestRemoteFinishRetry(t *testing.T) {
	f := newRemote(t)
	m, _ := f.games.GetCurrentGame()
	m.Status = storage.GameStatusInProgress
	m.HomeSetsWon = 4
	m.CurrentSetNumber = 4
	if err := f.games.SaveGame(m); err != nil {
		t.Fatal(err)
	}
	s := f.claim(t, "a")
	body := strings.Replace(eventBody(s, 0, "finish_match", ""), `"set_number":1`, `"set_number":4`, 1)
	for range 2 {
		res := f.call(t, f.path+"events", body, 200)
		if res["game"].(map[string]any)["controller"] != "none" {
			t.Fatal(res)
		}
		f.reopen(t)
	}
	if f.changes.Load() != 1 {
		t.Fatal("duplicate broadcast")
	}
}

func TestRemoteReleaseRejectsDelayedTelegram(t *testing.T) {
	f := newRemote(t)
	old := makeCurrentGameCallbackUpdate(t, f.games, 11, 11, 42, "id", startMatch)
	m, _ := f.games.GetCurrentGame()
	cmd := &scoringCommand{GameID: 1, Action: startMatch, RequestID: uuid.New(), Revision: lifecycleRevision(m, nil)}
	s := f.claim(t, "a")
	f.call(t, f.path+"release", fmt.Sprintf(`{"session_id":%q}`, s), 200)
	f.r.handleGameCallback(t.Context(), nil, old)
	auth := signedScoringLaunch(testScoringToken, 11, time.Now())
	scoringRequest(t, f.mux, auth, cmd, 403)
	state := scoringRequest(t, f.mux, auth, nil, 200)
	if state.Phase != storage.GamePhasePlanned {
		t.Fatal(state)
	}
	cmd.ControlEpoch = state.ControlEpoch
	cmd.Revision = state.Transition.Revision
	scoringRequest(t, f.mux, auth, cmd, 200)
}

func TestRemoteReceiptRollback(t *testing.T) {
	f := newRemote(t)
	s := f.claim(t, "a")
	if err := f.db.Exec("CREATE TRIGGER fail_receipt BEFORE INSERT ON remote_receipts BEGIN SELECT RAISE(ABORT,'failed'); END").Error; err != nil {
		t.Fatal(err)
	}
	f.call(t, f.path+"events", eventBody(s, 0, "start_match", ""), 503)
	sets, err := f.games.ListSetsByGameID(1)
	if err != nil || len(sets) != 0 {
		t.Fatal(sets, err)
	}
	m, _ := f.games.GetCurrentGame()
	events, err := f.games.ListEventsByGameID(1)
	if err != nil || m.Revision != 0 || m.Status != storage.GameStatusPlanned || len(events) != 0 || f.changes.Load() != 0 {
		t.Fatal(err, m, events)
	}
}

func TestRemoteDecidingSet(t *testing.T) {
	f := newRemote(t)
	m, err := f.games.GetCurrentGame()
	if err != nil {
		t.Fatal(err)
	}
	m.Status = storage.GameStatusInProgress
	m.CurrentSetNumber, m.HomeSetsWon, m.GuestSetsWon = 4, 2, 2
	if err := f.games.SaveGame(m); err != nil {
		t.Fatal(err)
	}
	session := f.claim(t, "decider")
	send := func(rev, number int, action, team string, status int) map[string]any {
		t.Helper()
		body := strings.Replace(eventBody(session, rev, action, team), `"set_number":1`, fmt.Sprintf(`"set_number":%d`, number), 1)
		return f.call(t, f.path+"events", body, status)
	}
	send(0, 4, "finish_match", "", 422)
	send(0, 4, "start_next_set", "", 200)
	rev := 1
	for range 14 {
		for _, team := range []string{"home", "guest"} {
			send(rev, 5, "point_added", team, 200)
			rev++
		}
	}
	send(rev, 5, "point_added", "home", 200)
	rev++
	send(rev, 5, "finish_set", "", 422)
	result := send(rev, 5, "point_added", "home", 200)
	rev++
	snapshot := result["game"].(map[string]any)
	if snapshot["can_remove_home"] != true || snapshot["can_remove_guest"] != false {
		t.Fatal(snapshot)
	}
	send(rev, 5, "point_added", "guest", 422)
	send(rev, 5, "point_removed", "guest", 422)
	send(rev, 5, "point_removed", "home", 200)
	send(rev+1, 5, "finish_set", "", 422)
	send(rev+1, 5, "point_added", "home", 200)
	send(rev+2, 5, "finish_set", "", 200)
	send(rev+3, 5, "start_next_set", "", 422)
	send(rev+3, 5, "finish_match", "", 200)
}

func TestRemotePointRacingTakeover(t *testing.T) {
	f := newRemote(t)
	f.createAdminUser(t, 12, "other")
	session := f.claim(t, "match")
	path := f.path + "events"
	f.call(t, path, eventBody(session, 0, "start_match", ""), http.StatusOK)
	point := eventBody(session, 1, "point_added", "home")

	// Either the point commits before takeover or the new owner blocks it.
	start := make(chan struct{})
	var wg sync.WaitGroup
	var first *httptest.ResponseRecorder
	wg.Go(func() {
		<-start
		first = f.request(f.token, path, point)
	})
	wg.Go(func() {
		<-start
		f.r.handleTakeover(t.Context(), nil, makeTextUpdate(12, 12, "/takeover"))
	})
	close(start)
	wg.Wait()

	wantPoints := 0
	switch first.Code {
	case http.StatusOK:
		wantPoints = 1
	case http.StatusForbidden:
	default:
		t.Fatalf("unexpected point response: %d", first.Code)
	}
	retry := f.request(f.token, path, point)
	if retry.Code != first.Code || retry.Body.String() != first.Body.String() {
		t.Fatalf("retry changed the result: %d -> %d", first.Code, retry.Code)
	}
	m, err := f.games.GetCurrentGame()
	if err != nil || m == nil || m.CurrentAdminUserID != 12 || m.RemoteDeviceID != 0 || m.Revision != uint64(1+wantPoints) {
		t.Fatalf("unexpected ownership or revision after takeover: %v", err)
	}
	set, err := f.games.GetActiveSet(m.ID)
	if err != nil || set.HomeScore != wantPoints || set.GuestScore != 0 {
		t.Fatalf("unexpected score after retry: %+v, %v", set, err)
	}
	events, err := f.games.ListEventsByGameID(m.ID)
	if err != nil || len(events) != 2+wantPoints || f.changes.Load() != int32(1+wantPoints) {
		t.Fatalf("history=%d changes=%d: %v", len(events), f.changes.Load(), err)
	}
}
