package store

import (
	"context"
	"os"
)

// placeholder for pgx pool; wired in next iteration
type Store struct {
	DSN string
}

func NewFromEnv() *Store {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://hisab:hisab@localhost:5432/hisab?sslmode=disable"
	}
	return &Store{DSN: dsn}
}

func (s *Store) Ping(_ context.Context) error {
	// TODO: pgxpool connect + ping
	return nil
}
