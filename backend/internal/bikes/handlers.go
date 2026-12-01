package bikes

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/DerDaehne/wff/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Handlers struct {
	pool *pgxpool.Pool
}

func NewHandlers(pool *pgxpool.Pool) *Handlers {
	return &Handlers{pool: pool}
}

func (h *Handlers) Register(mux *http.ServeMux) {
	mux.Handle("GET /api/bikes", auth.RequireAuth(h.pool)(http.HandlerFunc(h.list)))
	mux.Handle("POST /api/bikes", auth.RequireAuth(h.pool)(http.HandlerFunc(h.create)))
	mux.Handle("PATCH /api/bikes/{id}", auth.RequireAuth(h.pool)(http.HandlerFunc(h.update)))
	mux.Handle("POST /api/bikes/{id}/activate", auth.RequireAuth(h.pool)(http.HandlerFunc(h.activate)))
	mux.Handle("POST /api/bikes/{id}/chain-replaced", auth.RequireAuth(h.pool)(http.HandlerFunc(h.chainReplaced)))
}

// list is also every mutation's answer, so the client gets the stored state instead of its own guess.
func (h *Handlers) list(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())

	var activeBikeID *int64
	if err := h.pool.QueryRow(r.Context(),
		`SELECT active_bike_id FROM users WHERE id = $1`, userID,
	).Scan(&activeBikeID); err != nil {
		http.Error(w, "could not load bikes", http.StatusInternalServerError)
		return
	}

	out, err := h.bikesWithTotals(r.Context(), userID, activeBikeID)
	if err != nil {
		http.Error(w, "could not load bikes", http.StatusInternalServerError)
		return
	}
	writeJSON(w, out)
}

func (h *Handlers) bikesWithTotals(ctx context.Context, userID int64, activeBikeID *int64) ([]Bike, error) {
	rows, err := h.pool.Query(ctx, `
		SELECT b.id, b.name, b.retired_at, b.chain_interval_km, b.chain_replaced_at_km,
		       coalesce(sum(a.distance_meters), 0) / 1000.0,
		       coalesce(sum(a.distance_meters) FILTER (WHERE a.indoor), 0) / 1000.0,
		       count(a.id),
		       coalesce(sum(a.moving_seconds), 0),
		       coalesce(sum(a.moving_seconds) FILTER (WHERE NOT a.indoor), 0),
		       coalesce(sum(a.elevation_gain_meters), 0)
		FROM bikes b
		LEFT JOIN activities a ON a.bike_id = b.id
		WHERE b.user_id = $1
		GROUP BY b.id
		ORDER BY b.retired_at NULLS FIRST, b.created_at`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Bike{} // never null in the JSON response
	for rows.Next() {
		b, err := scanBike(rows, activeBikeID)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// scanBike reads one row of bikesWithTotals and derives the figures that are never stored.
func scanBike(rows pgx.Rows, activeBikeID *int64) (Bike, error) {
	var id int64
	var name string
	var retiredAt *time.Time
	var intervalKm, replacedAtKm, distanceKm, indoorKm, elevationGainMeters float64
	var rideCount int
	// Speed only over outdoor km and time: a trainer hour would slow it down, a virtual ride's km speed it up.
	var movingSeconds, outdoorSeconds int64
	if err := rows.Scan(
		&id, &name, &retiredAt, &intervalKm, &replacedAtKm, &distanceKm, &indoorKm,
		&rideCount, &movingSeconds, &outdoorSeconds, &elevationGainMeters,
	); err != nil {
		return Bike{}, err
	}
	return Bike{
		ID:                  id,
		Name:                name,
		Active:              activeBikeID != nil && *activeBikeID == id,
		RetiredAt:           retiredAt,
		DistanceKm:          distanceKm,
		ChainIntervalKm:     intervalKm,
		ChainDueKm:          chainDueKm(distanceKm, intervalKm, replacedAtKm),
		RideCount:           rideCount,
		MovingSeconds:       movingSeconds,
		ElevationGainMeters: elevationGainMeters,
		AvgSpeedKmh:         avgSpeedKmh(distanceKm-indoorKm, outdoorSeconds),
	}, nil
}

func (h *Handlers) create(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())

	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}

	var bikeID int64
	if err := h.pool.QueryRow(r.Context(),
		`INSERT INTO bikes (user_id, name) VALUES ($1, $2) RETURNING id`, userID, body.Name,
	).Scan(&bikeID); err != nil {
		http.Error(w, "could not create bike", http.StatusInternalServerError)
		return
	}

	// The first bike becomes active by itself; a later one never switches the rider off the bike they ride.
	if _, err := h.pool.Exec(r.Context(),
		`UPDATE users SET active_bike_id = $1 WHERE id = $2 AND active_bike_id IS NULL`,
		bikeID, userID,
	); err != nil {
		http.Error(w, "could not create bike", http.StatusInternalServerError)
		return
	}

	h.list(w, r)
}

// bikeUpdate is a PATCH body; a nil field stays as it is.
type bikeUpdate struct {
	Name            *string  `json:"name"`
	ChainIntervalKm *float64 `json:"chain_interval_km"`
	Retired         *bool    `json:"retired"`
}

// refusal is why the update must not run, checked before any write, or "" when it may.
func (u bikeUpdate) refusal() string {
	if u.ChainIntervalKm != nil && *u.ChainIntervalKm <= 0 {
		return "chain_interval_km must be positive"
	}
	if u.Name != nil && strings.TrimSpace(*u.Name) == "" {
		return "name is required"
	}
	return ""
}

func (h *Handlers) update(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())
	bikeID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || !h.ownsBike(r.Context(), userID, bikeID) {
		http.Error(w, "bike not found", http.StatusNotFound)
		return
	}

	var body bikeUpdate
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if refusal := body.refusal(); refusal != "" {
		http.Error(w, refusal, http.StatusBadRequest)
		return
	}

	if body.Retired != nil {
		if err := h.setRetired(r.Context(), userID, bikeID, *body.Retired); err != nil {
			http.Error(w, "could not update bike", http.StatusInternalServerError)
			return
		}
	}

	if _, err := h.pool.Exec(r.Context(), `
		UPDATE bikes SET name = COALESCE($2, name), chain_interval_km = COALESCE($3, chain_interval_km)
		WHERE id = $1`,
		bikeID, body.Name, body.ChainIntervalKm,
	); err != nil {
		http.Error(w, "could not update bike", http.StatusInternalServerError)
		return
	}

	h.list(w, r)
}

