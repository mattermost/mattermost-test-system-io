package entra

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// User is the persisted row for an Entra sign-in.
type User struct {
	ID   uuid.UUID
	Role string
}

// Upsert persists the identity keyed on entra_oid and rewrites the role on
// every login, so a demotion in Entra takes effect at the next sign-in.
func Upsert(ctx context.Context, pool *pgxpool.Pool, id Identity) (User, error) {
	const q = `
		INSERT INTO users (entra_oid, email, display_name, role)
		VALUES ($1, NULLIF($2,''), NULLIF($3,''), $4)
		ON CONFLICT (entra_oid) DO UPDATE
		  SET email = EXCLUDED.email,
		      display_name = EXCLUDED.display_name,
		      role = EXCLUDED.role,
		      last_login_at = now()
		RETURNING id, role
	`
	var u User
	if err := pool.QueryRow(ctx, q, id.OID, id.Email, id.DisplayName, id.Role).Scan(&u.ID, &u.Role); err != nil {
		return User{}, fmt.Errorf("upsert entra user: %w", err)
	}
	return u, nil
}
