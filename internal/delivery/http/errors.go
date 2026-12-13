package http

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/schedora/schedora/internal/domain/errs"
)

// internalMessage is the only message any 5xx response carries.
const internalMessage = "internal server error"

// CatalogEntry is the HTTP status and default user message of an error code.
type CatalogEntry struct {
	Status  int
	Message string
}

// Catalog maps every TSP §4.14 code to its HTTP status. Messages are sentence
// case without exclamation marks (NFR-018).
var Catalog = map[errs.Code]CatalogEntry{
	errs.ValidationFailed:         {400, "Some fields are not valid."},
	errs.IdempotencyKeyRequired:   {400, "This request needs an Idempotency-Key header."},
	errs.CSRFCheckFailed:          {400, "This request is missing the X-Schedora-Client header."},
	errs.OAuthStateInvalid:        {400, "Sign-in expired. Please start again."},
	errs.Unauthenticated:          {401, "Please sign in."},
	errs.SessionRevoked:           {401, "Your session has ended. Please sign in again."},
	errs.MFARequired:              {401, "Enter your authenticator code to continue."},
	errs.NotFound:                 {404, "Not found."},
	errs.PayloadTooLarge:          {413, "This request is too large."},
	errs.UnsupportedMediaType:     {415, "Upload a JPEG, PNG or PDF file."},
	errs.IdempotencyKeyReused:     {422, "This request key was already used for a different action."},
	errs.ClientVersionUnsupported: {426, "Please update the app to continue."},
	errs.RateLimited:              {429, "Too many requests. Please wait and try again."},
	errs.InternalError:            {500, internalMessage},
	errs.ServiceUnavailable:       {503, internalMessage},

	errs.SlotUnavailable:            {409, "This time is no longer available."},
	errs.AttendeeOverlap:            {409, "This person already has a booking at this time."},
	errs.BookingChanged:             {409, "This booking changed."},
	errs.InvalidTransition:          {409, "This booking can no longer be changed this way."},
	errs.PolicyChanged:              {409, "The booking policy changed. Please review it."},
	errs.PriceChanged:               {409, "The price changed. Please review it."},
	errs.ProviderNotBookable:        {409, "This provider is not taking bookings."},
	errs.ReferenceAlreadyConfirmed:  {409, "This payment reference was already confirmed."},
	errs.ReportOpen:                 {409, "A report is open for this booking."},
	errs.ReportExists:               {409, "A report already exists for this booking."},
	errs.DisputeExists:              {409, "A dispute already exists for this booking."},
	errs.ClaimPending:               {409, "A payment claim for this booking is waiting for review."},
	errs.ReviewExists:               {409, "You already reviewed this booking."},
	errs.ReplyExists:                {409, "This review already has a reply."},
	errs.FlagExists:                 {409, "This review is already flagged."},
	errs.AppealExists:               {409, "An appeal already exists for this review."},
	errs.FutureBookingsExist:        {409, "There are upcoming bookings to resolve first."},
	errs.OpenCasesExist:             {409, "There are open cases to resolve first."},
	errs.SetupIncomplete:            {409, "Provider setup is not complete."},
	errs.SchedulePreviewStale:       {409, "The schedule changed. Please preview again."},
	errs.SlugTaken:                  {409, "This link name is taken."},
	errs.ApplicationPending:         {409, "An application is already waiting for a decision."},
	errs.IdentityInUse:              {409, "This sign-in is linked to another account."},
	errs.IdentityAlreadyLinked:      {409, "This sign-in provider is already linked."},
	errs.LastIdentity:               {409, "You cannot remove your only sign-in method."},
	errs.AlreadyGuardian:            {409, "You are already a guardian of this person."},
	errs.AlreadyMember:              {409, "You are already a member of this provider."},
	errs.LastOwner:                  {409, "A provider needs at least one owner."},
	errs.TOTPAlreadyEnrolled:        {409, "Two-step verification is already set up."},
	errs.ManageLinkExpired:          {410, "This link has expired."},
	errs.ActionLinkExpired:          {410, "This link has expired."},
	errs.OutsideWorkingHours:        {422, "This time is outside working hours."},
	errs.NoticeTooShort:             {422, "This time is too soon to book."},
	errs.BeyondMaxAdvance:           {422, "This time is too far ahead to book."},
	errs.ServiceNotBookable:         {422, "This service cannot be booked."},
	errs.StaffNotEligible:           {422, "This staff member does not offer this service."},
	errs.PendingLimitReached:        {422, "You have too many bookings waiting for approval."},
	errs.BookingCapReached:          {422, "You have reached the booking limit."},
	errs.DepositRequired:            {422, "A deposit is required for your account."},
	errs.VerifiedPhoneRequired:      {422, "This provider requires a verified phone number."},
	errs.AccountUnderReview:         {422, "Your account is under review."},
	errs.RescheduleLimitReached:     {422, "This booking cannot be rescheduled again."},
	errs.RescheduleCutoffPassed:     {422, "It is too late to reschedule this booking."},
	errs.ConsequenceNotAcknowledged: {422, "Please confirm you understand the late cancellation terms."},
	errs.WindowClosed:               {422, "This action is no longer available for this booking."},
	errs.DisputeWindowClosed:        {422, "The time to dispute has passed."},
	errs.ReportWindowClosed:         {422, "The time to report has passed."},
	errs.ReviewNotAllowed:           {422, "This booking cannot be reviewed."},
	errs.ReviewWindowClosed:         {422, "The time to review has passed."},
	errs.ReviewLocked:               {422, "This review can no longer be edited."},
	errs.AppealWindowClosed:         {422, "The time to appeal has passed."},
	errs.AmountExceedsDue:           {422, "This amount is more than what is due."},
	errs.UnresolvedBookings:         {422, "Some affected bookings still need a decision."},
	errs.IncidentTooLong:            {422, "This incident is longer than allowed."},
	errs.TOTPInvalid:                {422, "That code is not valid."},
}

