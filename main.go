package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type api struct {
	users, sessions, entries *mongo.Collection
}

func newAPI(db *mongo.Database) *api {
	return &api{db.Collection("users"), db.Collection("sessions"), db.Collection("journal_entries")}
}

func (a *api) indexes(ctx context.Context) error {
	for _, index := range []struct {
		c    *mongo.Collection
		keys bson.D
		opts *options.IndexOptionsBuilder
	}{
		{a.users, bson.D{{Key: "email", Value: 1}}, options.Index().SetUnique(true)},
		{a.sessions, bson.D{{Key: "access_hash", Value: 1}}, options.Index().SetUnique(true)},
		{a.sessions, bson.D{{Key: "refresh_hash", Value: 1}}, options.Index().SetUnique(true)},
		{a.sessions, bson.D{{Key: "refresh_until", Value: 1}}, options.Index().SetExpireAfterSeconds(0)},
		{a.entries, bson.D{{Key: "user_id", Value: 1}, {Key: "entry_date", Value: 1}}, options.Index().SetUnique(true)},
	} {
		if _, err := index.c.Indexes().CreateOne(ctx, mongo.IndexModel{Keys: index.keys, Options: index.opts}); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	uri, db := os.Getenv("MONGODB_URI"), os.Getenv("MONGODB_DATABASE")
	if uri == "" || db == "" {
		log.Fatal("MONGODB_URI dan MONGODB_DATABASE wajib diisi")
	}
	client, err := mongo.Connect(options.Client().ApplyURI(uri).SetTimeout(10 * time.Second))
	if err != nil {
		log.Fatal("Konfigurasi MongoDB tidak valid")
	}
	defer client.Disconnect(context.Background())
	a := newAPI(client.Database(db))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := a.indexes(ctx); err != nil {
		log.Fatal("Koneksi atau pembuatan indeks MongoDB gagal")
	}
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "seed" {
			log.Fatal("Gunakan pixelday [seed]")
		}
		if err := a.seed(ctx, os.Getenv("DEMO_PASSWORD_A"), os.Getenv("DEMO_PASSWORD_B")); err != nil {
			log.Fatal("Seed gagal; periksa database dan dua sandi demo (12–72 byte berbeda)")
		}
		return
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	server := http.Server{Addr: os.Getenv("HOST") + ":" + port, Handler: a.routes(), ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	log.Fatal(server.ListenAndServe())
}

func (a *api) routes() http.Handler {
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
