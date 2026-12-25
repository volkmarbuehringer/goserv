package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrClientNotFound    = errors.New("client not found")
	ErrDuplicateClient   = errors.New("client already exists")
	ErrClientForeignKey  = errors.New("client foreign key violation")
	ErrClientInvalidData = errors.New("client data is invalid")
)

type clientRepository struct {
	pool *pgxpool.Pool
}

var _ clientStore = (*clientRepository)(nil)

func newClientRepository(pool *pgxpool.Pool) *clientRepository {
	return &clientRepository{pool: pool}
}

func (r *clientRepository) Ping(ctx context.Context) error {
	return r.pool.Ping(ctx)
}

func (r *clientRepository) List(ctx context.Context, params clientListParams) ([]Client, int64, error) {
	countSQL, listSQL, countArgs, listArgs := buildClientListQueries(params)

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("begin list clients transaction: %w", mapPostgresError(err))
	}
	defer tx.Rollback(ctx)

	var total int64
	if err := tx.QueryRow(ctx, countSQL, countArgs...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count clients: %w", mapPostgresError(err))
	}

	rows, err := tx.Query(ctx, listSQL, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("query clients: %w", mapPostgresError(err))
	}
	defer rows.Close()

	clients := make([]Client, 0)
	for rows.Next() {
		client, err := scanClient(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan client: %w", mapPostgresError(err))
		}
		clients = append(clients, client)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate clients: %w", mapPostgresError(err))
	}
	rows.Close()

	if err := tx.Commit(ctx); err != nil {
		return nil, 0, fmt.Errorf("commit list clients: %w", mapPostgresError(err))
	}

	return clients, total, nil
}

func (r *clientRepository) Get(ctx context.Context, id int32) (Client, error) {
	client, err := scanClient(r.pool.QueryRow(ctx, `
SELECT id, name, email, role, status, registered
FROM clients
WHERE id = $1
`, id))
	if err != nil {
		return Client{}, fmt.Errorf("get client: %w", mapPostgresError(err))
	}
	return client, nil
}

func (r *clientRepository) Create(ctx context.Context, input clientInput) (Client, error) {
	client, err := scanClient(r.pool.QueryRow(ctx, `
INSERT INTO clients (name, email, role, status, registered)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, name, email, role, status, registered
`, input.Name, input.Email, input.Role, input.Status, input.Registered))
	if err != nil {
		return Client{}, fmt.Errorf("create client: %w", mapPostgresError(err))
	}
	return client, nil
}

const (
	bulkUpsertMaxAttempts = 3
	bulkUpsertRetryDelay  = 50 * time.Millisecond
)

func (r *clientRepository) UpsertMany(ctx context.Context, inputs []clientInput) ([]Client, error) {
	var clients []Client
	err := retryTransaction(ctx, bulkUpsertMaxAttempts, bulkUpsertRetryDelay, func() error {
		var err error
		clients, err = r.upsertMany(ctx, inputs)
		return err
	})
	if err != nil {
		return nil, err
	}
	return clients, nil
}

func (r *clientRepository) upsertMany(ctx context.Context, inputs []clientInput) ([]Client, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin bulk upsert: %w", err)
	}
	defer tx.Rollback(ctx)

	const query = `
		INSERT INTO clients (name, email, role, status, registered)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (email) DO UPDATE
		SET name = EXCLUDED.name,
			role = EXCLUDED.role,
			status = EXCLUDED.status,
			registered = EXCLUDED.registered
		RETURNING id, name, email, role, status, registered
	`

	batch := &pgx.Batch{}
	for _, input := range inputs {
		batch.Queue(
			query,
			input.Name,
			input.Email,
			input.Role,
			input.Status,
			input.Registered,
		)
	}

	results := tx.SendBatch(ctx, batch)
	defer results.Close()

	clients := make([]Client, 0, len(inputs))
	for i := range inputs {
		client, err := scanClient(results.QueryRow())
		if err != nil {
			return nil, fmt.Errorf("upsert client %d: %w", i, mapPostgresError(err))
		}
		clients = append(clients, client)
	}

	if err := results.Close(); err != nil {
		return nil, fmt.Errorf("close bulk upsert batch: %w", mapPostgresError(err))
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit bulk upsert: %w", err)
	}

	return clients, nil
}

func retryTransaction(
	ctx context.Context,
	maxAttempts int,
	baseDelay time.Duration,
	operation func() error,
) error {
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err = operation()
		if err == nil {
			return nil
		}
		if attempt == maxAttempts || !isRetryableTransactionError(err) {
			return err
		}
		if waitErr := waitForRetry(ctx, baseDelay<<(attempt-1)); waitErr != nil {
			return fmt.Errorf("retry transaction after %v: %w", err, waitErr)
		}
	}
	return err
}

func waitForRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func isRetryableTransactionError(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}

	switch pgErr.Code {
	case "40001", "40P01": // serialization_failure, deadlock_detected
		return true
	default:
		return false
	}
}

func (r *clientRepository) Update(ctx context.Context, id int32, input clientInput) (Client, error) {
	client, err := scanClient(r.pool.QueryRow(ctx, `
UPDATE clients
SET name = $1, email = $2, role = $3, status = $4, registered = $5
WHERE id = $6
RETURNING id, name, email, role, status, registered
`, input.Name, input.Email, input.Role, input.Status, input.Registered, id))
	if err != nil {
		return Client{}, fmt.Errorf("update client: %w", mapPostgresError(err))
	}
	return client, nil
}

func (r *clientRepository) Delete(ctx context.Context, id int32) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM clients WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete client: %w", mapPostgresError(err))
	}
	if tag.RowsAffected() == 0 {
		return ErrClientNotFound
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanClient(row rowScanner) (Client, error) {
	var client Client
	err := row.Scan(
		&client.ID,
		&client.Name,
		&client.Email,
		&client.Role,
		&client.Status,
		&client.Registered,
	)
	return client, err
}

func mapPostgresError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrClientNotFound
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch {
		case pgErr.Code == "23505": // unique_violation
			return ErrDuplicateClient
		case pgErr.Code == "23503": // foreign_key_violation
			return ErrClientForeignKey
		case pgErr.Code == "23514": // check_violation
			return ErrClientInvalidData
		case strings.HasPrefix(pgErr.Code, "22"): // data_exception
			return ErrClientInvalidData
		}
	}

	return err
}
