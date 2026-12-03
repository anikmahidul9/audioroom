package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

type ChatMessage struct {
	ID        uuid.UUID `json:"id"`
	EventID   uuid.UUID `json:"event_id"`
	UserID    uuid.UUID `json:"user_id"`
	Name      string    `json:"name"`
	Username  string    `json:"username"`
	AvatarURL string    `json:"avatar_url"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

type MessageStore struct {
	db *sql.DB
}

const messageColumns = `
	m.id, m.event_id, m.user_id, u.name, u.username,
	COALESCE(u.avatar_url, ''), m.body, m.created_at
`

func scanMessage(sc scanner) (*ChatMessage, error) {
	var message ChatMessage
	err := sc.Scan(
		&message.ID,
		&message.EventID,
		&message.UserID,
		&message.Name,
		&message.Username,
		&message.AvatarURL,
		&message.Body,
		&message.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &message, nil
}

func (s *MessageStore) Create(
	ctx context.Context,
	eventID, userID uuid.UUID,
	body string,
) (*ChatMessage, error) {
	const query = `
		WITH inserted AS (
			INSERT INTO event_messages (event_id, user_id, body)
			VALUES ($1, $2, $3)
			RETURNING id, event_id, user_id, body, created_at
		)
		SELECT ` + messageColumns + `
		FROM inserted m
		JOIN users u ON u.id = m.user_id
	`
	message, err := scanMessage(s.db.QueryRowContext(ctx, query, eventID, userID, body))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	return message, err
}

// List returns at most limit messages, oldest first. When before is set, only
// messages older than that message ID are returned (for scrollback).
func (s *MessageStore) List(
	ctx context.Context,
	eventID uuid.UUID,
	before *uuid.UUID,
	limit int,
) ([]*ChatMessage, error) {
	const query = `
		SELECT ` + messageColumns + `
		FROM event_messages m
		JOIN users u ON u.id = m.user_id
		WHERE m.event_id = $1
		  AND (
		    $2::uuid IS NULL OR
		    (m.created_at, m.id) < (
		      SELECT c.created_at, c.id FROM event_messages c WHERE c.id = $2::uuid
		    )
		  )
		ORDER BY m.created_at DESC, m.id DESC
		LIMIT $3
	`

	rows, err := s.db.QueryContext(ctx, query, eventID, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	messages := make([]*ChatMessage, 0, limit)
	for rows.Next() {
		message, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// The query fetches newest-first for an efficient index scan; return
	// chronological order so clients can simply append messages.
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
	return messages, nil
}
