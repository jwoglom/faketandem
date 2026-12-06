//nolint:revive // api is a standard package name for API servers
package api

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jwoglom/faketandem/pkg/bluetooth"
	"github.com/jwoglom/faketandem/pkg/settings"
	"github.com/jwoglom/faketandem/ui"

	"github.com/gorilla/websocket"
	"github.com/jwoglom/faketandem/pkg/log"
)

// DefaultAddr is the address the API server listens on when none is configured.
const DefaultAddr = ":8080"

// Server provides a WebSocket API for monitoring and controlling the pump emulator
type Server struct {
	http.Handler

	ble   bluetooth.Transport
	uiDir string

	// clients is every websocket currently connected. Events are broadcast to
	// all of them and a reply to a command goes back to the socket that sent
	// it, so the web UI, a harness and an ad-hoc debugging client can all be
	// attached at once.
	//
	// This replaced a single shared *websocket.Conn whose reader cleared the
	// field on ANY socket closing: opening a second client and closing it
	// silently killed the first one's event stream.
	clients         map[*websocket.Conn]*wsClient
	mtx             sync.Mutex
	settingsManager *settings.Manager

	// extraRoutes, when set, registers additional endpoints on the mux at
	// startup. It is how the integration-harness API (clock, state, log,
	// faults) attaches without this package having to know about pump state,
	// the router or the fault injector.
	extraRoutes func(mux *http.ServeMux)
	// extraEndpoints are the lines those routes contribute to the index page.
	extraEndpoints []string

	// Callback for when a command is received from the websocket
	commandHandler CommandHandler
	pairingProgress BleEvent
}

// CommandHandler is called when a command is received via websocket
type CommandHandler func(command string, params map[string]interface{})

// PumpState represents the current state of the pump emulator
type PumpState struct {
	Connected       bool              `json:"connected"`
	Characteristics map[string]string `json:"characteristics"`
}

// BleEvent represents a BLE event sent to websocket clients
type BleEvent struct {
	Type           string `json:"type"`
	Characteristic string `json:"characteristic,omitempty"`
	Data           string `json:"data,omitempty"`
	Message        string `json:"message,omitempty"`
	PairingCode    string `json:"pairing_code,omitempty"`
	Authenticated  *bool  `json:"authenticated,omitempty"`
	LongTermKey    string `json:"long_term_key,omitempty"`
}

// clientQueueSize is how many frames may wait for one websocket client before
// the server gives up on it. It is generous so that a burst (a pairing
// handshake, a bolus) never drops a client that is reading normally.
const clientQueueSize = 512

// clientWriteTimeout bounds one frame's write to a socket. A client that has
// stopped reading fills its TCP buffers, and without a deadline the write
// would block forever. A variable so tests can shorten it.
var clientWriteTimeout = 10 * time.Second

var (
	errClientClosed  = errors.New("websocket client closed")
	errClientTooSlow = errors.New("websocket client is not reading; dropped it")
)

// wsClient is one connected websocket. Frames for it go through out to its
// own writer goroutine, so sending to it never blocks the caller.
//
// Broadcasts used to write on the caller's goroutine with no deadline. The
// caller is often the emulator's message path: the virtual transport's
// attach handler, the BLE write handler. A client that connected and then
// stopped reading (a harness that only reads while it waits for a reply)
// filled its socket buffer after a few hours of events, and the next
// broadcast blocked for good. Under the virtual transport that froze the
// connection right after attach_ack, before the central could subscribe:
// attached, nothing subscribed, and every later connect refused as busy.
type wsClient struct {
	conn      *websocket.Conn
	out       chan []byte
	done      chan struct{}
	closeOnce sync.Once
}

func newWSClient(conn *websocket.Conn) *wsClient {
	return &wsClient{
		conn: conn,
		out:  make(chan []byte, clientQueueSize),
		done: make(chan struct{}),
	}
}

