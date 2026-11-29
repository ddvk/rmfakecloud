package screenshare

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
)

type RoomManager struct {
	mu    sync.RWMutex
	rooms map[string]*Room
}

type Room struct {
	RoomID       string
	CreatedAt    time.Time
	lastActivity time.Time
	participants map[string]*RoomClient
	ownerUserID  string
	messages     []Message
	notify       chan struct{}
}

type RoomClient struct {
	ClientID string `json:"clientId"`
	UserID   string `json:"userId"`
	IsOwner  bool   `json:"isOwner"`
}

type Message struct {
	Type           string          `json:"type"`
	SenderClientID string          `json:"clientId,omitempty"`
	TargetClientID string          `json:"targetClientId,omitempty"`
	Payload        json.RawMessage `json:"payload"`
}

const roomTimeout = 60 * time.Second

func NewRoomManager() *RoomManager {
	rm := &RoomManager{
		rooms: make(map[string]*Room),
	}
	go rm.expireLoop()
	return rm
}

func (rm *RoomManager) expireLoop() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		rm.mu.Lock()
		now := time.Now().UTC()
		for id, room := range rm.rooms {
			if now.Sub(room.lastActivity) > roomTimeout {
				delete(rm.rooms, id)
				log.Infof("Screenshare: expired room=%s (no keepalive for %s)", id, roomTimeout)
			}
		}
		rm.mu.Unlock()
	}
}

// RestoreRoom re-creates a room the server no longer knows (rooms live in memory, so a restart drops them while
// the device keeps sending keepalives for its room). Returns false when the room already exists.
func (rm *RoomManager) RestoreRoom(roomID, userID, deviceID string) bool {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if _, exists := rm.rooms[roomID]; exists {
		return false
	}
	now := time.Now().UTC()
	rm.rooms[roomID] = &Room{
		RoomID:       roomID,
		CreatedAt:    now,
		lastActivity: now,
		participants: map[string]*RoomClient{deviceID: {ClientID: deviceID, UserID: userID, IsOwner: true}},
		ownerUserID:  userID,
		notify:       make(chan struct{}, 1),
	}
	log.Infof("Screenshare: restored room=%s user=%s device=%s (keepalive for an unknown room)", roomID, userID, deviceID)
	return true
}

func (rm *RoomManager) Keepalive(roomID string) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if room, exists := rm.rooms[roomID]; exists {
		room.lastActivity = time.Now().UTC()
	}
}

func (rm *RoomManager) CreateRoom(userID, deviceID string) *Room {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	roomID := uuid.New().String()
	now := time.Now().UTC()
	room := &Room{
		RoomID:       roomID,
		CreatedAt:    now,
		lastActivity: now,
		participants: make(map[string]*RoomClient),
		ownerUserID:  userID,
		notify:       make(chan struct{}, 1),
	}
	room.participants[deviceID] = &RoomClient{
		ClientID: deviceID,
		UserID:   userID,
		IsOwner:  true,
	}
	rm.rooms[roomID] = room
	log.Infof("Screenshare: created room=%s user=%s device=%s", roomID, userID, deviceID)
	return room
}

func (rm *RoomManager) GetRoom(roomID string) *Room {
	rm.mu.RLock()
	defer rm.mu.RUnlock()
	return rm.rooms[roomID]
}

func (rm *RoomManager) GetClients(roomID string) []RoomClient {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	room, exists := rm.rooms[roomID]
	if !exists {
		return nil
	}
	clients := make([]RoomClient, 0, len(room.participants))
	for _, c := range room.participants {
		clients = append(clients, *c)
	}
	return clients
}

func (rm *RoomManager) AddBroadcast(roomID, senderClientID string, payload json.RawMessage) {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	room, exists := rm.rooms[roomID]
	if !exists {
		return
	}
	// New broadcast clears old messages to prevent stale signaling on reconnect
	room.messages = nil
	room.messages = append(room.messages, Message{
		Type:           "broadcast",
		SenderClientID: senderClientID,
		Payload:        payload,
	})
	log.Debugf("Screenshare: broadcast in room=%s from=%s", roomID, senderClientID)
}

func (rm *RoomManager) AddDirect(roomID, senderClientID, targetClientID string, payload json.RawMessage) {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	room, exists := rm.rooms[roomID]
	if !exists {
		return
	}
	room.messages = append(room.messages, Message{
		Type:           "direct",
		SenderClientID: senderClientID,
		TargetClientID: targetClientID,
		Payload:        payload,
	})
	select {
	case room.notify <- struct{}{}:
	default:
	}
	log.Debugf("Screenshare: direct in room=%s from=%s to=%s", roomID, senderClientID, targetClientID)
}

