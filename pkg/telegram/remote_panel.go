package telegram

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/smith3v/dash14/pkg/storage"
)

func (r *Router) RegisterRemote(mux *http.ServeMux) func(context.Context) {
	mux.HandleFunc("POST "+controlPath+"/pair", r.beginPair)
	mux.HandleFunc("POST "+controlPath+"/redeem", r.redeemPair)
	mux.HandleFunc("GET "+controlPath+"/game", r.serveRemote)
	mux.HandleFunc("POST "+controlPath+"/games/{id}/{operation}", r.serveRemote)
	r.remoteEdits = make(chan uint, 16)
	return r.runRemoteEdits
}

func (r *Router) refreshRemote(id uint) {
	select {
	case r.remoteEdits <- id:
	default:
	}
}

// Re-read persisted presence after restart and when the stale timer fires.
// Heartbeat loss only changes presentation.
func (r *Router) runRemoteEdits(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var staleSession string
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-r.remoteEdits:
			r.editGameControl(ctx, id, 0, false)
		case <-ticker.C:
			m, err := r.games.GetCurrentGame()
			if err != nil || m == nil || m.RemoteDeviceID == 0 || time.Since(m.RemoteContact) < 45*time.Second {
				staleSession = ""
				continue
			}
			if m.RemoteSession != staleSession {
				staleSession = m.RemoteSession
				r.editGameControl(ctx, m.ID, 0, false)
			}
		}
	}
}

func remoteView(view controlView, m *storage.Game) controlView {
	status := "Connected"
	if time.Since(m.RemoteContact) >= 45*time.Second {
		status = "Disconnected · Score may be outdated"
	}
	view.Text += fmt.Sprintf("\nControlled by Remote14 · %s\n%s · Last contact %s", html.EscapeString(m.RemoteName), status, m.RemoteContact.UTC().Format(time.RFC3339))
	if m.RemoteBattery != nil {
		view.Text += fmt.Sprintf(" · Battery %d%%", *m.RemoteBattery)
	}
	view.Keyboard.InlineKeyboard = [][]models.InlineKeyboardButton{{{Text: "Disconnect Remote14", CallbackData: "remote:ask:" + m.RemoteSession}}}
	if m.RemoteDisconnectPending {
		view.Text += "\nDisconnect Remote14? Pending offline changes may be lost."
		view.Keyboard.InlineKeyboard = [][]models.InlineKeyboardButton{{
			{Text: "Disconnect", CallbackData: "remote:confirm:" + m.RemoteSession}, {Text: "Cancel", CallbackData: "remote:cancel:" + m.RemoteSession},
		}}
	}
	return view
}
