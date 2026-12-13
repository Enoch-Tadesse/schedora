-- name: InsertAuditEntry :exec
INSERT INTO audit_log (
    id, actor_user_id, actor_role, provider_id, action, target_type, target_id,
    before, after, request_id, created_at
) VALUES (
    sqlc.arg(id), sqlc.narg(actor_user_id), sqlc.arg(actor_role), sqlc.narg(provider_id),
    sqlc.arg(action), sqlc.arg(target_type), sqlc.arg(target_id),
    sqlc.arg(before), sqlc.arg(after), sqlc.narg(request_id), sqlc.arg(now)
);
