package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type link struct {
	ID        string    `json:"id"`
	Code      string    `json:"code"`
	TargetURL string    `json:"target_url"`
	Hits      int64     `json:"hits"`
	CreatedAt time.Time `json:"created_at"`
}

func main() {
	ctx := context.Background()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		log.Fatalf("connect db: %v", err)
	}
	defer pool.Close()

	if err := ensureLegacySchema(ctx, pool); err != nil {
		log.Fatalf("ensure schema: %v", err)
	}

	port := os.Getenv("HTTP_PORT")
	if port == "" {
		port = "8080"
	}

	mux := newLegacyMux(pool)
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("serve: %v", err)
	}
}

func ensureLegacySchema(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS links (
		id UUID PRIMARY KEY,
		code TEXT NOT NULL UNIQUE,
		target_url TEXT NOT NULL,
		hits BIGINT NOT NULL DEFAULT 0,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`)
	if err != nil {
		return fmt.Errorf("create links table: %w", err)
	}
	return nil
}

func newLegacyMux(pool *pgxpool.Pool) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /v1/links", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Code      string `json:"code"`
			TargetURL string `json:"target_url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if err := validateLinkInput(req.Code, req.TargetURL); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		l := link{
			ID:        uuid.NewString(),
			Code:      strings.TrimSpace(req.Code),
			TargetURL: strings.TrimSpace(req.TargetURL),
			CreatedAt: time.Now().UTC(),
		}
		_, err := pool.Exec(r.Context(),
			`INSERT INTO links (id, code, target_url, hits, created_at) VALUES ($1, $2, $3, 0, $4)`,
			l.ID, l.Code, l.TargetURL, l.CreatedAt,
		)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				http.Error(w, "duplicate code", http.StatusConflict)
				return
			}
			http.Error(w, fmt.Sprintf("insert failed: %v", err), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusCreated, l)
	})
	mux.HandleFunc("GET /v1/links/{code}", func(w http.ResponseWriter, r *http.Request) {
		var l link
		err := pool.QueryRow(r.Context(),
			`SELECT id::text, code, target_url, hits, created_at FROM links WHERE code = $1`,
			r.PathValue("code"),
		).Scan(&l.ID, &l.Code, &l.TargetURL, &l.Hits, &l.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, fmt.Sprintf("query failed: %v", err), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, l)
	})
	mux.HandleFunc("DELETE /v1/links/{code}", func(w http.ResponseWriter, r *http.Request) {
		tag, err := pool.Exec(r.Context(), `DELETE FROM links WHERE code = $1`, r.PathValue("code"))
		if err != nil {
			http.Error(w, fmt.Sprintf("delete failed: %v", err), http.StatusInternalServerError)
			return
		}
		if tag.RowsAffected() == 0 {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /r/{code}", func(w http.ResponseWriter, r *http.Request) {
		var target string
		err := pool.QueryRow(r.Context(),
			`UPDATE links SET hits = hits + 1 WHERE code = $1 RETURNING target_url`,
			r.PathValue("code"),
		).Scan(&target)
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, fmt.Sprintf("redirect failed: %v", err), http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, target, http.StatusFound)
	})
	return mux
}