func (rm *RoomManager) WaitForMessages(roomID string, after int, timeout time.Duration) []Message {
	rm.mu.RLock()
	room, exists := rm.rooms[roomID]
	rm.mu.RUnlock()
	if !exists {
		return nil
	}

	deadline := time.After(timeout)
	for {
		msgs := rm.GetMessages(roomID, after)
		if len(msgs) > 0 {
			// Wait briefly for additional messages (ICE candidates follow the offer)
			time.Sleep(200 * time.Millisecond)
			return rm.GetMessages(roomID, after)
		}
		select {
		case <-room.notify:
		case <-deadline:
			return nil
		}
	}
}

// WaitForOffer waits until the device has sent its WebRTC offer (the first message is not always the offer),
// then until its ICE candidates stop arriving, so the web viewer gets the offer and the candidates in one reply
func (rm *RoomManager) WaitForOffer(ctx context.Context, roomID string, after int, timeout time.Duration) []Message {
	rm.mu.RLock()
	room, exists := rm.rooms[roomID]
	rm.mu.RUnlock()
	if !exists {
		return nil
	}

	deadline := time.After(timeout)
	// room.notify is one token shared by every waiter, so also re-poll: a wake-up taken by another waiter is not lost
	for !hasOffer(rm.GetMessages(roomID, after)) {
		select {
		case <-room.notify:
		case <-time.After(250 * time.Millisecond):
		case <-ctx.Done():
			return nil
		case <-deadline:
			return nil
		}
	}
	// settle: return once no new message came for 300 ms, at most 3 s after the offer
	settle := time.After(3 * time.Second)
	for {
		select {
		case <-room.notify:
		case <-time.After(300 * time.Millisecond):
			return rm.GetMessages(roomID, after)
		case <-settle:
			return rm.GetMessages(roomID, after)
		case <-ctx.Done():
			return nil
		}
	}
}

func hasOffer(msgs []Message) bool {
	for _, m := range msgs {
		var p struct {
			Type    string          `json:"type"`
			Payload json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(m.Payload, &p) != nil {
			continue
		}
		if p.Type == "webtrc" && len(p.Payload) > 0 {
			var inner struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(p.Payload, &inner) == nil {
				p.Type = inner.Type
			}
		}
		if p.Type == "offer" {
			return true
		}
	}
	return false
}

func (rm *RoomManager) GetMessages(roomID string, after int) []Message {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	room, exists := rm.rooms[roomID]
	if !exists {
		return nil
	}
	if after >= len(room.messages) {
		return nil
	}
	msgs := make([]Message, len(room.messages)-after)
	copy(msgs, room.messages[after:])
	return msgs
}

func (rm *RoomManager) AddParticipant(roomID, clientID, userID string) {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	room, exists := rm.rooms[roomID]
	if !exists {
		return
	}
	room.participants[clientID] = &RoomClient{
		ClientID: clientID,
		UserID:   userID,
		IsOwner:  false,
	}
	log.Debugf("Screenshare: added participant to room=%s client=%s user=%s total=%d",
		roomID, clientID, userID, len(room.participants))
}

func (rm *RoomManager) RemoveParticipant(clientID string) {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	for roomID, room := range rm.rooms {
		if _, exists := room.participants[clientID]; exists {
			delete(room.participants, clientID)
			log.Debugf("Screenshare: removed participant from room=%s client=%s remaining=%d",
				roomID, clientID, len(room.participants))

			if len(room.participants) == 0 {
				delete(rm.rooms, roomID)
				log.Infof("Screenshare: removed empty room=%s", roomID)
			}
			return
		}
	}
}

func (rm *RoomManager) DeleteAllForUser(userID string) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	for id, room := range rm.rooms {
		if room.ownerUserID == userID {
			delete(rm.rooms, id)
			log.Infof("Screenshare: deleted room=%s for user=%s", id, userID)
		}
	}
}

func (rm *RoomManager) DeleteRoom(roomID string) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	delete(rm.rooms, roomID)
	log.Infof("Screenshare: deleted room=%s", roomID)
}

func (rm *RoomManager) FindActiveRoom(userID string) string {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	var newest *Room
	for _, room := range rm.rooms {
		if room.ownerUserID == userID {
			if newest == nil || room.CreatedAt.After(newest.CreatedAt) {
				newest = room
			}
		}
	}
	if newest != nil {
		return newest.RoomID
	}
	return ""
}

func (rm *RoomManager) RoomExists(roomID string) bool {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	_, exists := rm.rooms[roomID]
	return exists
}
