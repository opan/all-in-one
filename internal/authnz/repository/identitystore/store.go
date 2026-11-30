// Package identitystore keeps accounts at outside sign-in providers linked to
// aio users (user_identities). The queries are plain SQL with ? placeholders,
// rebound per driver, so one implementation serves SQLite and Postgres.
package identitystore

import (
	"context"
	"time"

	"github.com/all-in-one/internal/authnz/model"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type Identities struct {
	db *sqlx.DB
}

func New(db *sqlx.DB) *Identities {
	return &Identities{db: db}
}

const columns = "id, user_id, provider, subject, email, created_at, last_login_at"

// Find returns the link for a provider account, or sql.ErrNoRows.
func (s *Identities) Find(ctx context.Context, provider, subject string) (model.UserIdentity, error) {
	var id model.UserIdentity
	err := s.db.GetContext(ctx, &id, s.db.Rebind(`SELECT `+columns+` FROM user_identities
		WHERE provider = ? AND subject = ?`), provider, subject)
	return id, err
}

// ForUser returns the user's links, oldest first.
func (s *Identities) ForUser(ctx context.Context, userID uuid.UUID) ([]model.UserIdentity, error) {
	var ids []model.UserIdentity
	err := s.db.SelectContext(ctx, &ids, s.db.Rebind(`SELECT `+columns+` FROM user_identities
		WHERE user_id = ? ORDER BY created_at`), userID.String())
	return ids, err
}

func (s *Identities) Create(ctx context.Context, id model.UserIdentity) error {
	_, err := s.db.ExecContext(ctx, s.db.Rebind(`INSERT INTO user_identities
		(id, user_id, provider, subject, email, created_at, last_login_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		id.ID.String(), id.UserID.String(), id.Provider, id.Subject, id.Email, id.CreatedAt.UTC(), utc(id.LastLoginAt))
	return err
}

// Touch records a login through the link and the email the provider reported.
func (s *Identities) Touch(ctx context.Context, id uuid.UUID, email *string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, s.db.Rebind(`UPDATE user_identities SET email = ?, last_login_at = ? WHERE id = ?`),
		email, at.UTC(), id.String())
	return err
}

// EmailTaken reports whether any user (verified or not) has this email, so a
// new account isn't created over someone else's unconfirmed address.
func (s *Identities) EmailTaken(ctx context.Context, email string) (bool, error) {
	var n int
	err := s.db.GetContext(ctx, &n, s.db.Rebind(`SELECT COUNT(*) FROM users WHERE LOWER(email) = LOWER(?)`), email)
	return n > 0, err
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
