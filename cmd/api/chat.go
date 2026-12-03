package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

const (
	maxChatMessageLength = 1000
	chatHistoryLimit     = 50
)

func validateChatBody(raw string) (string, error) {
	body := strings.TrimSpace(raw)
	if body == "" {
		return "", fmt.Errorf("message cannot be empty")
	}
	if len([]rune(body)) > maxChatMessageLength {
		return "", fmt.Errorf("message must be at most %d characters", maxChatMessageLength)
	}
	return body, nil
}

func (app *application) requireActiveMember(ctx context.Context, eventID, userID uuid.UUID) (string, error) {
	role, _, err := app.store.Members.GetMemberRole(ctx, eventID, userID)
	return role, err
}

func (app *application) eventChatMessagesHandler(w http.ResponseWriter, r *http.Request) {
	userID, err := uuid.Parse(r.Context().Value("userID").(string))
	if err != nil {
		app.badRequestResponse(w, r, fmt.Errorf("invalid user id"))
		return
	}

	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		app.badRequestResponse(w, r, fmt.Errorf("invalid event id"))
		return
	}

	if _, err := app.requireActiveMember(r.Context(), eventID, userID); err != nil {
		app.forbiddenResponse(w, r)
		return
	}

	var beforeID *uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("before")); raw != "" {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			app.badRequestResponse(w, r, fmt.Errorf("before must be a valid message id"))
			return
		}
		beforeID = &parsed
	}

	limit := chatHistoryLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > chatHistoryLimit {
			app.badRequestResponse(w, r, fmt.Errorf("limit must be between 1 and %d", chatHistoryLimit))
			return
		}
		limit = parsed
	}

	messages, err := app.store.Messages.List(r.Context(), eventID, beforeID, limit)
	if err != nil {
		app.internalServerErrorResponse(w, r, err)
		return
	}

	app.jsonResponse(w, http.StatusOK, messages)
}

func (app *application) sendChatMessageHandler(w http.ResponseWriter, r *http.Request) {
	userID, err := uuid.Parse(r.Context().Value("userID").(string))
	if err != nil {
		app.badRequestResponse(w, r, fmt.Errorf("invalid user id"))
		return
	}

	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		app.badRequestResponse(w, r, fmt.Errorf("invalid event id"))
		return
	}

	if _, err := app.requireActiveMember(r.Context(), eventID, userID); err != nil {
		app.forbiddenResponse(w, r)
		return
	}

	var input struct {
		Body string `json:"body"`
	}
	if err := readJSON(w, r, &input); err != nil {
		app.badRequestResponse(w, r, err)
		return
	}

	body, err := validateChatBody(input.Body)
	if err != nil {
		app.badRequestResponse(w, r, err)
		return
	}

	message, err := app.store.Messages.Create(r.Context(), eventID, userID, body)
	if err != nil {
		app.internalServerErrorResponse(w, r, err)
		return
	}

	if payload, err := json.Marshal(chatEnvelope{Type: "message", Data: message}); err == nil {
		app.chat.broadcast(eventID, payload)
	}

	app.jsonResponse(w, http.StatusCreated, message)
}

func (app *application) eventChatWSHandler(w http.ResponseWriter, r *http.Request) {
	tokenStr := strings.TrimSpace(r.URL.Query().Get("token"))
	if tokenStr == "" {
		if authHeader := r.Header.Get("Authorization"); strings.HasPrefix(authHeader, "Bearer ") {
			tokenStr = strings.TrimSpace(authHeader[7:])
		}
	}
	if tokenStr == "" {
		http.Error(w, "missing token", http.StatusUnauthorized)
		return
	}

	userIDStr, err := userIDFromToken(tokenStr)
	if err != nil {
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}

	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid event id", http.StatusBadRequest)
		return
	}

	if _, err := app.requireActiveMember(r.Context(), eventID, userID); err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	conn, err := chatUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	client := &chatClient{
		conn:    conn,
		eventID: eventID,
		userID:  userID,
		send:    make(chan []byte, 32),
		done:    make(chan struct{}),
		hub:     app.chat,
	}
	app.chat.join(client)

	go client.writePump()
	app.readChatMessages(client)
}

func (app *application) readChatMessages(c *chatClient) {
	defer func() {
		app.chat.leave(c)
		_ = c.conn.Close()
	}()
	c.conn.SetReadLimit(4096)

	for {
		_, raw, err := c.conn.ReadMessage()
		if err != nil {
			return
		}

		var input struct {
			Type string `json:"type"`
			Body string `json:"body"`
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			app.sendChatError(c, "Invalid message format.")
			continue
		}

		switch input.Type {
		case "message":
			if _, err := app.requireActiveMember(context.Background(), c.eventID, c.userID); err != nil {
				app.sendChatError(c, "You are no longer a member of this room.")
				continue
			}
			body, err := validateChatBody(input.Body)
			if err != nil {
				app.sendChatError(c, err.Error())
				continue
			}
			message, err := app.store.Messages.Create(context.Background(), c.eventID, c.userID, body)
			if err != nil {
				app.sendChatError(c, "Could not send your message.")
				continue
			}
			if payload, err := json.Marshal(chatEnvelope{Type: "message", Data: message}); err == nil {
				app.chat.broadcast(c.eventID, payload)
			}
		case "ping":
			// Keep-alive; nothing to do.
		default:
			app.sendChatError(c, "Unknown message type.")
		}
	}
}

func (app *application) sendChatError(c *chatClient, message string) {
	payload, err := json.Marshal(chatEnvelope{Type: "error", Message: message})
	if err != nil {
		return
	}
	select {
	case c.send <- payload:
	default:
	}
}
