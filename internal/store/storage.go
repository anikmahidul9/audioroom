package store

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
)

type Storage struct {
	Users interface {
		Create(ctx context.Context, user *User) error
		GetByEmail(ctx context.Context, email string) (*User, error)
		GetByID(ctx context.Context, id uuid.UUID) (*User, error)
		GetByUsername(ctx context.Context, username string) (*User, error)
		UpdateProfile(ctx context.Context, id uuid.UUID, name, username, avatarURL, bio *string) (*User, error)
	}
	Events interface {
		Create(ctx context.Context, e *Event) (*Event, error)
		GetByID(ctx context.Context, id uuid.UUID) (*Event, error)
		ListPublic(ctx context.Context, status string, limit, offset int) ([]*Event, error)
		UpdateStatus(ctx context.Context, id uuid.UUID, status string) error
		CheckEventAccess(ctx context.Context, eventID, userID uuid.UUID) (bool, error)
	}
	Members interface {
		Join(ctx context.Context, eventID, userID uuid.UUID, role string) error
		Leave(ctx context.Context, eventID, userID uuid.UUID) error
		UpdateRole(ctx context.Context, eventID, userID uuid.UUID, newRole string) error
		ListActive(ctx context.Context, eventID uuid.UUID) ([]*EventMember, error)
		GetMemberRole(ctx context.Context, eventID, userID uuid.UUID) (string, string, error)
		MuteAllSpeakers(ctx context.Context, eventID uuid.UUID) error
		UnmuteAllSpeakers(ctx context.Context, eventID uuid.UUID) error
	}
	Messages interface {
		Create(ctx context.Context, eventID, userID uuid.UUID, body string) (*ChatMessage, error)
		List(ctx context.Context, eventID uuid.UUID, before *uuid.UUID, limit int) ([]*ChatMessage, error)
	}
}

func NewPostgresStorage(db *sql.DB) Storage {
	return Storage{
		Users:    &UserStore{db},
		Events:   &EventStore{db},
		Members:  &EventMemberStore{db},
		Messages: &MessageStore{db},
	}
}
