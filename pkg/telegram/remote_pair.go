package telegram

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/smith3v/dash14/pkg/storage"
)

type pairing struct {
	device  storage.RemoteDevice
	secret  string
	expires time.Time
}

type pairingQueue struct {
	sync.Mutex
	pending  map[string]*pairing
	window   time.Time
	requests int
}

func randomHex(n int) string {
	data := make([]byte, n)
	rand.Read(data)
	return hex.EncodeToString(data)
}

var deviceName = regexp.MustCompile("^[A-Za-z0-9_-]{1,32}$")

func (r *Router) beginPair(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Name       string `json:"name"`
		CodeFormat string `json:"code_format"`
	}
	if !decodeRemote(w, req, &body) {
		return
	}
	if !deviceName.MatchString(body.Name) || (body.CodeFormat != "" && body.CodeFormat != "digits") {
		remoteError(w, errInvalid)
		return
	}
	q := &r.pairs
	q.Lock()
	now := time.Now()
	if now.Sub(q.window) >= time.Minute {
		q.window = now
		q.requests = 0
	}
	if q.requests >= 20 {
		q.Unlock()
		scoringJSON(w, 429, map[string]string{"error": "rate_limited"})
		return
	}
	q.requests++
	if q.pending == nil {
		q.pending = make(map[string]*pairing)
	}
	for code, p := range q.pending {
		if !now.Before(p.expires) {
			delete(q.pending, code)
		}
	}
	secret := randomHex(32)
	var code string
	for {
		if body.CodeFormat == "digits" {
			n, err := rand.Int(rand.Reader, big.NewInt(100000))
			if err != nil {
				q.Unlock()
				remoteError(w, err)
				return
			}
			code = fmt.Sprintf("%05d", n.Int64())
		} else {
			code = randomHex(5)
		}
		if q.pending[code] == nil {
			break
		}
	}
	q.pending[code] = &pairing{device: storage.RemoteDevice{Name: body.Name}, secret: verifier(secret), expires: now.Add(5 * time.Minute)}
	q.Unlock()
	scoringJSON(w, 200, map[string]string{"code": code, "secret": secret})
}

func (r *Router) redeemPair(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Code   string `json:"code"`
		Secret string `json:"secret"`
	}
	if !decodeRemote(w, req, &body) {
		return
	}
	token, err := r.redeem(req.Context(), body.Code, body.Secret)
	if err != nil {
		remoteError(w, err)
		return
	}
	scoringJSON(w, 200, map[string]string{"token": token})
}

func (r *Router) redeem(ctx context.Context, code, secret string) (string, error) {
	q := &r.pairs
	q.Lock()
	defer q.Unlock()
	p := q.pending[code]
	if p == nil || !time.Now().Before(p.expires) {
		return "", storage.ErrAdminUnauthorized
	}
	// A caller that knows only the short code must not be able to cancel pairing.
	if subtle.ConstantTimeCompare([]byte(p.secret), []byte(verifier(secret))) != 1 {
		return "", storage.ErrAdminUnauthorized
	}
	if p.device.Owner == 0 {
		return "", errConflict
	}
	token := randomHex(32)
	device := p.device
	device.Verifier = verifier(token)
	err := r.games.WithinTxContext(ctx, func(repo *storage.GameRepository) error { return repo.PairDevice(&device) })
	if err == nil {
		delete(q.pending, code)
	}
	return token, err
}

func (r *Router) remoteDeviceInfo(w http.ResponseWriter, req *http.Request) {
	key := remoteVerifier(req)
	if key == "" {
		remoteError(w, storage.ErrAdminUnauthorized)
		return
	}
	var device storage.RemoteDevice
	err := r.games.WithinTxContext(req.Context(), func(repo *storage.GameRepository) error {
		var err error
		device, err = repo.AuthenticateRemote(key)
		return err
	})
	if err != nil {
		remoteError(w, err)
		return
	}
	scoringJSON(w, http.StatusOK, map[string]string{"id": strconv.FormatUint(uint64(device.ID), 10)})
}

func (r *Router) remoteSelfUnpair(w http.ResponseWriter, req *http.Request) {
	key := remoteVerifier(req)
	if key == "" {
		remoteError(w, storage.ErrAdminUnauthorized)
		return
	}
	var body *struct{}
	if !decodeRemote(w, req, &body) {
		return
	}
	if body == nil {
		remoteError(w, errInvalid)
		return
	}

	var device storage.RemoteDevice
	var gameID uint
	r.gameActionMu.Lock()
	err := r.games.WithinTxContext(req.Context(), func(repo *storage.GameRepository) error {
		var err error
		device, err = repo.AuthenticateRemote(key)
		if err != nil {
			return err
		}
		m, err := repo.GetCurrentGame()
		if err != nil {
			return err
		}
		if m != nil && m.RemoteDeviceID == device.ID {
			gameID = m.ID
		}
		return repo.UnpairDevice(device.Owner, device.ID)
	})
	r.gameActionMu.Unlock()
	if err != nil {
		remoteError(w, err)
		return
	}
	if gameID != 0 {
		r.refreshRemote(gameID)
	}

	// Revocation has committed. A disconnected HTTP client must not cancel the notice.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(req.Context()), 2*time.Second)
	defer cancel()
	_, notifyErr := r.client.SendMessage(ctx, &bot.SendMessageParams{
		ChatID: device.Owner,
		Text:   fmt.Sprintf("Device %s (ID %d) was unpaired at the device's request.", device.Name, device.ID),
	})
	scoringJSON(w, http.StatusOK, map[string]bool{"unpaired": true, "notified": notifyErr == nil})
}

