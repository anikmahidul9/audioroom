package main

import (
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

type chatEnvelope struct {
	Type    string `json:"type"`
	Data    any    `json:"data,omitempty"`
	Message string `json:"message,omitempty"`
}

type chatClient struct {
	conn    *websocket.Conn
	eventID uuid.UUID
	userID  uuid.UUID
	send    chan []byte
	done    chan struct{}
	hub     *chatHub
}

func (c *chatClient) writePump() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case payload := <-c.send:
			if err := c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, payload); err != nil {
				return
			}
		case <-ticker.C:
			if err := c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case <-c.done:
			return
		}
	}
}

type chatHub struct {
	mu    sync.RWMutex
	rooms map[uuid.UUID]map[*chatClient]struct{}
}

func newChatHub() *chatHub {
	return &chatHub{rooms: make(map[uuid.UUID]map[*chatClient]struct{})}
}

func (h *chatHub) join(c *chatClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rooms[c.eventID] == nil {
		h.rooms[c.eventID] = make(map[*chatClient]struct{})
	}
	h.rooms[c.eventID][c] = struct{}{}
}

func (h *chatHub) leave(c *chatClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	clients := h.rooms[c.eventID]
	if clients == nil {
		return
	}
	delete(clients, c)
	if len(clients) == 0 {
		delete(h.rooms, c.eventID)
	}
	select {
	case <-c.done:
	default:
		close(c.done)
	}
}

func (h *chatHub) broadcast(eventID uuid.UUID, payload []byte) {
	h.mu.RLock()
	clients := make([]*chatClient, 0, len(h.rooms[eventID]))
	for client := range h.rooms[eventID] {
		clients = append(clients, client)
	}
	h.mu.RUnlock()

	for _, client := range clients {
		select {
		case client.send <- payload:
		default:
			// A slow client shouldn't stall the room; drop its connection.
			client.conn.Close()
		}
	}
}

var chatUpgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true // non-browser clients
		}
		parsed, err := url.Parse(origin)
		if err != nil {
			return false
		}
		host := parsed.Hostname()
		return host == "localhost" || host == "127.0.0.1"
	},
}
