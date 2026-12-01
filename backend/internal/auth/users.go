package auth

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type User struct {
	ID              int64
	Username        string
	DisplayName     string
	CreatedAt       time.Time
	CredentialCount int
}

func ListUsers(ctx context.Context, pool *pgxpool.Pool) ([]User, error) {
	rows, err := pool.Query(ctx, `
		SELECT u.id, u.username, u.display_name, u.created_at, count(c.id)
		FROM users u
		LEFT JOIN webauthn_credentials c ON c.user_id = u.id
		GROUP BY u.id
		ORDER BY u.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.CreatedAt, &u.CredentialCount); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

// DeleteUser deletes the user and, by cascade, all their data; an unknown username gives pgx.ErrNoRows.
func DeleteUser(ctx context.Context, pool *pgxpool.Pool, username string) error {
	tag, err := pool.Exec(ctx, `DELETE FROM users WHERE username = $1`, username)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}