// send queues one already-marshaled frame for this client. It never blocks:
// a client whose queue is full has stopped reading, so it is closed and
// dropped instead of stalling everyone else.
func (c *wsClient) send(data []byte) error {
	select {
	case <-c.done:
		return errClientClosed
	default:
	}
	select {
	case c.out <- data:
		return nil
	case <-c.done:
		return errClientClosed
	default:
		c.close()
		return errClientTooSlow
	}
}

// writeLoop writes queued frames in order until the client closes or a write
// fails or times out.
func (c *wsClient) writeLoop() {
	defer c.close()
	for {
		select {
		case data := <-c.out:
			if err := c.conn.SetWriteDeadline(time.Now().Add(clientWriteTimeout)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, data); err != nil {
				log.Infof("Dropping websocket client: %v", err)
				return
			}
		case <-c.done:
			return
		}
	}
}

// close stops the writer and closes the socket, which also ends the reader
// and so removes the client. It is safe to call more than once and from any
// goroutine; gorilla/websocket allows Close concurrently with other calls.
func (c *wsClient) close() {
	c.closeOnce.Do(func() {
		close(c.done)
		if err := c.conn.Close(); err != nil {
			log.Debugf("Error closing websocket: %v", err)
		}
	})
}

// New creates a new API server
func New(ble bluetooth.Transport) *Server {
	return &Server{
		ble:     ble,
		clients: make(map[*websocket.Conn]*wsClient),
	}
}

// snapshotClients returns the currently connected clients, so a broadcast can
// write without holding the server lock (a slow or wedged socket must not
// block the emulator's message path).
func (s *Server) snapshotClients() []*wsClient {
	s.mtx.Lock()
	defer s.mtx.Unlock()

	if len(s.clients) == 0 {
		return nil
	}
	out := make([]*wsClient, 0, len(s.clients))
	for _, c := range s.clients {
		out = append(out, c)
	}
	return out
}

// broadcast queues data for every connected client. It never blocks on a
// client, so it is safe to call from the emulator's message path.
func (s *Server) broadcast(data []byte) {
	for _, c := range s.snapshotClients() {
		if err := c.send(data); err != nil {
			log.Warnf("Failed to send websocket message: %v", err)
		}
	}
}

// removeClient drops conn from the client set. It is a no-op for a socket that
// was already removed, and it never touches any other client -- which is the
// whole point of the change away from a single shared connection.
func (s *Server) removeClient(conn *websocket.Conn) {
	s.mtx.Lock()
	defer s.mtx.Unlock()
	delete(s.clients, conn)
}

// SetUIDir serves the web UI from dir instead of the copy built into the binary.
func (s *Server) SetUIDir(dir string) {
	s.uiDir = dir
}

// SetSettingsManager sets the settings manager for this server
func (s *Server) SetSettingsManager(manager *settings.Manager) {
	s.settingsManager = manager
}

// SetExtraRoutes registers a callback that installs additional endpoints on
// the server's mux, along with the lines describing them on the index page.
func (s *Server) SetExtraRoutes(register func(mux *http.ServeMux), endpoints []string) {
	s.extraRoutes = register
	s.extraEndpoints = endpoints
}

// SetCommandHandler sets the callback for when commands are received
func (s *Server) SetCommandHandler(handler CommandHandler) {
	s.commandHandler = handler
}

// Start starts the HTTP/WebSocket server on addr (blocking).
func (s *Server) Start(addr string) {
	if addr == "" {
		addr = DefaultAddr
	}
	fmt.Printf("Pump emulator web API listening on %s\n", addr)
	mux := http.NewServeMux()
	s.setupRoutes(mux)
	if err := http.ListenAndServe(addr, mux); err != nil { //nolint:gosec // local development/emulator server, no timeouts needed
		log.Fatalf("HTTP server failed: %v", err)
	}
}

