package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/formancehq/slack-agent/internal/identity"
)

func TestBrowserUpdatesQuietThreadAndRights(t *testing.T) {
	fixture, browser := startWebStateBrowser(t, false)
	browser("open", fixture.URL+"/threads/fixture")
	browser("wait", "--fn", `document.querySelector("#positions").textContent.includes("position 1")`)
	fixture.restricted.Store(true)
	fixture.quietTick <- struct{}{}
	browser("wait", "--fn", `document.querySelector("#positions").textContent.includes("position 2")
		&& document.querySelector("#publish").hidden && document.querySelector("#access").hidden
		&& [...document.querySelectorAll("#entries button")].every((button) => button.hidden)`)
}

func TestBrowserIgnoresOlderStateResponse(t *testing.T) {
	fixture, browser := startWebStateBrowser(t, true)
	browser("open", fixture.URL+"/threads/fixture")
	browser("wait", "--fn", `document.querySelector("#tasks").textContent.includes("Tâche actuelle")`)
	close(fixture.releaseOld)
	browser("wait", "--fn", `performance.getEntriesByName(location.origin + "/v1/threads/fixture/tasks").length >= 2`)
	browser("wait", "--fn", `!document.querySelector("#tasks").textContent.includes("Ancienne tâche")`)
}

func TestBrowserRechecksReservationWhenSnapshotMissesItsExpiry(t *testing.T) {
	for _, mode := range []struct {
		name                string
		serverStillReserved bool
		wantState           string
	}{
		{name: "expiry before rendering", wantState: "Disponible"},
		{name: "server still reports reservation", serverStillReserved: true, wantState: "Réservée"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			fixture, browser := startWebStateBrowser(t, false)
			reservation := &webReservationFixture{
				serverStillReserved: mode.serverStillReserved, sent: make(chan time.Time, 2), releasePositions: make(chan struct{}),
			}
			fixture.reservation.Store(reservation)
			browser("open", fixture.URL+"/threads/fixture")

			// Both opening reads initially carry the reserved state. Hold the
			// companion positions responses until the expiry has passed while
			// leaving the subsequent long poll silent.
			var expires time.Time
			for range 2 {
				select {
				case expires = <-reservation.sent:
				case <-time.After(4 * time.Second):
					t.Fatal("reserved task snapshot did not reach Chromium before expiry")
				}
			}
			select {
			case <-time.After(time.Until(expires) + 10*time.Millisecond):
			case <-t.Context().Done():
				t.Fatal(t.Context().Err())
			}
			close(reservation.releasePositions)
			browser("wait", "--fn", fmt.Sprintf(`
				performance.getEntriesByName(location.origin + "/v1/threads/fixture/tasks").length >= 3
					&& document.querySelector("#tasks").textContent.includes(%q)`, mode.wantState))
			select {
			case <-time.After(400 * time.Millisecond):
			case <-t.Context().Done():
				t.Fatal(t.Context().Err())
			}
			if got := fixture.taskReads.Load(); got != 3 {
				t.Fatalf("one expiry recheck should follow the two opening reads, got %d reads", got)
			}
		})
	}
}

func TestBrowserClearsSecretAndReusesValidRetryKey(t *testing.T) {
	fixture, browser := startWebStateBrowser(t, false)
	browser("open", fixture.URL+"/threads/fixture")
	browser("wait", "--fn", `!document.querySelector("#publish").hidden`)
	browser("fill", "#body", "secret-fictif-uniquement")
	browser("click", "#publish button:not([type])")
	browser("wait", "--text", "Publication refusée")
	browser("wait", "--fn", `document.querySelector("#body").value === ""
		&& !document.documentElement.outerHTML.includes("secret-fictif-uniquement")`)

	browser("fill", "#body", "Une publication valide")
	browser("click", "#publish button:not([type])")
	browser("wait", "--text", "L’opération est indisponible")
	browser("wait", "--fn", `document.querySelector("#body").value === "Une publication valide"
		&& !document.documentElement.outerHTML.includes("Une publication valide")`)
	browser("click", "#publish button:not([type])")
	browser("wait", "--fn", `document.querySelector("#body").value === ""`)
	first, second := <-fixture.keys, <-fixture.keys
	if first == "" || first != second {
		t.Fatal("retry after a transient error must reuse the publication key")
	}
}

func TestBrowserClearsDeselectedSpace(t *testing.T) {
	fixture, browser := startWebStateBrowser(t, false)
	browser("open", fixture.URL+"/?space=space")
	browser("wait", "--text", "Incident fixture")
	browser("fill", "#thread-title", "Ancien brouillon")
	browser("click", "#access summary")
	browser("fill", "#access-person", "ancien-membre")
	browser("select", "#spaces", "")
	browser("wait", "--fn", spaceControlsCleared)
}