func (h *Handlers) setRetired(ctx context.Context, userID, bikeID int64, retired bool) error {
	if !retired {
		_, err := h.pool.Exec(ctx, `UPDATE bikes SET retired_at = NULL WHERE id = $1`, bikeID)
		return err
	}
	if _, err := h.pool.Exec(ctx, `UPDATE bikes SET retired_at = now() WHERE id = $1`, bikeID); err != nil {
		return err
	}
	// A retired bike can't stay active, or new uploads would attach to a bike out of the rotation.
	_, err := h.pool.Exec(ctx,
		`UPDATE users SET active_bike_id = NULL WHERE id = $1 AND active_bike_id = $2`,
		userID, bikeID,
	)
	return err
}

func (h *Handlers) activate(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())
	bikeID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || !h.ownsBike(r.Context(), userID, bikeID) {
		http.Error(w, "bike not found", http.StatusNotFound)
		return
	}

	var retiredAt *time.Time
	if err := h.pool.QueryRow(r.Context(),
		`SELECT retired_at FROM bikes WHERE id = $1`, bikeID,
	).Scan(&retiredAt); err != nil {
		http.Error(w, "could not activate bike", http.StatusInternalServerError)
		return
	}
	if retiredAt != nil {
		http.Error(w, "cannot activate a retired bike", http.StatusBadRequest)
		return
	}

	if _, err := h.pool.Exec(r.Context(),
		`UPDATE users SET active_bike_id = $1 WHERE id = $2`, bikeID, userID,
	); err != nil {
		http.Error(w, "could not activate bike", http.StatusInternalServerError)
		return
	}

	h.list(w, r)
}

// chainReplaced resets wear to the odometer summed from the rides, never to a number the caller types in.
func (h *Handlers) chainReplaced(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserID(r.Context())
	bikeID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || !h.ownsBike(r.Context(), userID, bikeID) {
		http.Error(w, "bike not found", http.StatusNotFound)
		return
	}

	if _, err := h.pool.Exec(r.Context(), `
		UPDATE bikes SET chain_replaced_at_km = coalesce(
			(SELECT sum(distance_meters) FROM activities WHERE bike_id = $1), 0
		) / 1000.0
		WHERE id = $1`,
		bikeID,
	); err != nil {
		http.Error(w, "could not update bike", http.StatusInternalServerError)
		return
	}

	h.list(w, r)
}

func (h *Handlers) ownsBike(ctx context.Context, userID, bikeID int64) bool {
	return OwnsBike(ctx, h.pool, userID, bikeID)
}

// OwnsBike is false for a bike of another rider, a missing bike and any query error alike.
func OwnsBike(ctx context.Context, pool *pgxpool.Pool, userID, bikeID int64) bool {
	var owner int64
	err := pool.QueryRow(ctx, `SELECT user_id FROM bikes WHERE id = $1`, bikeID).Scan(&owner)
	return err == nil && owner == userID
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