func (r *Router) handleDevice(ctx context.Context, _ *bot.Bot, u *models.Update) {
	id := senderID(u)
	if u.Message.Chat.Type != models.ChatTypePrivate || u.Message.Chat.ID != id {
		return
	}
	admin, err := r.requireAdmin(ctx, id, id)
	if err != nil || admin == nil {
		return
	}
	args := strings.Fields(u.Message.Text)
	text := "Use /pair CODE, /devices or /unpair ID."
	switch {
	case (len(args) == 2 || len(args) == 3) && args[0] == "/pair":
		text = "Invalid or expired pairing request."
		r.pairs.Lock()
		p := r.pairs.pending[args[1]]
		if p != nil && p.device.Owner == 0 && time.Now().Before(p.expires) && ((len(args) == 2 && len(args[1]) == 5) ||
			(len(args) == 3 && p.device.Name == args[2])) {
			p.device.Owner, p.device.Version = id, admin.AdminVersion
			text = "Approved " + p.device.Name + ". Complete pairing on the device."
		}
		r.pairs.Unlock()
	case len(args) == 1 && args[0] == "/devices":
		err = r.games.WithinTxContext(ctx, func(repo *storage.GameRepository) error {
			devices, err := repo.RemoteDevices(id, admin.AdminVersion)
			text = "Paired devices (use /unpair ID):"
			for _, d := range devices {
				text += fmt.Sprintf("\n%d %s", d.ID, d.Name)
			}
			return err
		})
	case len(args) == 2 && args[0] == "/unpair":
		device, e := strconv.ParseUint(args[1], 10, 63)
		if e != nil || device == 0 {
			break
		}
		var gameID uint
		r.gameActionMu.Lock()
		err = r.games.WithinTxContext(ctx, func(repo *storage.GameRepository) error {
			if err := repo.RequireAdminVersion(id, admin.AdminVersion); err != nil {
				return err
			}
			m, err := repo.GetCurrentGame()
			if err != nil {
				return err
			}
			if m != nil && m.RemoteDeviceID == uint(device) {
				gameID = m.ID
			}
			return repo.UnpairDevice(id, uint(device))
		})
		r.gameActionMu.Unlock()
		if err == nil && gameID != 0 {
			r.refreshRemote(gameID)
		}
		text = "Device unpaired."
	}
	if err != nil {
		text = "Device operation failed. Check /devices."
	}
	_, _ = r.client.SendMessage(ctx, &bot.SendMessageParams{ChatID: id, Text: text})
}

func (r *Router) handleDisconnect(ctx context.Context, _ *bot.Bot, u *models.Update) {
	cb := u.CallbackQuery
	if cb.Message.Message == nil {
		return
	}
	msg := cb.Message.Message
	id := cb.From.ID
	parts := strings.Split(cb.Data, ":")
	if len(parts) != 3 {
		return
	}
	admin, err := r.requireAdmin(ctx, id, msg.Chat.ID)
	if err != nil || admin == nil {
		return
	}
	var gameID uint
	r.gameActionMu.Lock()
	err = r.games.WithinTxContext(ctx, func(repo *storage.GameRepository) error {
		if err := repo.RequireAdminVersion(id, admin.AdminVersion); err != nil {
			return err
		}
		m, err := repo.GetCurrentGame()
		if err != nil {
			return err
		}
		if m == nil || m.RemoteDeviceID == 0 || m.CurrentAdminUserID != id || m.RemoteSession != parts[2] || !isControlMessage(m, msg.Chat.ID, msg.ID) {
			return errConflict
		}
		gameID = m.ID
		switch parts[1] {
		case "ask":
			m.RemoteDisconnectPending = true
		case "cancel":
			m.RemoteDisconnectPending = false
		case "confirm":
			if !m.RemoteDisconnectPending {
				return errConflict
			}
			m.RemoteControl = storage.RemoteControl{}
		default:
			return errConflict
		}
		return repo.SaveGame(m)
	})
	r.gameActionMu.Unlock()
	answer := "Control changed. Run /game."
	if err == nil {
		answer = "OK"
		r.refreshRemote(gameID)
	}
	_, _ = r.client.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{CallbackQueryID: cb.ID, Text: answer})
}
