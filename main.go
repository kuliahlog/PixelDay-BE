package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"pixelday/backend/internal/api"

	"github.com/joho/godotenv"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	start := time.Now()
	seed := len(os.Args) == 2 && os.Args[1] == "seed"
	if len(os.Args) > 1 && !seed {
		return errors.New("gunakan pixelday [seed]")
	}
	envErr := godotenv.Load()
	if envErr != nil && !errors.Is(envErr, os.ErrNotExist) {
		return errors.New("gagal membaca .env. Periksa format dan izin file")
	}
	uri, db := os.Getenv("MONGODB_URI"), os.Getenv("MONGODB_DATABASE")
	if uri == "" || db == "" {
		return errors.New("MONGODB_URI dan MONGODB_DATABASE wajib diisi")
	}

	log.Print("Menghubungkan ke MongoDB dan memeriksa indeks...")
	client, err := mongo.Connect(options.Client().ApplyURI(uri).SetTimeout(10 * time.Second))
	if err != nil {
		return errors.New("konfigurasi MongoDB tidak valid")
	}
	defer client.Disconnect(context.Background())
	app := api.New(client.Database(db))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := app.EnsureIndexes(ctx); err != nil {
		return errors.New("koneksi atau pembuatan indeks MongoDB gagal")
	}
	if seed {
		if err := app.Seed(ctx, os.Getenv("DEMO_PASSWORD_A"), os.Getenv("DEMO_PASSWORD_B")); err != nil {
			return errors.New("seed gagal; periksa database dan dua sandi demo (12–72 byte berbeda)")
		}
		return nil
	}

	host, port := os.Getenv("HOST"), os.Getenv("PORT")
	if host == "" && envErr == nil {
		host = "127.0.0.1"
	}
	if port == "" {
		port = "8080"
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:      app.Handler(),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
	stop, unsubscribe := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer unsubscribe()
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	log.Printf("PixelDay siap di http://%s (startup %s)", listener.Addr(), time.Since(start).Round(time.Millisecond))
	select {
	case err := <-done:
		return err
	case <-stop.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}
