package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/anikmahidul9/voiceroom/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9_]{3,30}$`)

const (
	maxNameLength = 100
	maxBioLength  = 280
	maxAvatarURL  = 2048
)

type userProfile struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Username  string    `json:"username"`
	Email     string    `json:"email,omitempty"`
	AvatarURL string    `json:"avatar_url"`
	Bio       string    `json:"bio"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func toProfile(user *store.User, includeEmail bool) userProfile {
	profile := userProfile{
		ID:        user.ID,
		Name:      user.Name,
		Username:  user.Username,
		AvatarURL: user.AvatarURL,
		Bio:       user.Bio,
		CreatedAt: user.CreatedAt,
		UpdatedAt: user.UpdatedAt,
	}
	if includeEmail {
		profile.Email = user.Email
	}
	return profile
}

func normalizeUsername(raw string) (string, error) {
	username := strings.ToLower(strings.TrimSpace(raw))
	username = strings.TrimPrefix(username, "@")
	if !usernamePattern.MatchString(username) {
		return "", fmt.Errorf("username must be 3-30 characters using lowercase letters, numbers, or underscores")
	}
	return username, nil
}

func sanitizeUsernameBase(raw string) string {
	base := strings.ToLower(strings.TrimSpace(raw))
	base = regexp.MustCompile(`[^a-z0-9_]+`).ReplaceAllString(base, "_")
	base = strings.Trim(base, "_")
	if len(base) > 20 {
		base = base[:20]
	}
	base = strings.Trim(base, "_")
	if len(base) < 3 {
		base += "user"
	}
	return base
}

// resolveUsername validates an explicit username or generates a unique one
// from the account's email/name when the user did not choose one.
func (app *application) resolveUsername(ctx context.Context, explicit, email, name string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		return normalizeUsername(explicit)
	}

	base := sanitizeUsernameBase(strings.SplitN(email, "@", 2)[0])
	if base == "user" {
		base = sanitizeUsernameBase(name)
	}

	for attempt := 0; attempt < 6; attempt++ {
		candidate := base
		if attempt > 0 {
			suffix := "_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:6]
			prefix := base
			if len(prefix)+len(suffix) > 30 {
				prefix = strings.Trim(prefix[:30-len(suffix)], "_")
			}
			candidate = prefix + suffix
		}

		_, err := app.store.Users.GetByUsername(ctx, candidate)
		if errors.Is(err, store.ErrUserNotFound) {
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
	}

	return "", fmt.Errorf("could not generate a unique username")
}

type avatarPreset struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	URL   string `json:"url"`
}

var avatarPresets = []avatarPreset{
	{ID: "aurora", Label: "Aurora", URL: "https://api.dicebear.com/9.x/adventurer/svg?seed=Aurora&backgroundColor=6366f1"},
	{ID: "bolt", Label: "Bolt", URL: "https://api.dicebear.com/9.x/bottts/svg?seed=Bolt&backgroundColor=0ea5e9"},
	{ID: "comet", Label: "Comet", URL: "https://api.dicebear.com/9.x/fun-emoji/svg?seed=Comet&backgroundColor=f59e0b"},
	{ID: "luna", Label: "Luna", URL: "https://api.dicebear.com/9.x/notionists/svg?seed=Luna&backgroundColor=8b5cf6"},
	{ID: "milo", Label: "Milo", URL: "https://api.dicebear.com/9.x/thumbs/svg?seed=Milo&backgroundColor=10b981"},
	{ID: "nova", Label: "Nova", URL: "https://api.dicebear.com/9.x/personas/svg?seed=Nova&backgroundColor=ec4899"},
	{ID: "sage", Label: "Sage", URL: "https://api.dicebear.com/9.x/lorelei/svg?seed=Sage&backgroundColor=14b8a6"},
	{ID: "tide", Label: "Tide", URL: "https://api.dicebear.com/9.x/micah/svg?seed=Tide&backgroundColor=64748b"},
}

func (app *application) listAvatarsHandler(w http.ResponseWriter, r *http.Request) {
	app.jsonResponse(w, http.StatusOK, avatarPresets)
}

func (app *application) meHandler(w http.ResponseWriter, r *http.Request) {
	userID, err := uuid.Parse(r.Context().Value("userID").(string))
	if err != nil {
		app.badRequestResponse(w, r, fmt.Errorf("invalid user id"))
		return
	}

	user, err := app.store.Users.GetByID(r.Context(), userID)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			app.notFoundResponse(w, r, err)
			return
		}
		app.internalServerErrorResponse(w, r, err)
		return
	}

	app.jsonResponse(w, http.StatusOK, toProfile(user, true))
}

func (app *application) updateProfileHandler(w http.ResponseWriter, r *http.Request) {
	userID, err := uuid.Parse(r.Context().Value("userID").(string))
	if err != nil {
		app.badRequestResponse(w, r, fmt.Errorf("invalid user id"))
		return
	}

	var input struct {
		Name      *string `json:"name"`
		Username  *string `json:"username"`
		AvatarURL *string `json:"avatar_url"`
		Bio       *string `json:"bio"`
	}
	if err := readJSON(w, r, &input); err != nil {
		app.badRequestResponse(w, r, err)
		return
	}

	var name, username, avatarURL, bio *string

	if input.Name != nil {
		value := strings.TrimSpace(*input.Name)
		if value == "" {
			app.badRequestResponse(w, r, fmt.Errorf("name cannot be empty"))
			return
		}
		if len(value) > maxNameLength {
			app.badRequestResponse(w, r, fmt.Errorf("name must be at most %d characters", maxNameLength))
			return
		}
		name = &value
	}

	if input.Username != nil {
		value, err := normalizeUsername(*input.Username)
		if err != nil {
			app.badRequestResponse(w, r, err)
			return
		}
		username = &value
	}

	if input.AvatarURL != nil {
		value := strings.TrimSpace(*input.AvatarURL)
		if value != "" {
			if len(value) > maxAvatarURL {
				app.badRequestResponse(w, r, fmt.Errorf("avatar URL is too long"))
				return
			}
			parsed, err := url.Parse(value)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
				app.badRequestResponse(w, r, fmt.Errorf("avatar must be a valid http(s) URL"))
				return
			}
		}
		avatarURL = &value
	}

	if input.Bio != nil {
		value := strings.TrimSpace(*input.Bio)
		if len(value) > maxBioLength {
			app.badRequestResponse(w, r, fmt.Errorf("bio must be at most %d characters", maxBioLength))
			return
		}
		bio = &value
	}

	user, err := app.store.Users.UpdateProfile(r.Context(), userID, name, username, avatarURL, bio)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrUsernameTaken):
			app.conflictResponse(w, r, fmt.Errorf("that username is already taken"))
		case errors.Is(err, store.ErrUserNotFound):
			app.notFoundResponse(w, r, err)
		default:
			app.internalServerErrorResponse(w, r, err)
		}
		return
	}

	app.jsonResponse(w, http.StatusOK, toProfile(user, true))
}

func (app *application) getUserProfileHandler(w http.ResponseWriter, r *http.Request) {
	username, err := normalizeUsername(chi.URLParam(r, "username"))
	if err != nil {
		app.badRequestResponse(w, r, err)
		return
	}

	user, err := app.store.Users.GetByUsername(r.Context(), username)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			app.notFoundResponse(w, r, err)
			return
		}
		app.internalServerErrorResponse(w, r, err)
		return
	}

	app.jsonResponse(w, http.StatusOK, toProfile(user, false))
}
