package repository

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/platform/redact"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// AuditEntry is one append-only audit_log row.
type AuditEntry struct {
	ActorUserID string // empty for system actions
	ActorRole   string
	ProviderID  string // empty when not tenant-specific
	Action      string // e.g. "policy.created"
	TargetType  string
	TargetID    string
	Before      map[string]any // changed fields before; redacted on write
	After       map[string]any // changed fields after; redacted on write
	RequestID   string
}

// AuditWriter appends audit rows inside a caller's transaction.
type AuditWriter struct {
	clock clock.Clock
}

// NewAuditWriter returns a writer.
func NewAuditWriter(c clock.Clock) *AuditWriter { return &AuditWriter{clock: c} }

// Write inserts e in tx with credential fields removed and phones masked.
func (w *AuditWriter) Write(ctx context.Context, tx pgx.Tx, e AuditEntry) (string, error) {
	before, err := redactedJSON(e.Before)
	if err != nil {
		return "", err
	}
	after, err := redactedJSON(e.After)
	if err != nil {
		return "", err
	}
	audID := id.New(id.AuditLog)
	if err := sqlcgen.New(tx).InsertAuditEntry(ctx, sqlcgen.InsertAuditEntryParams{
		ID:          audID,
		ActorUserID: optionalText(e.ActorUserID),
		ActorRole:   e.ActorRole,
		ProviderID:  optionalText(e.ProviderID),
		Action:      e.Action,
		TargetType:  e.TargetType,
		TargetID:    e.TargetID,
		Before:      before,
		After:       after,
		RequestID:   optionalText(e.RequestID),
		Now:         timestamptz(w.clock.Now()),
	}); err != nil {
		return "", fmt.Errorf("insert audit entry: %w", err)
	}
	return audID, nil
}

func redactedJSON(m map[string]any) ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	// Round-trip through JSON so structs and typed maps are redacted too.
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("encode audit fields: %w", err)
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return nil, fmt.Errorf("decode audit fields: %w", err)
	}
	out, err := json.Marshal(redact.Value(generic))
	if err != nil {
		return nil, fmt.Errorf("encode redacted audit fields: %w", err)
	}
	return out, nil
}

func optionalText(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: s != ""}
}