type successEnvelope struct {
	Success bool `json:"success"`
	Data    any  `json:"data"`
}

type errorBody struct {
	Code    errs.Code      `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

type errorEnvelope struct {
	Success bool      `json:"success"`
	Error   errorBody `json:"error"`
}

// RenderSuccess returns the success envelope bytes for data.
func RenderSuccess(data any) ([]byte, error) {
	return json.Marshal(successEnvelope{Success: true, Data: data})
}

// RenderError turns err into a status and error envelope. Errors without a
// catalog code become 500 INTERNAL_ERROR. Every 5xx uses the message
// "internal server error" and no details.
func RenderError(err error) (int, []byte) {
	code, entry, e := errs.InternalError, Catalog[errs.InternalError], (*errs.Error)(nil)
	if de, ok := errs.As(err); ok {
		if ce, known := Catalog[de.Code]; known {
			code, entry, e = de.Code, ce, de
		}
	}
	body := errorBody{Code: code, Message: entry.Message}
	if e != nil && entry.Status < 500 {
		if e.Message != "" {
			body.Message = e.Message
		}
		body.Details = e.Details
	}
	if entry.Status >= 500 {
		body.Message = internalMessage
		body.Details = nil
	}
	out, mErr := json.Marshal(errorEnvelope{Success: false, Error: body})
	if mErr != nil {
		out = []byte(`{"success":false,"error":{"code":"INTERNAL_ERROR","message":"internal server error"}}`)
		return http.StatusInternalServerError, out
	}
	return entry.Status, out
}

// WriteJSON writes a pre-rendered JSON body.
func WriteJSON(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body) // #nosec G705 -- body is a JSON envelope served as application/json
}

// WriteSuccess writes {"success": true, "data": data}.
func WriteSuccess(w http.ResponseWriter, r *http.Request, logger *slog.Logger, status int, data any) {
	body, err := RenderSuccess(data)
	if err != nil {
		WriteError(w, r, logger, err)
		return
	}
	WriteJSON(w, status, body)
}

// WriteError writes the error envelope for err and logs 5xx causes.
func WriteError(w http.ResponseWriter, r *http.Request, logger *slog.Logger, err error) {
	status, body := RenderError(err)
	if status >= 500 && logger != nil {
		logger.ErrorContext(r.Context(), "request failed", "status", status, "error", err,
			"request_id", RequestIDFrom(r.Context()))
	}
	WriteJSON(w, status, body)
}
