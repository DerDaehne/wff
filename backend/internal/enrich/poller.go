package enrich

import (
	"context"
	"log"
	"time"

	"github.com/DerDaehne/wff/internal/openmeteo"
	"github.com/jackc/pgx/v5/pgxpool"
)

// FindIncomplete lists activities with fewer enrichment rows than GPS hours; GPS-less ones never appear.
func FindIncomplete(ctx context.Context, pool *pgxpool.Pool) ([]int64, error) {
	rows, err := pool.Query(ctx, `
		SELECT a.id
		FROM activities a
		WHERE EXISTS (
			SELECT 1 FROM samples s WHERE s.activity_id = a.id AND s.lat IS NOT NULL
		)
		AND (
			SELECT count(DISTINCT date_trunc('hour', s.time))
			FROM samples s WHERE s.activity_id = a.id AND s.lat IS NOT NULL
		) > (
			SELECT count(*) FROM enrichment e WHERE e.activity_id = a.id
		)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RunPoller retries incomplete activities each interval until ctx ends; ERA5 lags ~5 days, so misses are normal.
func RunPoller(ctx context.Context, pool *pgxpool.Pool, client *openmeteo.Client, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pollOnce(ctx, pool, client)
		}
	}
}

func pollOnce(ctx context.Context, pool *pgxpool.Pool, client *openmeteo.Client) {
	ids, err := FindIncomplete(ctx, pool)
	if err != nil {
		log.Printf("enrich: poll: find incomplete activities: %v", err)
		return
	}
	for _, id := range ids {
		if _, err := Activity(ctx, pool, client, id); err != nil {
			log.Printf("enrich: poll: activity %d: %v", id, err)
		}
	}
}