// uiFileSystem is the web UI served at /ui/, and where it comes from for the log.
func (s *Server) uiFileSystem() (http.FileSystem, string) {
	if s.uiDir != "" {
		return http.Dir(s.uiDir), s.uiDir
	}
	return http.FS(ui.Files), "the copy built into the binary"
}

// SendEvent sends a BLE event to every connected websocket client.
func (s *Server) SendEvent(event BleEvent) {
	data, err := json.Marshal(event)
	if err != nil {
		log.Errorf("Failed to marshal event: %v", err)
		return
	}

	s.broadcast(data)
}

// SendWriteEvent sends a notification that data was written to a characteristic
func (s *Server) SendWriteEvent(charType bluetooth.CharacteristicType, data []byte) {
	s.SendEvent(BleEvent{
		Type:           "write",
		Characteristic: charType.String(),
		Data:           hex.EncodeToString(data),
	})
}

// SendReadEvent sends a notification that data was read from a characteristic
func (s *Server) SendReadEvent(charType bluetooth.CharacteristicType, data []byte) {
	s.SendEvent(BleEvent{
		Type:           "read",
		Characteristic: charType.String(),
		Data:           hex.EncodeToString(data),
	})
}

// SendNotifyEvent sends a notification that data was sent via notification
func (s *Server) SendNotifyEvent(charType bluetooth.CharacteristicType, data []byte) {
	s.SendEvent(BleEvent{
		Type:           "notify",
		Characteristic: charType.String(),
		Data:           hex.EncodeToString(data),
	})
}

// SendConnectionEvent sends a connection status event
func (s *Server) SendConnectionEvent(connected bool) {
	eventType := "disconnected"
	if connected {
		eventType = "connected"
	}
	s.SendEvent(BleEvent{
		Type: eventType,
	})
}

// SendPairingState sends pairing code, authentication status, and the cached
// JPAKE long-term key (hex-encoded, empty if none cached) to websocket clients
func (s *Server) SendPairingState(pairingCode string, authenticated bool, longTermKey []byte) {
	authValue := authenticated
	s.SendEvent(BleEvent{
		Type:          "pairing_state",
		PairingCode:   pairingCode,
		Authenticated: &authValue,
		LongTermKey:   hex.EncodeToString(longTermKey),
	})
}

// SendLatestPairingProgress replays the retained status when the UI refreshes.
func (s *Server) SendLatestPairingProgress() {
	s.mtx.Lock()
	progress := s.pairingProgress
	s.mtx.Unlock()
	if progress.Type != "" {
		s.SendEvent(progress)
	}
}

// SendPairingProgress retains the latest attempt's status for refresh/reconnect
// and broadcasts progress independently of the final authenticated boolean.
func (s *Server) SendPairingProgress(message string, failed bool) {
	eventType := "pairing_progress"
	if failed {
		eventType = "pairing_error"
	}
	event := BleEvent{Type: eventType, Message: message}
	s.mtx.Lock()
	s.pairingProgress = event
	s.mtx.Unlock()
	s.SendEvent(event)
}

// SendPumpState sends the latest pump connection status to websocket clients
func (s *Server) SendPumpState() {
	s.sendState()
}

func (s *Server) setupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.WriteString(w, s.indexPage()); err != nil {
			log.Warnf("Failed to write response: %v", err)
		}
	})
	uiFS, uiSource := s.uiFileSystem()
	log.Infof("Serving web UI from %s", uiSource)
	uiHandler := http.FileServer(uiFS)
	mux.Handle("/ui/", http.StripPrefix("/ui/", uiHandler))
	mux.HandleFunc("/ui", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/ui/", http.StatusMovedPermanently)
	})
	mux.Handle("/ws", s)
	mux.HandleFunc("/api/settings", s.handleSettingsAPI)
	mux.HandleFunc("/api/settings/", s.handleSettingsAPI)
	mux.HandleFunc("/api/bluetooth/pairingstate", s.handlePairingStateAPI)
	if s.extraRoutes != nil {
		s.extraRoutes(mux)
	}
}

