package main

import (
	"log"
	"net/http"
	"time"

	"github.com/anikmahidul9/voiceroom/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors" // <-- ১. CORS প্যাকেজ ইমপোর্ট করুন
)

type application struct {
	config config
	store  store.Storage
	chat   *chatHub
}

type dbConfig struct {
	addr         string
	maxOpenConns int
	maxIdleConns int
	maxIdleTime  string
}

type config struct {
	addr string
	db   dbConfig
	env  string
}

func (app *application) mount() *chi.Mux {
	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(time.Second * 60))

	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"http://localhost:3000", "http://127.0.0.1:3000"},
		AllowedMethods:   []string{"Accept", "GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token"},
		ExposedHeaders:   []string{"Link"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	r.Route("/v1", func(r chi.Router) {

		r.Get("/health", app.healthCheckHandler)
		r.Get("/avatars", app.listAvatarsHandler)
		// Browser WebSockets cannot set headers, so this route validates the
		// JWT from the query string inside the handler instead of the group.
		r.Get("/events/{id}/messages/ws", app.eventChatWSHandler)
		r.Post("/auth/register", app.registerHandler)
		r.Post("/auth/login", app.loginHandler)
		r.Group(func(r chi.Router) {
			r.Use(app.authMiddleware)

			r.Get("/me", app.meHandler)
			r.Patch("/me", app.updateProfileHandler)
			r.Get("/users/{username}", app.getUserProfileHandler)

			r.Route("/events", func(r chi.Router) {
				r.Post("/", app.createEventHandler)
				r.Get("/", app.feedEventHandler)

				r.Route("/{id}", func(r chi.Router) {
					r.Get("/", app.getEventHandler)
					r.Post("/start", app.startEventHandler)
					r.Post("/end", app.endEventHandler)

					r.Post("/join", app.joinRoomHandler)
					r.Post("/leave", app.leaveEventHandler)
					r.Get("/members", app.listMembersHandler)
					r.Patch("/members/{userID}/role", app.updateMemberRoleHandler)

					r.Get("/messages", app.eventChatMessagesHandler)
					r.Post("/messages", app.sendChatMessageHandler)

					r.Post("/mute-all", app.muteAllSpeakersHandler)
					r.Post("/unmute-all", app.unmuteAllSpeakersHandler)
					r.Post("/members/{userID}/mute", app.forceMuteHandler)
					r.Post("/members/{userID}/kick", app.kickParticipantHandler)
				})
			})
		})
	})

	return r
}

func (app *application) run(mux *chi.Mux) error {
	srv := &http.Server{
		Addr:         app.config.addr,
		Handler:      mux,
		WriteTimeout: time.Second * 30,
		ReadTimeout:  time.Second * 30,
		IdleTimeout:  time.Second * 60,
	}

	log.Printf("Server is starting at %s", app.config.addr)

	return srv.ListenAndServe()
}
