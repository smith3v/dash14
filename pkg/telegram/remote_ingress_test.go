package telegram

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

func TestRemoteIngressAndPairing(t *testing.T) {
	store := openPlanTestStore(t)
	store.createAdminUser(t, 11, "owner")
	b, err := bot.New("123456:test-token-for-unit-tests",
		bot.WithSkipGetMe(), bot.WithNotAsyncHandlers(),
		bot.WithHTTPClient(time.Second, &stubHTTPClient{}))
	if err != nil {
		t.Fatal(err)
	}
	r := NewRouter(b, discardLogger(), &FakeBot{}, store.users, store.teams)
	r.SetGameServices(store.games, nil)
	r.Register()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	r.RegisterRemote(mux)
	origin := httptest.NewServer(mux)
	t.Cleanup(origin.Close)
	target, err := url.Parse(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)

	call := func(method, path, body, token string, want int, code string) map[string]string {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, controlPath+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		proxy.ServeHTTP(w, req)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s: got status %d and cache policy %q", method, path, w.Code, w.Header().Get("Cache-Control"))
		}
		if want == http.StatusMethodNotAllowed || want == http.StatusNotFound {
			return nil
		}
		var payload map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil || payload["error"] != code {
			t.Fatalf("%s %s: unexpected JSON response", method, path)
		}
		return payload
	}
	post, get := http.MethodPost, http.MethodGet
	call(post, "/pair", "{}", "", 400, "invalid_request")
	call(post, "/redeem", "{}", "", 401, "invalid_credentials")
	call(get, "/game", "", "", 401, "invalid_credentials")
	call(get, "/pair", "", "", 405, "")
	call(get, "/unknown", "", "", 404, "")

	pending := call(post, "/pair", `{"name":"ingress"}`, "", 200, "")
	body, err := json.Marshal(map[string]string{"code": pending["code"], "secret": pending["secret"]})
	if err != nil {
		t.Fatal(err)
	}
	command := "/pair " + pending["code"] + " ingress"
	group := makeTextUpdate(11, -42, command)
	group.Message.Chat.Type = models.ChatTypeGroup
	b.ProcessUpdate(t.Context(), group)
	call(post, "/redeem", string(body), "", 409, "control_conflict")

	b.ProcessUpdate(t.Context(), makeTextUpdate(11, 11, command))
	token := call(post, "/redeem", string(body), "", 200, "")["token"]
	call(post, "/redeem", string(body), "", 401, "invalid_credentials")
	call(get, "/game", "", token, 200, "")
	b.ProcessUpdate(t.Context(), makeTextUpdate(11, 11, "/unpair 1"))
	call(get, "/game", "", token, 401, "invalid_credentials")
}
