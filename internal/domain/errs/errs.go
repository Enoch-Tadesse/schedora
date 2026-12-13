// Package errs defines the error codes of TSP §4.14 and the error value that
// carries one from domain and use-case code to the HTTP layer.
package errs

import "errors"

// Code is an UPPER_SNAKE_CASE error code from TSP §4.14.
type Code string

// Generic codes.
const (
	ValidationFailed         Code = "VALIDATION_FAILED"
	IdempotencyKeyRequired   Code = "IDEMPOTENCY_KEY_REQUIRED"
	CSRFCheckFailed          Code = "CSRF_CHECK_FAILED"
	OAuthStateInvalid        Code = "OAUTH_STATE_INVALID"
	Unauthenticated          Code = "UNAUTHENTICATED"
	SessionRevoked           Code = "SESSION_REVOKED"
	MFARequired              Code = "MFA_REQUIRED"
	NotFound                 Code = "NOT_FOUND"
	PayloadTooLarge          Code = "PAYLOAD_TOO_LARGE"
	UnsupportedMediaType     Code = "UNSUPPORTED_MEDIA_TYPE"
	IdempotencyKeyReused     Code = "IDEMPOTENCY_KEY_REUSED"
	ClientVersionUnsupported Code = "CLIENT_VERSION_UNSUPPORTED"
	RateLimited              Code = "RATE_LIMITED"
	InternalError            Code = "INTERNAL_ERROR"
	ServiceUnavailable       Code = "SERVICE_UNAVAILABLE"
)

// Domain codes.
const (
	SlotUnavailable            Code = "SLOT_UNAVAILABLE"
	AttendeeOverlap            Code = "ATTENDEE_OVERLAP"
	BookingChanged             Code = "BOOKING_CHANGED"
	InvalidTransition          Code = "INVALID_TRANSITION"
	PolicyChanged              Code = "POLICY_CHANGED"
	PriceChanged               Code = "PRICE_CHANGED"
	ProviderNotBookable        Code = "PROVIDER_NOT_BOOKABLE"
	ReferenceAlreadyConfirmed  Code = "REFERENCE_ALREADY_CONFIRMED"
	ReportOpen                 Code = "REPORT_OPEN"
	ReportExists               Code = "REPORT_EXISTS"
	DisputeExists              Code = "DISPUTE_EXISTS"
	ClaimPending               Code = "CLAIM_PENDING"
	ReviewExists               Code = "REVIEW_EXISTS"
	ReplyExists                Code = "REPLY_EXISTS"
	FlagExists                 Code = "FLAG_EXISTS"
	AppealExists               Code = "APPEAL_EXISTS"
	FutureBookingsExist        Code = "FUTURE_BOOKINGS_EXIST"
	OpenCasesExist             Code = "OPEN_CASES_EXIST"
	SetupIncomplete            Code = "SETUP_INCOMPLETE"
	SchedulePreviewStale       Code = "SCHEDULE_PREVIEW_STALE"
	SlugTaken                  Code = "SLUG_TAKEN"
	ApplicationPending         Code = "APPLICATION_PENDING"
	IdentityInUse              Code = "IDENTITY_IN_USE"
	IdentityAlreadyLinked      Code = "IDENTITY_ALREADY_LINKED"
	LastIdentity               Code = "LAST_IDENTITY"
	AlreadyGuardian            Code = "ALREADY_GUARDIAN"
	AlreadyMember              Code = "ALREADY_MEMBER"
	LastOwner                  Code = "LAST_OWNER"
	TOTPAlreadyEnrolled        Code = "TOTP_ALREADY_ENROLLED"
	ManageLinkExpired          Code = "MANAGE_LINK_EXPIRED"
	ActionLinkExpired          Code = "ACTION_LINK_EXPIRED"
	OutsideWorkingHours        Code = "OUTSIDE_WORKING_HOURS"
	NoticeTooShort             Code = "NOTICE_TOO_SHORT"
	BeyondMaxAdvance           Code = "BEYOND_MAX_ADVANCE"
	ServiceNotBookable         Code = "SERVICE_NOT_BOOKABLE"
	StaffNotEligible           Code = "STAFF_NOT_ELIGIBLE"
	PendingLimitReached        Code = "PENDING_LIMIT_REACHED"
	BookingCapReached          Code = "BOOKING_CAP_REACHED"
	DepositRequired            Code = "DEPOSIT_REQUIRED"
	VerifiedPhoneRequired      Code = "VERIFIED_PHONE_REQUIRED"
	AccountUnderReview         Code = "ACCOUNT_UNDER_REVIEW"
	RescheduleLimitReached     Code = "RESCHEDULE_LIMIT_REACHED"
	RescheduleCutoffPassed     Code = "RESCHEDULE_CUTOFF_PASSED"
	ConsequenceNotAcknowledged Code = "CONSEQUENCE_NOT_ACKNOWLEDGED"
	WindowClosed               Code = "WINDOW_CLOSED"
	DisputeWindowClosed        Code = "DISPUTE_WINDOW_CLOSED"
	ReportWindowClosed         Code = "REPORT_WINDOW_CLOSED"
	ReviewNotAllowed           Code = "REVIEW_NOT_ALLOWED"
	ReviewWindowClosed         Code = "REVIEW_WINDOW_CLOSED"
	ReviewLocked               Code = "REVIEW_LOCKED"
	AppealWindowClosed         Code = "APPEAL_WINDOW_CLOSED"
	AmountExceedsDue           Code = "AMOUNT_EXCEEDS_DUE"
	UnresolvedBookings         Code = "UNRESOLVED_BOOKINGS"
	IncidentTooLong            Code = "INCIDENT_TOO_LONG"
	TOTPInvalid                Code = "TOTP_INVALID"
)

// Error is a failure with a catalog code. Message overrides the catalog's
// default user message; Details is returned to the client for 4xx codes.
type Error struct {
	Code    Code
	Message string
	Details map[string]any
	Err     error
}

// New returns an Error with the catalog's default message.
func New(code Code) *Error { return &Error{Code: code} }

// WithMessage returns a copy with a specific user message.
func (e *Error) WithMessage(msg string) *Error {
	c := *e
	c.Message = msg
	return &c
}

// WithDetails returns a copy with details.
func (e *Error) WithDetails(d map[string]any) *Error {
	c := *e
	c.Details = d
	return &c
}

// Wrap returns a copy that records cause for logs.
func (e *Error) Wrap(cause error) *Error {
	c := *e
	c.Err = cause
	return &c
}

func (e *Error) Error() string {
	if e.Err != nil {
		return string(e.Code) + ": " + e.Err.Error()
	}
	return string(e.Code)
}

func (e *Error) Unwrap() error { return e.Err }

// As returns the first *Error in err's chain.
func As(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}
