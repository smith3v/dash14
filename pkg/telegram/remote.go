package telegram

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/smith3v/dash14/pkg/game"
	"github.com/smith3v/dash14/pkg/storage"
	"gorm.io/gorm"
)

const controlPath = "/api/v1/control"

var (
	errConflict = errors.New("control_conflict")
	errInvalid  = errors.New("invalid_request")
	errIllegal  = errors.New("illegal_action")
	remoteID    = regexp.MustCompile("^[A-Za-z0-9_-]{1,80}$")
)

func verifier(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func decodeRemote(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		remoteError(w, errInvalid)
		return false
	}
	return true
}

func remoteError(w http.ResponseWriter, err error) {
	status, code := 503, "retry"
	for target, n := range map[error]int{errInvalid: 400, storage.ErrAdminUnauthorized: 401, errScoringOwner: 403, errConflict: 409, errIllegal: 422} {
		if errors.Is(err, target) {
			status, code = n, target.Error()
			break
		}
	}
	if status == 401 {
		code = "invalid_credentials"
	}
	if status == 403 {
		code = "forbidden"
	}
	scoringJSON(w, status, map[string]string{"error": code})
}

type remoteEvent struct {
	Session  string     `json:"session_id"`
	ID       string     `json:"event_id"`
	Revision *uint64    `json:"expected_revision"`
	Set      int        `json:"set_number"`
	Type     string     `json:"type"`
	Team     string     `json:"team,omitempty"`
	Source   string     `json:"source"`
	Occurred *time.Time `json:"occurred_at"`
}

type remoteCommand struct {
	op      string
	gameID  uint
	claim   string
	session string
	battery *int
	event   remoteEvent
}

func readRemote(w http.ResponseWriter, r *http.Request) (remoteCommand, bool) {
	c := remoteCommand{op: r.PathValue("operation")}
	if r.Method == http.MethodGet {
		return c, true
	}
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 63)
	if err != nil || id == 0 {
		remoteError(w, errInvalid)
		return c, false
	}
	c.gameID = uint(id)
	switch c.op {
	case "claim":
		var req struct {
			ID string `json:"claim_id"`
		}
		if !decodeRemote(w, r, &req) {
			return c, false
		}
		c.claim = req.ID
		if remoteID.MatchString(c.claim) {
			return c, true
		}
	case "heartbeat", "release":
		var req struct {
			Session string `json:"session_id"`
			Battery *int   `json:"battery,omitempty"`
		}
		if !decodeRemote(w, r, &req) {
			return c, false
		}
		c.session, c.battery = req.Session, req.Battery
		if c.session != "" && (c.battery == nil || c.op == "heartbeat" && *c.battery >= 0 && *c.battery <= 100) {
			return c, true
		}
	case "events":
		e := &c.event
		if !decodeRemote(w, r, e) {
			return c, false
		}
		c.session = e.Session
		if c.session != "" && remoteID.MatchString(e.ID) && e.Revision != nil && e.Set > 0 && e.Type != "" && (e.Source == "remote14" || e.Source == "score14") {
			return c, true
		}
	default:
		http.NotFound(w, r)
		return c, false
	}
	remoteError(w, errInvalid)
	return c, false
}

type remoteResult struct {
	body        json.RawMessage
	match       *storage.Game
	home, guest *storage.Team
	sets        []storage.GameSet
	action      string
	refresh     bool
}

func remoteVerifier(req *http.Request) string {
	token, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	if !ok || len(token) != 64 {
		return ""
	}
	return verifier(token)
}

func (r *Router) serveRemote(w http.ResponseWriter, req *http.Request) {
	key := remoteVerifier(req)
	if key == "" {
		remoteError(w, storage.ErrAdminUnauthorized)
		return
	}
	cmd, ok := readRemote(w, req)
	if !ok {
		return
	}
	result, err := r.commitRemote(req.Context(), key, cmd)
	if err != nil {
		remoteError(w, err)
		return
	}
	scoringJSON(w, 200, result.body)
}

func (r *Router) commitRemote(ctx context.Context, key string, cmd remoteCommand) (remoteResult, error) {
	r.gameActionMu.Lock()
	defer r.gameActionMu.Unlock()
	var result remoteResult
	err := r.games.WithinTxContext(ctx, func(repo *storage.GameRepository) error {
		d, err := repo.AuthenticateRemote(key)
		if err != nil {
			return err
		}
		return result.apply(repo, d, cmd)
	})
	if err == nil && result.refresh {
		if result.action != "" {
			if r.gameChanged != nil {
				r.gameChanged()
			}
			r.enqueueGameBroadcast(ctx, result.action, result.match, result.home, result.guest, result.sets, nil)
		}
		r.refreshRemote(result.match.ID)
	}
	return result, err
}

