package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestMapPostgresError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want error
	}{
		{
			name: "no rows",
			err:  pgx.ErrNoRows,
			want: ErrClientNotFound,
		},
		{
			name: "unique violation",
			err:  &pgconn.PgError{Code: "23505", Message: "duplicate key value violates unique constraint"},
			want: ErrDuplicateClient,
		},
		{
			name: "foreign key violation",
			err:  &pgconn.PgError{Code: "23503", Message: "foreign key constraint violation"},
			want: ErrClientForeignKey,
		},
		{
			name: "invalid text data",
			err:  &pgconn.PgError{Code: "22021", Message: "invalid byte sequence for encoding UTF8: 0x00"},
			want: ErrClientInvalidData,
		},
		{
			name: "check violation",
			err:  &pgconn.PgError{Code: "23514", Message: "new row for relation \"clients\" violates check constraint"},
			want: ErrClientInvalidData,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mapPostgresError(fmt.Errorf("query failed: %w", tt.err))
			if !errors.Is(got, tt.want) {
				t.Fatalf("mapPostgresError() = %v, want error matching %v", got, tt.want)
			}
		})
	}
}

func TestMapPostgresErrorPreservesUnknownError(t *testing.T) {
	want := errors.New("connection reset")
	if got := mapPostgresError(want); !errors.Is(got, want) {
		t.Fatalf("mapPostgresError() = %v, want %v", got, want)
	}
}

func TestMapPostgresErrorNil(t *testing.T) {
	if got := mapPostgresError(nil); got != nil {
		t.Fatalf("mapPostgresError(nil) = %v, want nil", got)
	}
}

func TestIsRetryableTransactionError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "serialization failure", err: &pgconn.PgError{Code: "40001"}, want: true},
		{name: "deadlock detected", err: &pgconn.PgError{Code: "40P01"}, want: true},
		{name: "wrapped deadlock", err: fmt.Errorf("commit: %w", &pgconn.PgError{Code: "40P01"}), want: true},
		{name: "unique violation", err: &pgconn.PgError{Code: "23505"}, want: false},
		{name: "non-PostgreSQL error", err: errors.New("connection reset"), want: false},
		{name: "nil", err: nil, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isRetryableTransactionError(tt.err); got != tt.want {
				t.Errorf("isRetryableTransactionError() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRetryTransaction(t *testing.T) {
	retryable := &pgconn.PgError{Code: "40001", Message: "serialization failure"}

	t.Run("succeeds after retryable failures", func(t *testing.T) {
		attempts := 0
		err := retryTransaction(context.Background(), 3, 0, func() error {
			attempts++
			if attempts < 3 {
				return fmt.Errorf("attempt %d: %w", attempts, retryable)
			}
			return nil
		})

		if err != nil {
			t.Fatalf("retryTransaction() error = %v, want nil", err)
		}
		if attempts != 3 {
			t.Errorf("attempts = %d, want 3", attempts)
		}
	})

	t.Run("returns non-retryable errors immediately", func(t *testing.T) {
		want := errors.New("boom")
		attempts := 0
		err := retryTransaction(context.Background(), 3, 0, func() error {
			attempts++
			return want
		})

		if !errors.Is(err, want) {
			t.Fatalf("retryTransaction() error = %v, want %v", err, want)
		}
		if attempts != 1 {
			t.Errorf("attempts = %d, want 1", attempts)
		}
	})

	t.Run("stops after max attempts", func(t *testing.T) {
		attempts := 0
		err := retryTransaction(context.Background(), 3, 0, func() error {
			attempts++
			return retryable
		})

		if !errors.Is(err, retryable) {
			t.Fatalf("retryTransaction() error = %v, want %v", err, retryable)
		}
		if attempts != 3 {
			t.Errorf("attempts = %d, want 3", attempts)
		}
	})

	t.Run("stops waiting when context is canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		attempts := 0
		err := retryTransaction(ctx, 3, time.Hour, func() error {
			attempts++
			return retryable
		})

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("retryTransaction() error = %v, want context.Canceled", err)
		}
		if attempts != 1 {
			t.Errorf("attempts = %d, want 1", attempts)
		}
	})
}
