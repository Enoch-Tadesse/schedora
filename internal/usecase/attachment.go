package usecase

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/platform/media"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// MaxAttachmentBytes is the largest file the API takes (TSP §4.9).
const MaxAttachmentBytes = 5 << 20

var attachmentPurposes = []string{"evidence", "payment_proof", "verification_document", "provider_photo"}

// ObjectStore is implemented by *storage.Client.
type ObjectStore interface {
	Put(ctx context.Context, key, contentType string, data []byte) error
	PresignGet(key string) (string, error)
	Get(ctx context.Context, key string, limit int64) ([]byte, error)
}

// AttachmentService stores uploaded files and decides who opens them (S10-T02).
type AttachmentService struct {
	db    *repository.DB
	clock clock.Clock
	store ObjectStore
}

// NewAttachmentService constructs an AttachmentService.
func NewAttachmentService(db *repository.DB, c clock.Clock, store ObjectStore) *AttachmentService {
	return &AttachmentService{db: db, clock: c, store: store}
}

// AttachmentView is an uploaded file.
type AttachmentView struct {
	ID          string `json:"id"`
	ContentType string `json:"content_type"`
	SizeBytes   int    `json:"size_bytes"`
}

// Upload checks a file by its content, removes image metadata and stores it
// under a random key. The object is written first: a row never points at a
// missing one.
func (s *AttachmentService) Upload(ctx context.Context, userID, purpose string, data []byte) (AttachmentView, error) {
	if !slices.Contains(attachmentPurposes, purpose) {
		return AttachmentView{}, fieldError("purpose", "must be evidence, payment_proof, verification_document or provider_photo")
	}
	if len(data) == 0 {
		return AttachmentView{}, fieldError("file", "is required")
	}
	if len(data) > MaxAttachmentBytes {
		return AttachmentView{}, errs.New(errs.PayloadTooLarge)
	}
	contentType, data, err := media.Clean(data)
	if errors.Is(err, media.ErrUnsupported) {
		return AttachmentView{}, errs.New(errs.UnsupportedMediaType)
	}
	if err != nil {
		return AttachmentView{}, err
	}
	if len(data) > MaxAttachmentBytes {
		return AttachmentView{}, errs.New(errs.PayloadTooLarge)
	}
	key := purpose + "/" + id.NewUUID()
	if err := s.store.Put(ctx, key, contentType, data); err != nil {
		return AttachmentView{}, err
	}
	sum := sha256.Sum256(data)
	out := AttachmentView{ID: id.New(id.Attachment), ContentType: contentType, SizeBytes: len(data)}
	err = s.db.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		return repository.Queries(tx).InsertAttachment(ctx, sqlcgen.InsertAttachmentParams{
			ID: out.ID, OwnerUserID: userID, Purpose: purpose, ObjectKey: key, ContentType: contentType,
			SizeBytes: int32(len(data)), Sha256: sum[:], Now: repository.Timestamptz(s.clock.Now()), // #nosec G115 -- at most 5 MB
		})
	})
	return out, err
}

// DownloadURL returns a link that opens the file for five minutes. Owners and
// admins, who reach other people's files, need a recent two-step check.
func (s *AttachmentService) DownloadURL(ctx context.Context, c Caller, attachmentID string) (string, error) {
	var row sqlcgen.LookupAttachmentRow
	err := s.db.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: c.UserID}, func(ctx context.Context, tx pgx.Tx) (err error) {
		row, err = repository.Queries(tx).LookupAttachment(ctx, sqlcgen.LookupAttachmentParams{ID: attachmentID, UserID: c.UserID})
		return err
	})
	if err != nil {
		return "", notFoundOr(err)
	}
	if !row.IsUploader && !domainauth.IsMFAFresh(c.MFAVerifiedAt, s.clock.Now()) {
		return "", mfaRequired(ctx, s.db, c.UserID)
	}
	return s.store.PresignGet(row.ObjectKey)
}
