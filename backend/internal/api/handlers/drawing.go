package handlers

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"drawio/internal/drawing"
	"drawio/internal/lobby"

	"github.com/gorilla/websocket"
)

type DrawingHandler struct {
	LobbyManager   *lobby.Manager
	DrawingManager *drawing.Manager
	ResolvePlayer  PlayerResolver
}

func NewDrawingHandler(
	lobbyManager *lobby.Manager,
	drawingManager *drawing.Manager,
	resolvePlayer PlayerResolver,
) *DrawingHandler {
	return &DrawingHandler{
		LobbyManager:   lobbyManager,
		DrawingManager: drawingManager,
		ResolvePlayer:  resolvePlayer,
	}
}

var drawingUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,

	// Allow connections from the same hostname, including different
	// development ports such as localhost:5173 -> localhost:8080.
	// Restrict this further to your frontend origin in production.
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")

		if origin == "" {
			return true
		}

		parsed, err := url.Parse(origin)
		if err != nil {
			return false
		}

		requestHost := r.Host

		if host, _, err := net.SplitHostPort(requestHost); err == nil {
			requestHost = host
		}

		return strings.EqualFold(parsed.Hostname(), requestHost)
	},
}

func (h *DrawingHandler) Connect(
	w http.ResponseWriter,
	r *http.Request,
) {
	// Authenticate player.
	player, err := h.ResolvePlayer(r)

	if err != nil {
		writeError(w, http.StatusUnauthorized, "Authentication required")
		return
	}

	code := r.PathValue("code")

	// Retrieve lobby.
	currentLobby, err := h.LobbyManager.GetLobby(code)

	if err != nil {
		if errors.Is(err, lobby.ErrLobbyNotFound) {
			writeError(w, http.StatusNotFound, "Lobby not found")
		} else {
			writeError(w, http.StatusInternalServerError, "Could not retrieve lobby")
		}

		return
	}

	// Verify membership.
	if !isLobbyMember(currentLobby, player) {
		writeError(w, http.StatusForbidden, "You are not a member of this lobby")
		return
	}

	// Drawing is only available during a drawing turn.
	if currentLobby.State != lobby.StateDrawing {
		writeError(w, http.StatusConflict, "The game is not currently drawing")
		return
	}

	// Upgrade HTTP to WebSocket.
	conn, err := drawingUpgrader.Upgrade(w, r, nil)

	if err != nil {
		return
	}

	client := h.DrawingManager.Register(code, conn, *currentLobby.Drawer,)

	// Start the outgoing message handler.
	go h.writePump(client)

	// Process incoming messages.
	h.readPump(code, player, client)
}

// writePump sends queued messages to the WebSocket client.
func (h *DrawingHandler) writePump(client *drawing.Client) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	defer client.Close()

	for {
		select {
		case message, ok := <-client.Send():
			if !ok {
				return
			}

			if err := client.WriteMessage(
				websocket.TextMessage,
				message,
			); err != nil {
				return
			}

		case <-ticker.C:
			if err := client.Ping(); err != nil {
				return
			}
		}
	}
}

// readPump receives drawing changes from a client.
func (h *DrawingHandler) readPump(
	code string,
	player lobby.Player,
	client *drawing.Client,
) {
	defer func() {
		h.DrawingManager.Unregister(code, client)
		client.Close()
	}()

	client.SetReadLimit(4 << 20)
	client.SetReadDeadline(time.Now().Add(60 * time.Second))

	client.SetPongHandler(func(string) error {
		return client.SetReadDeadline(time.Now().Add(60 * time.Second))
	})

	for {
		_, data, err := client.ReadMessage()

		if err != nil {
			return
		}

		var message drawing.ClientMessage

		if err := json.Unmarshal(data, &message); err != nil {
			return
		}

		// Revalidate membership and game state for every message.
		currentLobby, err := h.LobbyManager.GetLobby(code)

		if err != nil {
			return
		}

		if !isLobbyMember(currentLobby, player) {
			return
		}

		if currentLobby.State != lobby.StateDrawing {
			return
		}

		// Only the current drawer may publish drawing changes.
		if currentLobby.Drawer == nil ||
			*currentLobby.Drawer != playerKey(player) {
			return
		}

		switch message.Type {
		case "snapshot":
			if err := h.DrawingManager.PublishSnapshot(
				code,
				client,
				message.Snapshot,
			); err != nil {
				return
			}

		case "changes":
			if err := h.DrawingManager.PublishChanges(
				code,
				client,
				message,
			); err != nil {
				return
			}
		case "reset":
			h.DrawingManager.ClearRoom(code)
		default:
			return
		}

		client.RefreshReadDeadline()
	}
}
