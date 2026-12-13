-- name: ListPlatformSettings :many
SELECT key, value FROM platform_settings ORDER BY key;
