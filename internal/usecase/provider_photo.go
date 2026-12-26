package usecase

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// photoURL is the public address of a linked photo (TSP §4.4).
func photoURL(attachmentID pgtype.Text) *string {
	if !attachmentID.Valid {
		return nil
	}
	url := "/media/" + attachmentID.String
	return &url
}

// SetPhoto shows one of the caller's uploads as the business photo, or none
// when attachmentID is empty (owner only, S15-T05).
func (s *ProviderService) SetPhoto(ctx context.Context, c Caller, providerID, attachmentID string) (ProviderView, error) {
	own := attachmentID == ""
	if !own {
		// Uploads belong to an account, so they are read in its scope.
		err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: c.UserID}, func(ctx context.Context, tx pgx.Tx) (err error) {
			own, err = repository.Queries(tx).IsOwnPhoto(ctx, sqlcgen.IsOwnPhotoParams{ID: attachmentID, UserID: c.UserID})
			return err
		})
		if err != nil {
			return ProviderView{}, err
		}
	}
	var out ProviderView
	err := s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, _ Member) (err error) {
		if !own {
			return fieldError("attachment_id", "must be a picture that you uploaded as a provider photo")
		}
		q := repository.Queries(tx)
		if err := q.SetProviderPhoto(ctx, sqlcgen.SetProviderPhotoParams{
			ProviderID: providerID, PhotoAttachmentID: repository.OptionalText(attachmentID), Now: repository.Timestamptz(s.d.Clock.Now()),
		}); err != nil {
			return err
		}
		out, err = loadProvider(ctx, q, providerID)
		return err
	})
	return out, err
}

// PublicPhoto returns a photo that a business shows.
func (s *AttachmentService) PublicPhoto(ctx context.Context, attachmentID string) (contentType string, data []byte, err error) {
	var row sqlcgen.LookupProviderPhotoRow
	err = s.db.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) (err error) {
		row, err = repository.Queries(tx).LookupProviderPhoto(ctx, attachmentID)
		return err
	})
	if err != nil {
		return "", nil, notFoundOr(err)
	}
	data, err = s.store.Get(ctx, row.ObjectKey, MaxAttachmentBytes)
	return row.ContentType, data, err
}
