package handlers

import (
	"encoding/json"
	"errors"
	"log"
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
	log.Println("Drawing WebSocket request received:", r.URL.Path)
	code := r.PathValue("code")

	log.Printf(
		"[DRAWING] Connection request: code=%s origin=%s remote=%s",
		code,
		r.Header.Get("Origin"),
		r.RemoteAddr,
	)

	player, err := h.ResolvePlayer(r)
	if err != nil {
		log.Printf("[DRAWING] Authentication failed: %v", err)
		writeError(w, http.StatusUnauthorized, "Authentication required")
		return
	}

	log.Printf("[DRAWING] Authenticated player: %+v", player)

	currentLobby, err := h.LobbyManager.GetLobby(code)
	if err != nil {
		log.Printf("[DRAWING] Lobby lookup failed: %v", err)

		if errors.Is(err, lobby.ErrLobbyNotFound) {
			writeError(w, http.StatusNotFound, "Lobby not found")
		} else {
			writeError(w, http.StatusInternalServerError, "Could not retrieve lobby")
		}
		return
	}

	log.Printf(
		"[DRAWING] Lobby state=%s drawer=%v players=%d",
		currentLobby.State,
		currentLobby.Drawer,
		len(currentLobby.Players),
	)

	if !isLobbyMember(currentLobby, player) {
		log.Printf("[DRAWING] Player is not a lobby member")
		writeError(w, http.StatusForbidden, "Not a lobby member")
		return
	}

	if currentLobby.State != lobby.StateDrawing {
		log.Printf("[DRAWING] Lobby is not drawing")
		writeError(w, http.StatusConflict, "Game is not drawing")
		return
	}

	if currentLobby.Drawer == nil {
		log.Printf("[DRAWING] No drawer assigned")
		writeError(w, http.StatusConflict, "No drawer assigned")
		return
	}

	conn, err := drawingUpgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[DRAWING] Upgrade failed: %v", err)
		return
	}

	log.Printf("[DRAWING] WebSocket upgraded successfully: %s", code)

	client := h.DrawingManager.Register(
		code,
		conn,
		*currentLobby.Drawer,
	)

	go h.writePump(client)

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

func (h *DrawingHandler) readPump(
	code string,
	player lobby.Player,
	client *drawing.Client,
) {
	defer func() {
		log.Printf("[DRAWING] Disconnecting client from lobby %s", code)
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
			if websocket.IsUnexpectedCloseError(
				err,
				websocket.CloseGoingAway,
				websocket.CloseNormalClosure,
			) {
				log.Printf("[DRAWING] Unexpected read error: %v", err)
			} else {
				log.Printf("[DRAWING] Client disconnected: %v", err)
			}
			return
		}

		var message drawing.ClientMessage

		if err := json.Unmarshal(data, &message); err != nil {
			log.Printf("[DRAWING] Invalid JSON: %v | Data: %s", err, data)
			return
		}

		log.Printf("[DRAWING] Received message: %s", message.Type)

		currentLobby, err := h.LobbyManager.GetLobby(code)
		if err != nil {
			log.Printf("[DRAWING] Lobby lookup failed: %v", err)
			return
		}

		if !isLobbyMember(currentLobby, player) {
			log.Printf("[DRAWING] Player is not a lobby member")
			return
		}

		if currentLobby.State != lobby.StateDrawing {
			log.Printf("[DRAWING] Lobby is no longer drawing")
			return
		}

		if currentLobby.Drawer == nil ||
			*currentLobby.Drawer != playerKey(player) {
			log.Printf("[DRAWING] Player is not the current drawer")
			return
		}

		switch message.Type {
		case "snapshot":
			if err := h.DrawingManager.PublishSnapshot(
				code,
				client,
				message.Snapshot,
			); err != nil {
				log.Printf("[DRAWING] Snapshot publishing failed: %v", err)
				return
			}

		case "changes":
			if err := h.DrawingManager.PublishChanges(
				code,
				client,
				message,
			); err != nil {
				log.Printf("[DRAWING] Changes publishing failed: %v", err)
				return
			}

		case "reset":
			h.DrawingManager.ClearRoom(code)

		default:
			log.Printf("[DRAWING] Unknown message type: %s", message.Type)
			return
		}

		client.RefreshReadDeadline()
	}
}