// indexPage lists the endpoints this server exposes.
func (s *Server) indexPage() string {
	var b strings.Builder
	b.WriteString("Pump Emulator API - Connect via WebSocket at /ws\n\n")
	b.WriteString("Settings API:\n")
	b.WriteString("  GET    /api/settings\n")
	b.WriteString("  GET    /api/settings/{messageType}\n")
	b.WriteString("  PUT    /api/settings/{messageType}\n")
	b.WriteString("  POST   /api/settings/{messageType}/reset\n\n")
	b.WriteString("Bluetooth Pairing API:\n")
	b.WriteString("  GET    /api/bluetooth/pairingstate\n")
	b.WriteString("  POST   /api/bluetooth/pairingstate\n")
	b.WriteString("  States: NotDiscoverable, DiscoverableOnly, PairStep1, PairStep2\n")
	if len(s.extraEndpoints) > 0 {
		b.WriteString("\nIntegration harness API:\n")
		for _, line := range s.extraEndpoints {
			b.WriteString("  " + line + "\n")
		}
	}
	return b.String()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	log.Infof("WebSocket connection from: %s", r.Host)

	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Errorf("WebSocket upgrade failed: %v", err)
		return
	}

	client := newWSClient(ws)
	go client.writeLoop()

	s.mtx.Lock()
	s.clients[ws] = client
	count := len(s.clients)
	s.mtx.Unlock()

	log.Debugf("WebSocket client attached (%d connected)", count)

	// Send initial state to the socket that just connected, not to everyone.
	s.sendStateTo(client)

	// Listen for messages
	s.reader(client)
}

// stateFrame marshals the current pump connection status.
func (s *Server) stateFrame() ([]byte, error) {
	return json.Marshal(PumpState{
		Connected:       s.ble.IsConnected(),
		Characteristics: make(map[string]string),
	})
}

// sendState broadcasts the pump connection status to every client.
func (s *Server) sendState() {
	data, err := s.stateFrame()
	if err != nil {
		log.Errorf("Failed to marshal state: %v", err)
		return
	}
	s.broadcast(data)
}

// sendStateTo answers one client, so a getState command replies to whoever
// asked rather than to whichever socket happened to connect last.
func (s *Server) sendStateTo(c *wsClient) {
	data, err := s.stateFrame()
	if err != nil {
		log.Errorf("Failed to marshal state: %v", err)
		return
	}
	if err := c.send(data); err != nil {
		log.Errorf("Failed to send state: %v", err)
	}
}

func (s *Server) reader(c *wsClient) {
	defer func() {
		s.removeClient(c.conn)
		c.close()
	}()

	for {
		_, p, err := c.conn.ReadMessage()
		if err != nil {
			log.Infof("WebSocket read error: %v", err)
			return
		}
		log.Debugf("Received WebSocket message: %s", string(p))
		s.handleCommand(c, p)
	}
}

func (s *Server) handleCommand(c *wsClient, data []byte) {
	var msg map[string]interface{}
	if err := json.Unmarshal(data, &msg); err != nil {
		log.Errorf("Failed to parse command: %v", err)
		return
	}

	command, ok := msg["command"].(string)
	if !ok {
		log.Error("Command field missing or not a string")
		return
	}

	// Handle built-in commands
	switch command {
	case "getState":
		s.sendStateTo(c)
		return
	case "notify":
		// Send a notification on a characteristic
		charName, _ := msg["characteristic"].(string)
		dataHex, _ := msg["data"].(string)
		s.handleNotifyCommand(charName, dataHex)
		return
	case "setCharacteristic":
		// Set data for a characteristic (for reads)
		charName, _ := msg["characteristic"].(string)
		dataHex, _ := msg["data"].(string)
		s.handleSetCharacteristicCommand(charName, dataHex)
		return
	}

	// Pass to custom handler
	if s.commandHandler != nil {
		s.commandHandler(command, msg)
	}
}