func TestBrowserClearsOnlySpaceWhenLeavingAThread(t *testing.T) {
	fixture, browser := startWebStateBrowser(t, false)
	fixture.singleSpace.Store(true)
	browser("open", fixture.URL+"/threads/fixture")
	browser("wait", "--text", "Incident fixture")
	browser("select", "#spaces", "")
	browser("wait", "--fn", `location.pathname === "/" && document.querySelector("#spaces").options.length === 2`)
	browser("wait", "--fn", spaceControlsCleared+` && document.querySelector("#spaces").value === ""`)
}

func TestBrowserRefreshesRightsWhenReturningToSpace(t *testing.T) {
	fixture, browser := startWebStateBrowser(t, false)
	fixture.spaceReadOnly.Store(true)
	browser("open", fixture.URL+"/?space=space")
	browser("wait", "--fn", `document.querySelector("#threads").textContent.includes("Incident fixture")
		&& document.querySelector("#create-thread").hidden && document.querySelector("#access").hidden`)

	browser("select", "#spaces", "")
	browser("wait", "--fn", spaceControlsCleared)
	fixture.spaceReadOnly.Store(false)
	browser("select", "#spaces", "space")
	browser("wait", "--fn", `document.querySelector("#threads").textContent.includes("Incident fixture")
		&& !document.querySelector("#create-thread").hidden && !document.querySelector("#access").hidden`)

	browser("select", "#spaces", "")
	browser("wait", "--fn", spaceControlsCleared)
	fixture.spaceReadOnly.Store(true)
	browser("select", "#spaces", "space")
	browser("wait", "--fn", `document.querySelector("#threads").textContent.includes("Incident fixture")
		&& document.querySelector("#create-thread").hidden && document.querySelector("#access").hidden`)
}

func TestBrowserIgnoresDelayedSpaceRightsFromEarlierSelection(t *testing.T) {
	fixture, browser := startWebStateBrowser(t, false)
	browser("open", fixture.URL+"/?space=space")
	browser("wait", "--fn", `!document.querySelector("#create-thread").hidden`)
	browser("select", "#spaces", "")
	browser("wait", "--fn", spaceControlsCleared)
	fixture.delaySpaceRights.Store(true)
	browser("select", "#spaces", "space")
	select {
	case <-fixture.spaceRightsRequested:
	case <-time.After(4 * time.Second):
		t.Fatal("space selection did not fetch its current rights")
	}
	browser("wait", "--fn", spaceControlsCleared)

	fixture.spaceReadOnly.Store(true)
	browser("select", "#spaces", "")
	browser("select", "#spaces", "space")
	browser("wait", "--fn", `document.querySelector("#threads").textContent.includes("Incident fixture")
		&& document.querySelector("#create-thread").hidden && document.querySelector("#access").hidden`)
	close(fixture.releaseSpaceRights)
	browser("wait", "--fn", `performance.getEntriesByName(location.origin + "/v1/spaces").length >= 4
		&& document.querySelector("#space-identity").textContent === "space"
		&& document.querySelector("#create-thread").hidden && document.querySelector("#access").hidden`)
}

func TestBrowserScopesMutationsToTheDisplayedSpace(t *testing.T) {
	fixture, browser := startWebStateBrowser(t, false)
	browser("open", fixture.URL+"/?space=space")
	browser("wait", "--text", "Incident fixture")
	browser("fill", "#thread-title", "Brouillon du premier espace")
	browser("click", "#access summary")
	browser("fill", "#access-person", "membre-premier-espace")
	browser("select", "#spaces", "second")
	select {
	case <-fixture.secondRequested:
	case <-time.After(4 * time.Second):
		t.Fatal("second space request did not reach the fixture")
	}
	browser("wait", "--fn", spaceControlsCleared)

	// Return to the first space before the delayed response is released.
	browser("select", "#spaces", "space")
	browser("wait", "--text", "Incident fixture")
	close(fixture.releaseSecond)
	browser("wait", "--fn", `performance.getEntriesByName(location.origin + "/v1/spaces/second/threads").length >= 1`)
	browser("wait", "--fn", `document.querySelector("#space-identity").textContent === "space"
		&& !document.querySelector("#threads").textContent.includes("Incident du second espace")`)

	browser("select", "#spaces", "second")
	browser("wait", "--text", "Incident du second espace")
	browser("click", "#access summary")
	browser("fill", "#access-person", "membre-du-second")
	browser("check", "#access-read")
	browser("click", "#set-access button")
	browser("wait", "--text", "Droits enregistrés")

	browser("fill", "#thread-title", "Nouveau fil du second espace")
	browser("click", "#create-thread button")
	for _, want := range []string{
		"PUT /v1/spaces/second/members/membre-du-second",
		"POST /v1/spaces/second/threads",
	} {
		select {
		case got := <-fixture.spaceMutations:
			if got != want {
				t.Fatalf("mutation cible %q, attendu %q", got, want)
			}
		case <-time.After(4 * time.Second):
			t.Fatalf("mutation absente : %s", want)
		}
	}
}

