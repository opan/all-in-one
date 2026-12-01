# Login with Google — Progress

> **Design:** `docs/adr/USER_AUTHENTICATION_ADR.md` ADR-005
> **Branch:** aio `feat/google-login` (from main 961da6e)
> **Deck:** All-in-one board card #236

## Decisions (2026-11-30)

- opan: "if medium to low effort, let's just work on it" (replaces removing the dead button).
- Link to an existing user only when Google and aio both say the email is verified; unverified aio email →
  refused (`email_in_use`); otherwise create a user (Google email verified, no password, generated username).
- 2FA still applies; blocked/demo-disabled refused.
- Button on aio's login and signup pages and on app login pages (en/id copy), only when configured.

## Status

- [x] config `auth.google.client_id/client_secret` (+ env, validation, `config/config.yml`)
- [x] migration 14 `user_identities` (SQLite + Postgres; Postgres up/down/up checked in a throwaway container)
- [x] identity store, `Storage.IdentityRepo()`, mocks regenerated
- [x] handler: start/callback via zitadel `rp` (PKCE, encrypted state cookie), find/link/create, 2FA via
      `#google_2fa=`, errors via `?google_error=`
- [x] `startSession` / `new2FAChallenge` split out of the JSON handlers
- [x] metric `aio_authnz_google_logins_total` (docs/metrics.md)
- [x] public config `google_login`; frontend button (login, signup), error messages, 2FA hand-off
- [x] tests: fake Google provider (discovery, JWKS, token endpoint) end-to-end through start/callback
- [x] README section, ADR-005
- [ ] opan: Google Cloud OAuth client (Web), redirect `https://aio.opanmustopah.com/api/v1/auth/google/callback`
- [ ] homelab: `ALLINONE_AUTH_GOOGLE_CLIENT_ID` + secret `google-client-secret` in the aio deployment
- [x] PR #54 opened (2026-11-30)
- [ ] merge + deploy; first real sign-in on production

## Later

- Settings: show the linked Google account, link/unlink.
- Real Google ID tokens use `iss: https://accounts.google.com`; check on the first real sign-in (some older
  Google flows used `accounts.google.com` without the scheme, which `rp` would reject).