func (s *Server) handleNotifyCommand(charName string, dataHex string) {
	charType := s.parseCharacteristicName(charName)
	if charType < 0 {
		log.Errorf("Unknown characteristic: %s", charName)
		return
	}

	data, err := hex.DecodeString(dataHex)
	if err != nil {
		log.Errorf("Invalid hex data: %v", err)
		return
	}

	if err := s.ble.Notify(charType, data); err != nil {
		log.Errorf("Failed to send notification: %v", err)
	}
}

func (s *Server) handleSetCharacteristicCommand(charName string, dataHex string) {
	charType := s.parseCharacteristicName(charName)
	if charType < 0 {
		log.Errorf("Unknown characteristic: %s", charName)
		return
	}

	data, err := hex.DecodeString(dataHex)
	if err != nil {
		log.Errorf("Invalid hex data: %v", err)
		return
	}

	s.ble.SetCharacteristicData(charType, data)
}

func (s *Server) parseCharacteristicName(name string) bluetooth.CharacteristicType {
	switch name {
	case "CurrentStatus":
		return bluetooth.CharCurrentStatus
	case "QualifyingEvents":
		return bluetooth.CharQualifyingEvents
	case "HistoryLog":
		return bluetooth.CharHistoryLog
	case "Authorization":
		return bluetooth.CharAuthorization
	case "Control":
		return bluetooth.CharControl
	case "ControlStream":
		return bluetooth.CharControlStream
	default:
		return -1
	}
}

