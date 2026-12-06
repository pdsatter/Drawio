package drawing

import (
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"

	"github.com/gorilla/websocket"
)

var (
	ErrInvalidSnapshot = errors.New("invalid drawing snapshot")
	ErrSnapshotMissing = errors.New("drawing snapshot has not been initialized")
	ErrInvalidChanges  = errors.New("invalid drawing changes")
)

type Client struct {
	conn *websocket.Conn
	send chan []byte
}

type Room struct {
	Clients   map[*Client]bool
	Snapshot  *Snapshot
	DrawerKey string
}

type Manager struct {
	mu    sync.RWMutex
	rooms map[string]*Room
}

func NewManager() *Manager {
	return &Manager{
		rooms: make(map[string]*Room),
	}
}

func normalizeCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

func (m *Manager) getOrCreateRoom(code string) *Room {
	code = normalizeCode(code)

	room := m.rooms[code]

	if room == nil {
		room = &Room{
			Clients: make(map[*Client]bool),
		}

		m.rooms[code] = room
	}

	return room
}

// Register adds a client to a drawing room.
// If a snapshot exists, it is sent immediately.
func (m *Manager) Register(code string, conn *websocket.Conn, drawerKey string) *Client {
	m.mu.Lock()
	defer m.mu.Unlock()

	room := m.getOrCreateRoom(code)

	if room.DrawerKey != "" && room.DrawerKey != drawerKey {
		room.Snapshot = nil

		data, _ := json.Marshal(ServerMessage{
			Type: "reset",
		})

		m.broadcastLocked(room, nil, data)
	}

	room.DrawerKey = drawerKey

	client := &Client{
		conn: conn,
		send: make(chan []byte, 64),
	}

	room.Clients[client] = true

	if room.Snapshot != nil {
		data, err := json.Marshal(ServerMessage{
			Type:     "snapshot",
			Snapshot: room.Snapshot,
		})

		if err == nil {
			client.send <- data
		}
	}

	return client
}

// Unregister removes a client from its drawing room.
func (m *Manager) Unregister(code string, client *Client) {
	m.mu.Lock()
	defer m.mu.Unlock()

	room := m.rooms[normalizeCode(code)]

	if room == nil {
		return
	}

	if _, exists := room.Clients[client]; !exists {
		return
	}

	delete(room.Clients, client)
	close(client.send)
	client.conn.Close()
}

// broadcastLocked sends a message to every client except the sender.
// The manager mutex must already be locked.
func (m *Manager) broadcastLocked(
	room *Room,
	sender *Client,
	data []byte,
) {
	for client := range room.Clients {
		if client == sender {
			continue
		}

		select {
		case client.send <- data:
		default:
			// Remove clients that cannot keep up with updates.
			delete(room.Clients, client)
			close(client.send)
		}
	}
}

// PublishSnapshot replaces the current drawing snapshot.
func (m *Manager) PublishSnapshot(
	code string,
	sender *Client,
	snapshot *Snapshot,
) error {
	if snapshot == nil || snapshot.Document.Store == nil ||
		len(snapshot.Document.Schema) == 0 ||
		!json.Valid(snapshot.Document.Schema) {
		println("Invalid snapshot received:", snapshot)
		return ErrInvalidSnapshot
	}
	// Logging Below
	println("Snapshot received:", snapshot)
	
	
	snapshotData, err := json.Marshal(ServerMessage{
		Type:     "snapshot",
		Snapshot: snapshot,
	})
	log.Printf("[DRAWING] Received snapshot: %s", string(snapshotData))

	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	room := m.getOrCreateRoom(code)

	room.Snapshot = snapshot

	m.broadcastLocked(room, sender, snapshotData)

	return nil
}

// PublishChanges applies a drawing diff to the server snapshot
// and broadcasts it to the other clients.
func (m *Manager) PublishChanges(
	code string,
	sender *Client,
	message ClientMessage,
) error {
	for _, record := range append(
		append([]json.RawMessage{}, message.Added...),
		message.Updated...,
	) {
		if !json.Valid(record) {
			return ErrInvalidChanges
		}

		var item struct {
			ID string `json:"id"`
		}

		if err := json.Unmarshal(record, &item); err != nil || item.ID == "" {
			return ErrInvalidChanges
		}
	}

	for _, id := range message.Removed {
		if strings.TrimSpace(id) == "" {
			return ErrInvalidChanges
		}
	}

	data, err := json.Marshal(ServerMessage{
		Type:    "changes",
		Added:   message.Added,
		Updated: message.Updated,
		Removed: message.Removed,
	})

	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	room := m.getOrCreateRoom(code)

	if room.Snapshot == nil {
		return ErrSnapshotMissing
	}

	// Update the server's stored document.
	for _, record := range message.Added {
		var item struct {
			ID string `json:"id"`
		}

		if err := json.Unmarshal(record, &item); err != nil {
			return ErrInvalidChanges
		}

		room.Snapshot.Document.Store[item.ID] = record
	}

	for _, record := range message.Updated {
		var item struct {
			ID string `json:"id"`
		}

		if err := json.Unmarshal(record, &item); err != nil {
			return ErrInvalidChanges
		}

		room.Snapshot.Document.Store[item.ID] = record
	}

	for _, id := range message.Removed {
		delete(room.Snapshot.Document.Store, id)
	}

	m.broadcastLocked(room, sender, data)

	return nil
}

// ClearRoom clears the drawing and informs connected clients.
// Call this when starting a new drawing turn.
func (m *Manager) ClearRoom(code string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	room := m.rooms[normalizeCode(code)]

	if room == nil {
		return
	}

	room.Snapshot = nil

	data, _ := json.Marshal(ServerMessage{
		Type: "reset",
	})

	m.broadcastLocked(room, nil, data)
}
