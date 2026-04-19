package api

import (
	"context"
	"database/sql"
	"time"
)

// withTimeoutSafe returns a context not tied to an HTTP request — used for
// background-spawned work (e.g. /sync/trigger) that should outlive the client
// connection.
func withTimeoutSafe(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

func nullable(n sql.NullInt64) any {
	if !n.Valid {
		return nil
	}
	return n.Int64
}

func nullableString(n sql.NullString) any {
	if !n.Valid {
		return nil
	}
	return n.String
}
