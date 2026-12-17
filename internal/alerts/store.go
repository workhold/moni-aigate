// Package alerts observes durable business facts and maintains in-app alert
// history. It has no provider, network, mail or financial write dependencies.
package alerts

import (
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	pool            *pgxpool.Pool
	options         RuntimeOptions
	instanceID      string
	instanceStarted time.Time
}

func NewStore(pool *pgxpool.Pool, options RuntimeOptions) (*Store, error) {
	if pool == nil {
		return nil, fail("alert_unavailable")
	}
	return &Store{pool: pool, options: options, instanceID: uuid.NewString(), instanceStarted: time.Now().UTC()}, nil
}