const spaceControlsCleared = `document.querySelector("#create-thread").hidden
	&& document.querySelector("#access").hidden && !document.querySelector("#access").open
	&& document.querySelector("#threads").childElementCount === 0
	&& document.querySelector("#space-identity").textContent === ""
	&& document.querySelector("#thread-title").value === ""
	&& document.querySelector("#access-person").value === ""`

type webStateFixture struct {
	*httptest.Server
	restricted           atomic.Bool
	singleSpace          atomic.Bool
	spaceReadOnly        atomic.Bool
	delaySpaceRights     atomic.Bool
	spaceRightsRequested chan struct{}
	releaseSpaceRights   chan struct{}
	reservation          atomic.Pointer[webReservationFixture]
	taskReads            atomic.Int32
	validPosts           atomic.Int32
	releaseOld           chan struct{}
	quietTick            chan struct{}
	keys                 chan string
	secondRequested      chan struct{}
	releaseSecond        chan struct{}
	spaceMutations       chan string
}

type webReservationFixture struct {
	serverStillReserved bool
	once                sync.Once
	expires             time.Time
	sent                chan time.Time
	releasePositions    chan struct{}
}

func startWebStateBrowser(t *testing.T, invertTaskResponses bool) (*webStateFixture, func(...string)) {
	t.Helper()
	if os.Getenv("COORD_TEST_WEBSTATE") != "1" {
		t.Skip("set COORD_TEST_WEBSTATE=1 to run Chromium regressions with agent-browser")
	}
	binary, err := exec.LookPath("agent-browser")
	if err != nil {
		t.Fatal(err)
	}
	fixture := &webStateFixture{
		releaseOld: make(chan struct{}), quietTick: make(chan struct{}, 1), keys: make(chan string, 2),
		secondRequested: make(chan struct{}, 1), releaseSecond: make(chan struct{}), spaceMutations: make(chan string, 2),
		spaceRightsRequested: make(chan struct{}), releaseSpaceRights: make(chan struct{}),
	}
	mux := http.NewServeMux()
	RegisterWeb(mux, func(*http.Request) (identity.Principal, error) {
		return identity.Principal{SessionID: "fixture"}, nil
	})
	mux.HandleFunc("GET /v1/spaces", func(w http.ResponseWriter, r *http.Request) {
		writable := !fixture.spaceReadOnly.Load()
		first := fmt.Sprintf(`{"space_id":"space","name":"Espace fixture","can_read":true,"can_write":%t,"can_manage_access":%t}`, writable, writable)
		const second = `{"space_id":"second","name":"Second espace","can_read":true,"can_write":true,"can_manage_access":true}`
		items := first
		if !fixture.singleSpace.Load() {
			items += "," + second
		}
		if fixture.delaySpaceRights.Swap(false) {
			close(fixture.spaceRightsRequested)
			select {
			case <-fixture.releaseSpaceRights:
			case <-r.Context().Done():
				return
			}
		}
		fixtureJSON(w, http.StatusOK, `{"items":[`+items+`]}`)
	})
	mux.HandleFunc("GET /v1/spaces/space/threads", func(w http.ResponseWriter, _ *http.Request) {
		fixtureJSON(w, http.StatusOK, `{"items":[{"thread_id":"fixture","title":"Incident fixture"}]}`)
	})
	mux.HandleFunc("GET /v1/spaces/second/threads", func(w http.ResponseWriter, r *http.Request) {
		select {
		case fixture.secondRequested <- struct{}{}:
		default:
		}
		select {
		case <-fixture.releaseSecond:
			fixtureJSON(w, http.StatusOK, `{"items":[{"thread_id":"second-fixture","title":"Incident du second espace"}]}`)
		case <-r.Context().Done():
		}
	})
	mux.HandleFunc("PUT /v1/spaces/{space}/members/{person}", func(w http.ResponseWriter, r *http.Request) {
		fixture.spaceMutations <- r.Method + " " + r.URL.Path
		fixtureJSON(w, http.StatusOK, `{}`)
	})
	mux.HandleFunc("POST /v1/spaces/{space}/threads", func(w http.ResponseWriter, r *http.Request) {
		fixture.spaceMutations <- r.Method + " " + r.URL.Path
		fixtureJSON(w, http.StatusCreated, `{"thread":{"thread_id":"second-fixture"}}`)
	})
	mux.HandleFunc("GET /v1/threads/fixture", func(w http.ResponseWriter, _ *http.Request) {
		writable := !fixture.restricted.Load()
		fixtureJSON(w, http.StatusOK, fmt.Sprintf(`{"thread_id":"fixture","space_id":"space","title":"Incident fixture","can_write":%t,"can_manage_access":%t}`, writable, writable))
	})
	mux.HandleFunc("GET /v1/threads/fixture/entries", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("after") == "0" {
			fixtureJSON(w, http.StatusOK, `{"entries":[{"entry_id":"first","seq":"1","kind":"thread_created","actor":{"person_name":"Alice"},"data":{}}]}`)
			return
		}
		select {
		case <-fixture.quietTick:
			fixtureJSON(w, http.StatusOK, `{"entries":[]}`)
		case <-r.Context().Done():
		}
	})
	mux.HandleFunc("GET /v1/threads/fixture/tasks", func(w http.ResponseWriter, r *http.Request) {
		read := fixture.taskReads.Add(1)
		if reservation := fixture.reservation.Load(); reservation != nil {
			reservation.once.Do(func() {
				reservation.expires = time.Now().Add(time.Second)
				if reservation.serverStillReserved {
					reservation.expires = time.Now().Add(-time.Minute)
				}
			})
			if reservation.serverStillReserved || time.Now().Before(reservation.expires) {
				fixtureJSON(w, http.StatusOK, fmt.Sprintf(`{"items":[{"title":"Tâche fixture","state":"reserved","expires_at":%q}]}`,
					reservation.expires.UTC().Format(time.RFC3339Nano)))
				select {
				case reservation.sent <- reservation.expires:
				default:
				}
				return
			}
			fixtureJSON(w, http.StatusOK, `{"items":[{"title":"Tâche fixture","state":"available"}]}`)
			return
		}
		if read == 1 && invertTaskResponses {
			select {
			case <-fixture.releaseOld:
				fixtureJSON(w, http.StatusOK, fmt.Sprintf(`{"items":[{"title":"Ancienne tâche","state":"reserved","expires_at":%q}]}`,
					time.Now().Add(5*time.Minute).UTC().Format(time.RFC3339)))
			case <-r.Context().Done():
			}
			return
		}
		fixtureJSON(w, http.StatusOK, `{"items":[{"title":"Tâche actuelle","state":"available"}]}`)
	})
	mux.HandleFunc("GET /v1/threads/fixture/read-positions", func(w http.ResponseWriter, r *http.Request) {
		if reservation := fixture.reservation.Load(); reservation != nil {
			select {
			case <-reservation.releasePositions:
			case <-r.Context().Done():
				return
			}
		}
		if fixture.restricted.Load() {
			fixtureJSON(w, http.StatusOK, `{"items":[{"agent_id":"agent-fixture","ack_through":"2"}]}`)
			return
		}
		fixtureJSON(w, http.StatusOK, `{"items":[{"agent_id":"agent-fixture","ack_through":"1"}]}`)
	})
	mux.HandleFunc("POST /v1/threads/fixture/entries", func(w http.ResponseWriter, r *http.Request) {
		var submitted struct{ Body string }
		if json.NewDecoder(r.Body).Decode(&submitted) != nil {
			fixtureJSON(w, http.StatusBadRequest, `{"error":{"code":"invalid_input"}}`)
			return
		}
		if submitted.Body == "secret-fictif-uniquement" {
			fixtureJSON(w, http.StatusUnprocessableEntity, `{"error":{"code":"secret_detected"}}`)
			return
		}
		fixture.keys <- r.Header.Get("Idempotency-Key")
		if fixture.validPosts.Add(1) == 1 {
			fixtureJSON(w, http.StatusServiceUnavailable, `{"error":{"code":"temporarily_unavailable"}}`)
		} else {
			fixtureJSON(w, http.StatusCreated, `{"entry_id":"accepted"}`)
		}
	})
	fixture.Server = httptest.NewServer(mux)
	t.Cleanup(fixture.Close)
	session := "webstate-fixture-" + strings.ToLower(rand.Text())
	browser := func(args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, append([]string{"--session", session}, args...)...)
		cmd.Env = append(os.Environ(), "AGENT_BROWSER_DEFAULT_TIMEOUT=4000")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %s: %v\n%s", args[0], err, out)
		}
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, binary, "--session", session, "close").Run()
		fixture.CloseClientConnections()
	})
	return fixture, browser
}

func fixtureJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprint(w, body)
}
