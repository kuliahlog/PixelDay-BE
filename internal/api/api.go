package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type Server struct {
	users, sessions, entries *mongo.Collection
}

func New(db *mongo.Database) *Server {
	return &Server{db.Collection("users"), db.Collection("sessions"), db.Collection("journal_entries")}
}

// EnsureIndexes sends one idempotent createIndexes command per collection.
func (a *Server) EnsureIndexes(ctx context.Context) error {
	_, err := a.users.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "email", Value: 1}},
		Options: options.Index().SetUnique(true),
	})
	if err != nil {
		return err
	}
	_, err = a.sessions.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "access_hash", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "refresh_hash", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "refresh_until", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
	})
	if err != nil {
		return err
	}
	_, err = a.entries.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "user_id", Value: 1}, {Key: "entry_date", Value: 1}},
		Options: options.Index().SetUnique(true),
	})
	return err
}

func (a *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if a.users.Database().Client().Ping(r.Context(), nil) != nil {
			fail(w, 503)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /api/v1/auth/register", a.register)
	mux.HandleFunc("POST /api/v1/auth/login", a.login)
	mux.HandleFunc("POST /api/v1/auth/refresh", a.refresh)
	mux.HandleFunc("POST /api/v1/auth/logout", a.logout)
	for _, route := range []string{"GET /api/v1/journal-entries", "POST /api/v1/journal-entries", "PATCH /api/v1/journal-entries/{id}", "DELETE /api/v1/journal-entries/{id}"} {
		mux.HandleFunc(route, a.journal)
	}
	return mux
}

func readBody(w http.ResponseWriter, r *http.Request) []byte {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		return nil
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	if err != nil || !utf8.Valid(body) {
		return nil
	}
	return body
}

func reply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func fail(w http.ResponseWriter, status int) {
	code := map[int]string{400: "invalid_input", 401: "unauthorized", 404: "not_found", 409: "date_conflict", 412: "entry_changed", 503: "unavailable"}
	reply(w, status, map[string]string{"code": code[status]})
}

func dbFailure(w http.ResponseWriter, err error, missing int) {
	switch {
	case errors.Is(err, mongo.ErrNoDocuments):
		fail(w, missing)
	case mongo.IsDuplicateKeyError(err):
		fail(w, 409)
	default:
		fail(w, 503)
	}
}
