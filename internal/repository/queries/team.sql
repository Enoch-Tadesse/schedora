-- name: InsertMembership :exec
INSERT INTO memberships (id, provider_id, user_id, role, staff_id, created_at)
VALUES (@id, @provider_id, @user_id, @role, sqlc.narg('staff_id'), @now);

-- name: GetLiveMembership :one
-- The membership resolver (S04-T03): the caller's live row for one provider
-- whose provider is not deleted.
SELECT m.id, m.provider_id, m.user_id, m.role, m.staff_id, m.created_at
FROM memberships m
JOIN providers p ON p.id = m.provider_id
WHERE m.provider_id = @provider_id
  AND m.user_id = @user_id
  AND m.removed_at IS NULL
  AND p.deleted_at IS NULL;

-- name: ListMyMemberships :many
SELECT
    m.id, m.role, m.staff_id, m.created_at,
    p.id AS provider_id, p.slug AS provider_slug, p.name AS provider_name, p.status AS provider_status
FROM memberships m
JOIN providers p ON p.id = m.provider_id
WHERE m.user_id = @user_id
  AND m.removed_at IS NULL
  AND p.deleted_at IS NULL
ORDER BY m.created_at, m.id;

-- name: ListMembers :many
SELECT m.id, m.user_id, m.role, m.staff_id, m.created_at, u.display_name
FROM memberships m
JOIN users u ON u.id = m.user_id
WHERE m.provider_id = @provider_id
  AND m.removed_at IS NULL
ORDER BY m.created_at, m.id;

-- name: LockLiveMembershipsByRole :many
-- Locks the provider's live memberships of one role, so two concurrent
-- removals cannot both pass the last-owner check.
SELECT id
FROM memberships
WHERE provider_id = @provider_id
  AND role = @role
  AND removed_at IS NULL
ORDER BY id
FOR UPDATE;

-- name: GetMemberForUpdate :one
SELECT id, user_id, role, staff_id
FROM memberships
WHERE id = @id
  AND provider_id = @provider_id
  AND removed_at IS NULL
FOR UPDATE;

-- name: RemoveMembership :exec
UPDATE memberships
SET removed_at = @now
WHERE id = @id AND provider_id = @provider_id AND removed_at IS NULL;

-- name: InsertMemberInvite :exec
INSERT INTO member_invites (id, provider_id, role, staff_id, token_hash, created_by_user_id, expires_at, created_at)
VALUES (@id, @provider_id, @role, sqlc.narg('staff_id'), @token_hash, @created_by_user_id, @expires_at, @now);

-- name: GetMemberInviteForUpdate :one
SELECT i.id, i.provider_id, i.role, i.staff_id, i.expires_at, i.accepted_at
FROM member_invites i
WHERE i.id = @id
FOR UPDATE;

-- name: GetMemberInviteView :one
SELECT
    i.id, i.role, i.expires_at, i.accepted_at,
    p.name AS provider_name,
    s.display_name AS staff_display_name
FROM member_invites i
JOIN providers p ON p.id = i.provider_id AND p.deleted_at IS NULL
LEFT JOIN staff s ON s.provider_id = i.provider_id AND s.id = i.staff_id AND s.deleted_at IS NULL
WHERE i.id = @id;

-- name: MarkMemberInviteAccepted :exec
UPDATE member_invites
SET accepted_at = @now
WHERE id = @id AND accepted_at IS NULL;

-- name: InsertStaff :exec
INSERT INTO staff (id, provider_id, display_name, created_at, updated_at)
VALUES (@id, @provider_id, @display_name, @now, @now);

-- name: GetStaff :one
SELECT id, provider_id, display_name, schedule_version, created_at, updated_at
FROM staff
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL;

-- name: UpdateStaffName :execrows
UPDATE staff
SET display_name = @display_name,
    updated_at   = @now
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL;

-- name: ListStaff :many
SELECT
    s.id, s.display_name, s.schedule_version, s.created_at,
    m.id AS membership_id
FROM staff s
LEFT JOIN memberships m
    ON m.provider_id = s.provider_id AND m.staff_id = s.id AND m.removed_at IS NULL
WHERE s.provider_id = @provider_id
  AND s.deleted_at IS NULL
ORDER BY s.created_at, s.id;

-- name: ListStaffServiceIDs :many
SELECT ss.staff_id, ss.service_id
FROM staff_services ss
JOIN services sv ON sv.id = ss.service_id AND sv.deleted_at IS NULL
JOIN staff st ON st.id = ss.staff_id AND st.deleted_at IS NULL
WHERE ss.provider_id = @provider_id
ORDER BY ss.staff_id, ss.service_id;

-- name: LockStaffRows :many
-- Staff rows are locked in ascending ID order (CLAUDE.md lock order).
SELECT id FROM staff
WHERE provider_id = @provider_id AND id = ANY(@ids::text[])
ORDER BY id
FOR UPDATE;