func (out *remoteResult) apply(repo *storage.GameRepository, d storage.RemoteDevice, c remoteCommand) error {
	// Recover a committed response even if the match has since ended or
	// changed hands. Never consult this receipt to authorize a new write.
	var receipt storage.RemoteReceipt
	if c.op == "events" {
		payload, err := json.Marshal(c.event)
		if err != nil {
			return errInvalid
		}
		receipt = storage.RemoteReceipt{DeviceID: d.ID, GameID: c.gameID, Session: c.session, EventID: c.event.ID}
		err = repo.FindReceipt(&receipt)
		if err == nil {
			if receipt.Request != string(payload) {
				return errConflict
			}
			out.body = receipt.Response
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		receipt.Request = string(payload)
	}
	m, err := repo.GetCurrentGame()
	if err != nil {
		return err
	}
	if c.op == "" && (m == nil || m.CurrentAdminUserID != d.Owner) {
		out.body = json.RawMessage(`{"game":null}`)
		return nil
	}
	if m == nil || c.op != "" && c.gameID != m.ID {
		return errConflict
	}
	if m.CurrentAdminUserID != d.Owner {
		return errScoringOwner
	}
	out.match = m
	set, err := findActiveSet(repo, m.ID)
	if err != nil {
		return err
	}
	switch c.op {
	case "":
	case "claim":
		claim := storage.RemoteClaim{GameID: m.ID, DeviceID: d.ID, ClaimID: c.claim}
		err = repo.FindClaim(&claim)
		switch {
		case err == nil:
			if claim.Session != m.RemoteSession || m.RemoteDeviceID != d.ID {
				return errConflict
			}
		case !errors.Is(err, gorm.ErrRecordNotFound):
			return err
		case m.RemoteDeviceID != 0:
			return errConflict
		default:
			claim.Session = uuid.NewString()
			if err = repo.CreateClaim(&claim); err != nil {
				return err
			}
			m.ControlEpoch++
			m.RemoteControl = storage.RemoteControl{RemoteDeviceID: d.ID, RemoteSession: claim.Session, RemoteName: d.Name, RemoteContact: time.Now().UTC()}
			out.refresh = true
		}
	default:
		if m.RemoteDeviceID != d.ID || m.RemoteSession != c.session {
			return errConflict
		}
		m.RemoteContact = time.Now().UTC()
		out.refresh = true
		switch c.op {
		case "release":
			m.RemoteControl = storage.RemoteControl{}
		case "heartbeat":
			if c.battery != nil {
				m.RemoteBattery = c.battery
			}
		case "events":
			if *c.event.Revision != m.Revision || c.event.Set != m.CurrentSetNumber {
				return errConflict
			}
			out.action = remoteAction(m, set, c.event)
			if out.action == "" {
				return errIllegal
			}
			if isLifecycleAction(out.action) {
				set, err = saveLifecycleAction(repo, m, set, out.action)
			} else {
				err = saveScoringAction(repo, m, set, out.action)
			}
			if err != nil {
				return err
			}
		}
	}
	if out.refresh && out.action == "" {
		if err = repo.SaveGame(m); err != nil {
			return err
		}
	}
	out.home, out.guest, err = repo.GetGameTeams(m)
	if err != nil {
		return err
	}
	if out.action != "" {
		out.sets, err = repo.ListSetsByGameID(m.ID)
		if err != nil {
			return err
		}
	}
	body := map[string]any{"game": out.snapshot(d.ID, set)}
	if c.op == "events" {
		body["event_id"] = c.event.ID
		body["revision"] = m.Revision
	}
	out.body, err = json.Marshal(body)
	if err != nil {
		return err
	}
	if c.op == "events" {
		receipt.Response = out.body
		return repo.CreateReceipt(&receipt)
	}
	return nil
}

var remoteLifecycle = map[string]string{startMatch: "start_match", finishSet: "finish_set", startNextSet: "start_next_set", finishMatch: "finish_match"}

func allowedRemote(m *storage.Game, set *storage.GameSet) []string {
	actions := []string{}
	if m.Status == storage.GameStatusFinished {
		return actions
	}
	actions = append(actions, "switch_sides")
	if a := nextLifecycleAction(m, set); a != "" {
		actions = append(actions, remoteLifecycle[a])
	}
	if set != nil {
		if !game.IsSetFinishable(currentSetScore(m, set)) {
			actions = append(actions, "point_added")
		}
		if set.HomeScore > 0 || set.GuestScore > 0 {
			actions = append(actions, "point_removed")
		}
	}
	return actions
}

func remoteAction(m *storage.Game, set *storage.GameSet, e remoteEvent) string {
	for _, a := range allowedRemote(m, set) {
		if a != e.Type {
			continue
		}
		switch a {
		case "point_added":
			if e.Team == "home" {
				return scoreHomeUp
			}
			if e.Team == "guest" {
				return scoreGuestUp
			}
		case "point_removed":
			if e.Team == "home" && set.HomeScore > 0 {
				return scoreHomeDown
			}
			if e.Team == "guest" && set.GuestScore > 0 {
				return scoreGuestDown
			}
		default:
			if e.Team != "" {
				return ""
			}
			if a == "switch_sides" {
				return switchSides
			}
			return nextLifecycleAction(m, set)
		}
	}
	return ""
}

func (out *remoteResult) snapshot(device uint, set *storage.GameSet) map[string]any {
	m := out.match
	state := map[string]any{"id": m.ID, "home": out.home.Name, "guest": out.guest.Name, "home_side": m.HomeTeamSide,
		"home_sets": m.HomeSetsWon, "guest_sets": m.GuestSetsWon, "set_number": m.CurrentSetNumber,
		"phase": m.EffectivePhase(set != nil), "revision": m.Revision, "controller": "telegram", "allowed_actions": []string{},
		"home_score": 0, "guest_score": 0, "side_switched_in_set5": m.SideSwitchedInSet5}
	if set != nil {
		state["home_score"], state["guest_score"] = set.HomeScore, set.GuestScore
	}
	if m.Status == storage.GameStatusFinished {
		state["controller"] = "none"
	}
	if m.RemoteDeviceID != 0 {
		state["controller"] = "remote14"
		state["connected"] = time.Since(m.RemoteContact) < 45*time.Second
		if m.RemoteDeviceID == device {
			state["session_id"] = m.RemoteSession
			state["allowed_actions"] = allowedRemote(m, set)
		}
	}
	return state
}