// handleSettingsAPI handles the RESTful settings API
func (s *Server) handleSettingsAPI(w http.ResponseWriter, r *http.Request) {
	if s.settingsManager == nil {
		http.Error(w, "Settings manager not initialized", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	// Parse the path to extract message type
	path := strings.TrimPrefix(r.URL.Path, "/api/settings")
	path = strings.Trim(path, "/")

	switch r.Method {
	case http.MethodGet:
		if path == "" {
			// GET /api/settings - list all configurations
			s.handleGetAllSettings(w, r)
		} else {
			// GET /api/settings/{messageType} - get specific configuration
			s.handleGetSetting(w, r, path)
		}

	case http.MethodPut:
		// PUT /api/settings/{messageType} - update configuration
		s.handleUpdateSetting(w, r, path)

	case http.MethodPost:
		// POST /api/settings/{messageType}/reset - reset state
		if strings.HasSuffix(path, "/reset") {
			messageType := strings.TrimSuffix(path, "/reset")
			s.handleResetSetting(w, r, messageType)
		} else {
			http.Error(w, "Invalid POST endpoint", http.StatusNotFound)
		}

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleGetAllSettings returns all registered settings configurations
//
//nolint:unparam // r is required by http.HandlerFunc interface
func (s *Server) handleGetAllSettings(w http.ResponseWriter, _ *http.Request) {
	configs := s.settingsManager.GetAllConfigs()

	if err := json.NewEncoder(w).Encode(configs); err != nil {
		log.Errorf("Failed to encode settings: %v", err)
		http.Error(w, "Failed to encode response", http.StatusInternalServerError)
	}
}

// handleGetSetting returns a specific settings configuration
//
//nolint:unparam // r is required by http.HandlerFunc interface
func (s *Server) handleGetSetting(w http.ResponseWriter, _ *http.Request, messageType string) {
	config, err := s.settingsManager.GetConfig(messageType)
	if err != nil {
		http.Error(w, fmt.Sprintf("Configuration not found: %s", err), http.StatusNotFound)
		return
	}

	if err := json.NewEncoder(w).Encode(config); err != nil {
		log.Errorf("Failed to encode setting: %v", err)
		http.Error(w, "Failed to encode response", http.StatusInternalServerError)
	}
}

// handleUpdateSetting updates a settings configuration
func (s *Server) handleUpdateSetting(w http.ResponseWriter, r *http.Request, messageType string) {
	if messageType == "" {
		http.Error(w, "Message type is required", http.StatusBadRequest)
		return
	}

	// Read the request body
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to read request body: %v", err), http.StatusBadRequest)
		return
	}
	defer func() {
		if err := r.Body.Close(); err != nil {
			log.Debugf("Error closing request body: %v", err)
		}
	}()

	// Parse the configuration
	var config settings.ResponseConfig
	if err := json.Unmarshal(body, &config); err != nil {
		http.Error(w, fmt.Sprintf("Failed to parse configuration: %v", err), http.StatusBadRequest)
		return
	}

	// Update the configuration
	if err := s.settingsManager.SetConfig(messageType, &config); err != nil {
		http.Error(w, fmt.Sprintf("Failed to set configuration: %v", err), http.StatusBadRequest)
		return
	}

	// Return the updated configuration
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(map[string]interface{}{
		"status":  "success",
		"message": fmt.Sprintf("Configuration updated for %s", messageType),
	}); err != nil {
		log.Errorf("Failed to encode update response: %v", err)
	}
}

// handleResetSetting resets the state for a settings configuration
//
//nolint:unparam // r is required by http.HandlerFunc interface
func (s *Server) handleResetSetting(w http.ResponseWriter, _ *http.Request, messageType string) {
	if messageType == "" {
		http.Error(w, "Message type is required", http.StatusBadRequest)
		return
	}

	if err := s.settingsManager.ResetState(messageType); err != nil {
		http.Error(w, fmt.Sprintf("Failed to reset state: %v", err), http.StatusNotFound)
		return
	}

	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(map[string]interface{}{
		"status":  "success",
		"message": fmt.Sprintf("State reset for %s", messageType),
	}); err != nil {
		log.Errorf("Failed to encode reset response: %v", err)
	}
}

// handlePairingStateAPI handles the Bluetooth pairing state API
func (s *Server) handlePairingStateAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	switch r.Method {
	case http.MethodGet:
		// GET /api/bluetooth/pairingstate - get current pairing state
		state := s.ble.GetPairingState()
		if err := json.NewEncoder(w).Encode(map[string]interface{}{
			"pairingState": state,
		}); err != nil {
			log.Errorf("Failed to encode pairing state: %v", err)
			http.Error(w, "Failed to encode response", http.StatusInternalServerError)
		}

	case http.MethodPost:
		// POST /api/bluetooth/pairingstate - set pairing state
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, fmt.Sprintf("Failed to read request body: %v", err), http.StatusBadRequest)
			return
		}
		defer func() {
			if err := r.Body.Close(); err != nil {
				log.Debugf("Error closing request body: %v", err)
			}
		}()

		var req struct {
			PairingState bluetooth.PairingState `json:"pairingState"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, fmt.Sprintf("Failed to parse request: %v", err), http.StatusBadRequest)
			return
		}

		// Validate the pairing state
		validStates := map[bluetooth.PairingState]bool{
			bluetooth.PairingStateNotDiscoverable:  true,
			bluetooth.PairingStateDiscoverableOnly: true,
			bluetooth.PairingStatePairStep1:        true,
			bluetooth.PairingStatePairStep2:        true,
		}
		if !validStates[req.PairingState] {
			http.Error(w, fmt.Sprintf("Invalid pairing state: %v. Valid states: NotDiscoverable, DiscoverableOnly, PairStep1, PairStep2", req.PairingState), http.StatusBadRequest)
			return
		}

		if err := s.ble.SetPairingState(req.PairingState); err != nil {
			http.Error(w, fmt.Sprintf("Failed to set pairing state: %v", err), http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusOK)
		if err := json.NewEncoder(w).Encode(map[string]interface{}{
			"status":       "success",
			"pairingState": req.PairingState,
			"message":      fmt.Sprintf("Pairing state set to %v", req.PairingState),
		}); err != nil {
			log.Errorf("Failed to encode pairing state response: %v", err)
		}

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin:     func(r *http.Request) bool { return true },
}
