//nolint:revive // api is a standard package name for API servers
package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/jwoglom/faketandem/pkg/bluetooth"
)

// fakeTransport is the minimum of bluetooth.Transport the websocket path
// touches: it only ever asks whether a central is connected.
type fakeTransport struct{ connected bool }

func TestPairingProgressIsBroadcastAndRetained(t *testing.T) {
	server := New(&fakeTransport{})
	srv := httptest.NewServer(wsMux(server))
	defer srv.Close()
	conn := dialWS(t, srv)
	server.SendPairingProgress("App disconnected before authentication completed.", true)
	first := readEvent(t, conn)
	if first.Type != "pairing_error" || first.Message == "" {
		t.Fatalf("missing pairing failure: %+v", first)
	}
	server.SendLatestPairingProgress()
	if retained := readEvent(t, conn); retained != first {
		t.Fatalf("refresh lost failure: got %+v, want %+v", retained, first)
	}
	server.SendPairingProgress("Pairing completed successfully.", false)
	if success := readEvent(t, conn); success.Type != "pairing_progress" {
		t.Fatalf("failure did not clear on success: %+v", success)
	}
}

func (f *fakeTransport) SetWriteHandler(bluetooth.WriteHandler)                     {}
func (f *fakeTransport) SetReadHandler(bluetooth.ReadHandler)                       {}
func (f *fakeTransport) SetConnectionHandler(bluetooth.ConnectionHandler)           {}
func (f *fakeTransport) SetCharacteristicData(bluetooth.CharacteristicType, []byte) {}
func (f *fakeTransport) Notify(bluetooth.CharacteristicType, []byte) error          { return nil }
func (f *fakeTransport) IsConnected() bool                                          { return f.connected }
func (f *fakeTransport) ShutdownConnection()                                        {}
func (f *fakeTransport) SetPairingState(bluetooth.PairingState) error               { return nil }
func (f *fakeTransport) GetPairingState() bluetooth.PairingState {
	return bluetooth.PairingStateNotDiscoverable
}

// wsMux serves only the websocket endpoint, which is all these tests drive.
func wsMux(s *Server) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/ws", s)
	return mux
}

// dialWS opens a websocket client against srv and drains the initial state
// frame the server sends on connect.
func dialWS(t *testing.T, srv *httptest.Server) *websocket.Conn {
	t.Helper()

	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("failed to dial %s: %v", url, err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("failed to set read deadline: %v", err)
	}
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatalf("did not receive the initial state frame: %v", err)
	}
	return conn
}

// readEvent reads one frame and decodes it as a BleEvent.
func readEvent(t *testing.T, conn *websocket.Conn) BleEvent {
	t.Helper()

	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("failed to set read deadline: %v", err)
	}
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("failed to read event: %v", err)
	}
	var event BleEvent
	if err := json.Unmarshal(data, &event); err != nil {
		t.Fatalf("failed to decode event %s: %v", data, err)
	}
	return event
}

// TestSurvivesAnotherClientDisconnecting is the regression this multi-client
// rework exists for: the reader's defer used to clear the single shared
// connection whenever ANY socket closed, so closing a second, short-lived
// client silently killed the first client's event stream. Nothing reported an
// error -- events simply stopped arriving.
func TestSurvivesAnotherClientDisconnecting(t *testing.T) {
	server := New(&fakeTransport{})
	srv := httptest.NewServer(wsMux(server))
	defer srv.Close()

	first := dialWS(t, srv)

	second := dialWS(t, srv)
	if err := second.Close(); err != nil {
		t.Fatalf("failed to close the second client: %v", err)
	}
	// Let the server's reader goroutine observe the close before we test that
	// it removed only that client.
	waitForClients(t, server, 1)

	server.SendEvent(BleEvent{Type: "notify", Message: "after the other client left"})

	event := readEvent(t, first)
	if event.Message != "after the other client left" {
		t.Errorf("first client received %+v, want the event sent after the second closed", event)
	}
}

// TestBroadcastsToEveryClient checks the other half: an event reaches all
// connected clients, not just the most recent one.
func TestBroadcastsToEveryClient(t *testing.T) {
	server := New(&fakeTransport{})
	srv := httptest.NewServer(wsMux(server))
	defer srv.Close()

	first := dialWS(t, srv)
	second := dialWS(t, srv)

	server.SendEvent(BleEvent{Type: "connected", Message: "hello both"})

	for i, conn := range []*websocket.Conn{first, second} {
		if event := readEvent(t, conn); event.Message != "hello both" {
			t.Errorf("client %d received %+v, want the broadcast event", i, event)
		}
	}
}

// TestGetStateRepliesToTheRequester checks that a command's reply goes back to
// the socket that sent it.
func TestGetStateRepliesToTheRequester(t *testing.T) {
	server := New(&fakeTransport{connected: true})
	srv := httptest.NewServer(wsMux(server))
	defer srv.Close()

	first := dialWS(t, srv)
	second := dialWS(t, srv)

	if err := second.WriteMessage(websocket.TextMessage, []byte(`{"command":"getState"}`)); err != nil {
		t.Fatalf("failed to send getState: %v", err)
	}

	if err := second.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("failed to set read deadline: %v", err)
	}
	_, data, err := second.ReadMessage()
	if err != nil {
		t.Fatalf("requester did not get a reply: %v", err)
	}
	var state PumpState
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("failed to decode state %s: %v", data, err)
	}
	if !state.Connected {
		t.Errorf("state reply = %+v, want connected", state)
	}

	// The other client must not have been sent the reply. A broadcast would
	// land here; with nothing pending, the read times out instead.
	if err := first.SetReadDeadline(time.Now().Add(300 * time.Millisecond)); err != nil {
		t.Fatalf("failed to set read deadline: %v", err)
	}
	if _, unexpected, err := first.ReadMessage(); err == nil {
		t.Errorf("the other client received the command reply %s; it should go only to the requester", unexpected)
	}
}

