package model

import (
	"time"

	"github.com/google/uuid"
)

// IdentityProviderGoogle names Google accounts in user_identities.
const IdentityProviderGoogle = "google"

// UserIdentity links an account at an outside sign-in provider to an aio
// user. Subject is the provider's stable account ID (Google's "sub"), never
// the email, which can change.
type UserIdentity struct {
	ID          uuid.UUID  `db:"id"`
	UserID      uuid.UUID  `db:"user_id"`
	Provider    string     `db:"provider"`
	Subject     string     `db:"subject"`
	Email       *string    `db:"email"`
	CreatedAt   time.Time  `db:"created_at"`
	LastLoginAt *time.Time `db:"last_login_at"`
}
