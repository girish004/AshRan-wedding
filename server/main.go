// Command invitation-server serves the invitation page and stores RSVPs and
// quiz answers in SQLite.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	addr := flag.String("addr", defaultAddr(), "listen address")
	site := flag.String("site", "..", "directory containing index.html and assets/")
	dbPath := flag.String("db", "data/invitation.db", "SQLite database file, used when DATABASE_URL is not set")
	flag.Parse()

	password := os.Getenv("ADMIN_PASSWORD")
	if password == "" {
		log.Fatal("ADMIN_PASSWORD must be set")
	}

	st, err := openDB(os.Getenv("DATABASE_URL"), *dbPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			log.Printf("close db: %v", err)
		}
	}()

	srv := &http.Server{
		Addr:              *addr,
		Handler:           newMux(st, *site, password),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("listening on %s (admin at /admin)", *addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}

// openDB uses Postgres when DATABASE_URL is set, so the data outlives the
// container (Cloud Run), and the SQLite file at sqlitePath otherwise.
func openDB(databaseURL, sqlitePath string) (*store, error) {
	if databaseURL != "" {
		log.Print("using Postgres from DATABASE_URL")
		return openPostgres(databaseURL)
	}
	if err := os.MkdirAll(filepath.Dir(sqlitePath), 0o700); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	log.Printf("using SQLite at %s", sqlitePath)
	return openSQLite(sqlitePath)
}

// defaultAddr listens on all interfaces, on $PORT when the host sets it
// (Render does) and on 8080 otherwise.
func defaultAddr() string {
	if port := os.Getenv("PORT"); port != "" {
		return ":" + port
	}
	return ":8080"
}

// newMux wires the routes. Only index.html and assets/ are served from site,
// so the server source and the database are never reachable over HTTP.
func newMux(st *store, site, adminPassword string) http.Handler {
	mux := http.NewServeMux()

	index := filepath.Join(site, "index.html")
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, index)
	})
	assets := http.FileServer(http.Dir(site))
	mux.HandleFunc("GET /assets/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r) // no directory listings
			return
		}
		assets.ServeHTTP(w, r)
	})

	a := &api{st: st}
	mux.HandleFunc("POST /api/rsvp", a.rsvp)
	mux.HandleFunc("POST /api/quiz", a.quiz)

	adm := &admin{st: st, password: adminPassword}
	mux.Handle("GET /admin", adm.auth(adm.page))
	mux.Handle("GET /admin/rsvps.csv", adm.auth(adm.rsvpCSV))
	mux.Handle("GET /admin/quiz.csv", adm.auth(adm.quizCSV))

	return mux
}