// waitForClients blocks until the server holds exactly want clients.
func waitForClients(t *testing.T, s *Server, want int) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mtx.Lock()
		got := len(s.clients)
		s.mtx.Unlock()
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("server has %d websocket clients, want %d", got, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTheWebUIIsBuiltIntoTheBinary(t *testing.T) {
	srv := httptest.NewServer(routes(New(&fakeTransport{})))
	defer srv.Close()
	for path, marker := range map[string]string{
		"/ui/":           `<script src="app.js">`,
		"/ui/app.js":     "/api/bluetooth/pairingstate",
		"/ui/styles.css": "{",
	} {
		if body := get(t, srv.URL+path); !strings.Contains(body, marker) {
			t.Errorf("%s: %q not in body:\n%.200s", path, marker, body)
		}
	}
}

func TestUIDirServesTheWebUIFromDiskInstead(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<p>edited on disk</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := New(&fakeTransport{})
	server.SetUIDir(dir)
	srv := httptest.NewServer(routes(server))
	defer srv.Close()
	if body := get(t, srv.URL+"/ui/"); body != "<p>edited on disk</p>" {
		t.Fatalf("got %q", body)
	}
}

func routes(s *Server) http.Handler {
	mux := http.NewServeMux()
	s.setupRoutes(mux)
	return mux
}

func get(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url) //nolint:gosec // test URL
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d %s", url, resp.StatusCode, body)
	}
	return string(body)
}

// TestStalledClientDoesNotBlockBroadcasts is the tandemkit-stress wedge: a
// client that connects and then never reads (a harness that only reads while
// it waits for a reply) fills its socket buffers, and a broadcast written on
// the caller's goroutine with no deadline then blocks forever. The caller is
// the emulator's message path, so under the virtual transport the central's
// connection froze right after attach_ack. Broadcasts must keep returning,
// a reading client must keep getting events, and the stalled one is dropped.
func TestStalledClientDoesNotBlockBroadcasts(t *testing.T) {
	restore := clientWriteTimeout
	clientWriteTimeout = 200 * time.Millisecond
	t.Cleanup(func() { clientWriteTimeout = restore })

	server := New(&fakeTransport{})
	srv := httptest.NewServer(wsMux(server))
	defer srv.Close()

	stalled := dialWS(t, srv) // never read from again
	_ = stalled
	reader := dialWS(t, srv)
	waitForClients(t, server, 2)

	// Keep the reading client drained, as the web UI would be.
	received := make(chan BleEvent, 16)
	var readCount atomic.Int64
	go func() {
		for {
			if err := reader.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return
			}
			_, data, err := reader.ReadMessage()
			if err != nil {
				return
			}
			var event BleEvent
			if json.Unmarshal(data, &event) != nil {
				continue
			}
			if event.Type == "marker" {
				received <- event
			} else {
				readCount.Add(1)
			}
		}
	}()

	// Far more than loopback socket buffers hold: 64 MiB in 32 KiB frames.
	// Every 64 frames the sender lets the reading client catch up, so only
	// the client that stopped reading falls behind.
	payload := strings.Repeat("x", 32*1024)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 1; i <= 2048; i++ {
			server.SendEvent(BleEvent{Type: "write", Data: payload})
			if i%64 != 0 {
				continue
			}
			for deadline := time.Now().Add(5 * time.Second); readCount.Load() < int64(i); {
				if time.Now().After(deadline) {
					return
				}
				time.Sleep(time.Millisecond)
			}
		}
		server.SendEvent(BleEvent{Type: "marker", Message: "after the flood"})
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("broadcast blocked behind a client that stopped reading")
	}

	select {
	case event := <-received:
		if event.Message != "after the flood" {
			t.Fatalf("reading client got %+v, want the marker", event)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the reading client stopped receiving events")
	}

	// The stalled client is dropped; the reading one stays.
	waitForClients(t, server, 1)
}

// TestSendToAClosedClientDoesNotBlock covers the window between a client
// being closed and its reader removing it: a broadcast in that window must
// return at once rather than wait on a writer that has exited.
func TestSendToAClosedClientDoesNotBlock(t *testing.T) {
	server := New(&fakeTransport{})
	srv := httptest.NewServer(wsMux(server))
	defer srv.Close()

	_ = dialWS(t, srv)
	waitForClients(t, server, 1)
	clients := server.snapshotClients()
	if len(clients) != 1 {
		t.Fatalf("want 1 client, have %d", len(clients))
	}
	c := clients[0]
	c.close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < clientQueueSize*2; i++ {
			if err := c.send([]byte(`{}`)); err == nil {
				t.Error("send to a closed client reported success")
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("send to a closed client blocked")
	}
	waitForClients(t, server, 0)
}
