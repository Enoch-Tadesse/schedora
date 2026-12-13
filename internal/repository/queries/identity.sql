-- name: InsertOIDCState :exec
INSERT INTO oidc_states (
    state_hash, provider, nonce, code_verifier, return_to, link_user_id, expires_at, created_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8
);

-- name: ConsumeOIDCState :one
UPDATE oidc_states
SET used_at = $2
WHERE state_hash = $1
  AND provider = $3
  AND used_at IS NULL
  AND expires_at > $2
RETURNING provider, nonce, code_verifier, return_to, link_user_id;

-- name: CreateUser :exec
INSERT INTO users (
    id, display_name, phone_e164, phone_verified, email, email_verified,
    platform_role, account_status, last_active_at, created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6,
    $7, $8, $9, $9, $9
);

-- name: GetUserByID :one
SELECT
    id, display_name, phone_e164, phone_verified, email, email_verified,
    platform_role, account_status, totp_secret_enc, totp_enrolled_at, totp_last_used_step,
    marketing_opt_in, marketing_opt_in_at, last_active_at, deletion_requested_at,
    created_at, updated_at, deleted_at
FROM users
WHERE id = $1;

-- name: UpdateUserProfile :one
UPDATE users
SET display_name      = $2,
    phone_e164        = $3,
    phone_verified    = $4,
    marketing_opt_in  = $5,
    marketing_opt_in_at = $6,
    updated_at        = $7
WHERE id = $1
RETURNING
    id, display_name, phone_e164, phone_verified, email, email_verified,
    platform_role, account_status, totp_secret_enc, totp_enrolled_at, totp_last_used_step,
    marketing_opt_in, marketing_opt_in_at, last_active_at, deletion_requested_at,
    created_at, updated_at, deleted_at;

-- name: TouchUserLastActive :exec
UPDATE users
SET last_active_at = $2
WHERE id = $1
  AND last_active_at <= $3;

-- name: UpdateUserLinkedTelegram :exec
UPDATE users
SET phone_e164     = $2,
    phone_verified = true,
    updated_at     = $3
WHERE id = $1;

-- name: UpdateUserLinkedGoogle :exec
UPDATE users
SET email          = $2,
    email_verified = true,
    updated_at     = $3
WHERE id = $1
  AND NOT email_verified;

-- name: SetUserTOTPSecret :exec
UPDATE users
SET totp_secret_enc = $2,
    updated_at      = $3
WHERE id = $1
  AND totp_enrolled_at IS NULL;

-- name: VerifyAndEnrollUserTOTP :one
UPDATE users
SET totp_enrolled_at    = COALESCE(totp_enrolled_at, $2),
    totp_last_used_step = $3,
    updated_at          = $2
WHERE id = $1
  AND totp_secret_enc IS NOT NULL
  AND (totp_last_used_step IS NULL OR totp_last_used_step < $3)
RETURNING totp_enrolled_at;

-- name: CreateIdentity :exec
INSERT INTO identities (
    id, user_id, provider, subject, phone_e164, email, last_sign_in_at, created_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $7
);

-- name: TouchIdentitySignIn :exec
UPDATE identities
SET last_sign_in_at = sqlc.arg(now),
    phone_e164      = COALESCE(sqlc.narg(phone_e164)::text, phone_e164),
    email           = COALESCE(sqlc.narg(email)::text, email)
WHERE provider = sqlc.arg(provider)
  AND subject = sqlc.arg(subject);

-- name: ListIdentitiesByUser :many
SELECT id, user_id, provider, subject, phone_e164, email, last_sign_in_at, created_at
FROM identities
WHERE user_id = $1
ORDER BY created_at ASC, id ASC;

-- name: CountIdentitiesByUser :one
SELECT count(*)::int
FROM identities
WHERE user_id = $1;

-- name: DeleteIdentityByID :one
DELETE FROM identities
WHERE id = $1 AND user_id = $2
RETURNING id;

-- name: CreateSession :exec
INSERT INTO sessions (
    id, user_id, refresh_token_hash, device_label, ip_prefix,
    mfa_verified_at, created_at, last_used_at, expires_at
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $7, $8
);

-- name: GetSessionByID :one
SELECT
    id, user_id, refresh_token_hash, previous_token_hash,
    device_label, ip_prefix, mfa_verified_at,
    created_at, last_used_at, expires_at, revoked_at
FROM sessions
WHERE id = $1;

-- name: HasPriorSession :one
SELECT EXISTS(
    SELECT 1 FROM sessions WHERE user_id = $1
);

-- name: HasRecentDeviceSession :one
SELECT EXISTS(
    SELECT 1
    FROM sessions
    WHERE user_id = $1
      AND device_label = $2
      AND ip_prefix = $3
      AND created_at >= $4
);

-- name: RotateSessionToken :one
UPDATE sessions
SET previous_token_hash = refresh_token_hash,
    refresh_token_hash  = $2,
    last_used_at        = $3
WHERE id = $1
  AND revoked_at IS NULL
  AND expires_at > $3
RETURNING id, user_id, mfa_verified_at, expires_at;

-- name: RevokeSessionByID :one
UPDATE sessions
SET revoked_at = $3
WHERE id = $1
  AND user_id = $2
  AND revoked_at IS NULL
RETURNING id;

-- name: SetSessionMFAVerified :exec
UPDATE sessions
SET mfa_verified_at = $2,
    last_used_at    = $2
WHERE id = $1
  AND user_id = $3
  AND revoked_at IS NULL;

-- name: ListSessionsFirst :many
SELECT
    id, user_id, device_label, ip_prefix, mfa_verified_at,
    created_at, last_used_at, expires_at, revoked_at
FROM sessions
WHERE user_id = $1
  AND revoked_at IS NULL
  AND expires_at > $2
ORDER BY created_at DESC, id DESC
LIMIT $3;

-- name: ListSessionsAfter :many
SELECT
    id, user_id, device_label, ip_prefix, mfa_verified_at,
    created_at, last_used_at, expires_at, revoked_at
FROM sessions
WHERE user_id = $1
  AND revoked_at IS NULL
  AND expires_at > $2
  AND (
      created_at < sqlc.arg(cursor_created_at)::timestamptz
      OR (created_at = sqlc.arg(cursor_created_at)::timestamptz AND id < sqlc.arg(cursor_id)::uuid)
  )
ORDER BY created_at DESC, id DESC
LIMIT $3;

-- name: DeleteUnusedRecoveryCodes :exec
DELETE FROM totp_recovery_codes
WHERE user_id = $1 AND used_at IS NULL;

-- name: InsertRecoveryCode :exec
INSERT INTO totp_recovery_codes (id, user_id, code_hash, salt, created_at)
VALUES ($1, $2, $3, $4, $5);

-- name: ListUnusedRecoveryCodes :many
SELECT id, user_id, code_hash, salt, created_at
FROM totp_recovery_codes
WHERE user_id = $1 AND used_at IS NULL
ORDER BY created_at ASC, id ASC;

-- name: MarkRecoveryCodeUsed :one
UPDATE totp_recovery_codes
SET used_at = $2
WHERE id = $1 AND user_id = $3 AND used_at IS NULL
RETURNING id;

-- name: CountUnusedRecoveryCodes :one
SELECT count(*)::int
FROM totp_recovery_codes
WHERE user_id = $1 AND used_at IS NULL;
