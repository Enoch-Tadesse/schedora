package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/cursor"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/platform/storage"
	"github.com/schedora/schedora/internal/repository"
	oidcserver "github.com/schedora/schedora/internal/testutil/fakeoidc/server"
	"github.com/schedora/schedora/internal/usecase"
)

//go:embed photos/*.jpg
var photos embed.FS

// demo fills the seeded database with a believable month: businesses with
// pictures, a busy calendar, requests, a dispute and applications to review.
// It goes through the same use cases as the API with a clock that it sets, so
// that every booking has the history, limits and conflicts of a real one.
type demo struct {
	conn      *pgx.Conn
	db        *repository.DB
	clock     *clock.Fixed
	now       time.Time
	today     time.Time // midnight in New York
	providers *usecase.ProviderService
	bookings  *usecase.BookingService
	admin     *usecase.AdminService
	files     *usecase.AttachmentService
	limits    usecase.BookingLimits
	random    *rand.Rand

	owner, desk, adminUser string
}

// lastDemoSubject signs in as the customer whose report is the last thing loaded.
const lastDemoSubject = "tg_demo_report"

func runDemo(ctx context.Context, conn *pgx.Conn) error {
	// Every step commits by itself, so the first and the last one say how far an
	// earlier run came.
	var started, finished bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM providers WHERE slug = $1),
		EXISTS (SELECT 1 FROM provider_failure_reports r JOIN identities i ON i.user_id = r.user_id WHERE i.subject = $2)`,
		demoBusinesses[0].slug, lastDemoSubject).Scan(&started, &finished); err != nil {
		return fmt.Errorf("look for the demo: %w", err)
	}
	if finished {
		fmt.Println("the demo data is already loaded")
		return nil
	}
	if started {
		return errors.New("an earlier run stopped halfway; load the demo into a new, empty database")
	}
	d, closeDemo, err := newDemo(ctx, conn)
	if err != nil {
		return err
	}
	defer closeDemo()
	for _, step := range []struct {
		what string
		do   func(context.Context) error
	}{
		{"accounts", d.accounts},
		{"businesses", d.businesses},
		{"calendar", d.calendar},
		{"customer", d.customer},
		{"requests", d.requests},
		{"cases", d.cases},
	} {
		if err := step.do(ctx); err != nil {
			return fmt.Errorf("demo %s: %w", step.what, err)
		}
	}
	fmt.Println("loaded the demo; pick an account on the sign-in page")
	return nil
}

func newDemo(ctx context.Context, conn *pgx.Conn) (*demo, func(), error) {
	cfg, err := platform.LoadConfig()
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	clk := clock.NewFixed(now)
	pool, err := repository.NewPool(ctx, cfg.DatabaseURL, cfg.DBAppRole, repository.StatementTimeout)
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (*demo, func(), error) {
		pool.Close()
		return nil, nil, err
	}
	db := repository.NewDB(pool, clk, nil)
	settings := repository.NewSettingsReader(db)
	cursors, err := cursor.NewSigner(cfg.CursorKey, clk)
	if err != nil {
		return fail(err)
	}
	store, err := storage.Open(cfg.Storage, clock.System{})
	if err != nil {
		return fail(err)
	}
	if err := store.CreateBucket(ctx); err != nil {
		return fail(fmt.Errorf("create the upload bucket: %w", err))
	}
	loc := newYork()
	local := now.In(loc)
	d := &demo{
		conn: conn, db: db, clock: clk, now: now,
		today: time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc),
		providers: usecase.NewProviderService(usecase.ProviderDeps{
			DB: db, Clock: clk, Settings: settings, Cursors: cursors, Audit: repository.NewAuditWriter(clk), WebBaseURL: cfg.WebBaseURL,
		}),
		bookings: usecase.NewBookingService(usecase.BookingDeps{
			DB: db, Clock: clk, Settings: settings, Cursors: cursors, APIBaseURL: cfg.APIBaseURL, WebBaseURL: cfg.WebBaseURL,
		}),
		admin:  usecase.NewAdminService(usecase.AdminDeps{DB: db, Clock: clk, Cursors: cursors}),
		files:  usecase.NewAttachmentService(db, clk, store),
		random: rand.New(rand.NewPCG(1, 2)), // #nosec G404 -- the same demo every time
	}
	if d.limits, err = d.bookings.Limits(ctx); err != nil {
		return fail(err)
	}
	return d, pool.Close, d.enroll(ctx, cfg.TOTPEncryptionKey)
}

// enroll sets up two-step verification for the owner and the admin with the
// secret whose codes the fake sign-in service shows at /code.
func (d *demo) enroll(ctx context.Context, key []byte) error {
	secret, err := auth.EncryptSecret(key, []byte(oidcserver.DemoTOTPSecret))
	if err != nil {
		return err
	}
	if _, err := d.conn.Exec(ctx, `UPDATE users SET totp_secret_enc = $1, totp_enrolled_at = now(), totp_last_used_step = NULL
		WHERE id IN (SELECT user_id FROM identities WHERE provider = 'telegram' AND subject = ANY($2))`,
		secret, []string{usecase.DemoOwner.Subject, usecase.DemoAdmin.Subject}); err != nil {
		return fmt.Errorf("enroll demo accounts: %w", err)
	}
	return nil
}

func (d *demo) accounts(ctx context.Context) error {
	for subject, to := range map[string]*string{
		usecase.DemoOwner.Subject: &d.owner, usecase.DemoFrontDesk.Subject: &d.desk, usecase.DemoAdmin.Subject: &d.adminUser,
	} {
		if err := d.conn.QueryRow(ctx, `SELECT user_id FROM identities WHERE provider = 'telegram' AND subject = $1`, subject).Scan(to); err != nil {
			return fmt.Errorf("find %s, run the plain seed first: %w", subject, err)
		}
	}
	return nil
}

// user makes an account that signs in as Telegram subject.
func (d *demo) user(ctx context.Context, subject, name, phone string) (string, error) {
	tx, err := d.conn.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	userID, err := ensureUser(ctx, tx, subject, name, phone)
	if err != nil {
		return "", err
	}
	return userID, tx.Commit(ctx)
}

// as is a caller who has just passed the two-step check.
func (d *demo) as(userID string) usecase.Caller {
	at := d.clock.Now()
	return usecase.Caller{UserID: userID, MFAVerifiedAt: &at, RequestID: "demo"}
}

func (d *demo) businesses(ctx context.Context) error {
	for i, b := range demoBusinesses {
		d.clock.Set(d.now.AddDate(0, 0, -60+i))
		owner, provider, err := d.register(ctx, fmt.Sprintf("tg_demo_owner_%d", i+1), b)
		if err != nil {
			return fmt.Errorf("%s: %w", b.slug, err)
		}
		d.clock.Advance(20 * time.Hour)
		application, err := d.apply(ctx, owner, provider)
		if err != nil {
			return fmt.Errorf("%s: %w", b.slug, err)
		}
		d.clock.Advance(5 * time.Hour)
		if _, err := d.admin.DecideApplication(ctx, d.as(d.adminUser), application, usecase.ApplicationDecision{
			Status: "approved", Reason: "The documents match the business.",
		}); err != nil {
			return fmt.Errorf("%s: approve: %w", b.slug, err)
		}
		if err := d.photo(ctx, owner, provider, b.slug); err != nil {
			return err
		}
	}
	for slug, providerID := range map[string]string{providerSlug: providerID, approvalProviderSlug: approvalProviderID} {
		if err := d.photo(ctx, d.owner, providerID, slug); err != nil {
			return err
		}
		if err := d.approvedBefore(ctx, providerID); err != nil {
			return fmt.Errorf("application of %s: %w", slug, err)
		}
	}
	for i, b := range demoApplicants {
		d.clock.Set(d.now.Add(-time.Duration(30-22*i) * time.Hour))
		owner, provider, err := d.register(ctx, fmt.Sprintf("tg_demo_applicant_%d", i+1), b)
		if err != nil {
			return fmt.Errorf("%s: %w", b.slug, err)
		}
		if _, err := d.apply(ctx, owner, provider); err != nil {
			return fmt.Errorf("%s: %w", b.slug, err)
		}
	}
	return nil
}

func (d *demo) register(ctx context.Context, subject string, b demoBusiness) (owner, provider string, err error) {
	if owner, err = d.user(ctx, subject, b.owner, b.phone); err != nil {
		return "", "", err
	}
	c := d.as(owner)
	p, err := d.providers.CreateProvider(ctx, c, usecase.CreateProviderInput{
		Name: b.name, Slug: b.slug, Category: b.category, BusinessPhoneE164: b.phone,
		Location: usecase.LatLng{Lat: b.lat, Lng: b.lng}, Landmark: b.landmark, SubCity: b.area, Region: "New York",
	})
	if err != nil {
		return "", "", fmt.Errorf("register: %w", err)
	}
	if b.description != "" {
		if _, err := d.providers.UpdateProvider(ctx, c, p.ID, usecase.UpdateProviderInput{DescriptionSet: true, Description: &b.description}); err != nil {
			return "", "", fmt.Errorf("describe: %w", err)
		}
	}
	policy, err := d.providers.CreatePolicy(ctx, c, p.ID, usecase.PolicyInput{
		CancellationCutoffHours: b.cutoffHours, LateCancelConsequence: "strike", RescheduleLimit: 2, DepositType: "none",
	})
	if err != nil {
		return "", "", fmt.Errorf("policy: %w", err)
	}
	if _, err := d.providers.SetDefaultPolicy(ctx, c, p.ID, policy.ID); err != nil {
		return "", "", fmt.Errorf("default policy: %w", err)
	}
	if err := d.hours(ctx, p.ID, nil, b); err != nil {
		return "", "", err
	}
	var staff []string
	for _, name := range b.staff {
		s, err := d.providers.CreateStaff(ctx, c, p.ID, name)
		if err != nil {
			return "", "", fmt.Errorf("staff: %w", err)
		}
		if err := d.hours(ctx, p.ID, &s.ID, b); err != nil {
			return "", "", err
		}
		staff = append(staff, s.ID)
	}
	for _, s := range b.services {
		if err := d.service(ctx, c, p.ID, staff, s); err != nil {
			return "", "", fmt.Errorf("service %s: %w", s.name, err)
		}
	}
	return owner, p.ID, nil
}

func (d *demo) service(ctx context.Context, c usecase.Caller, providerID string, staff []string, s demoService) error {
	price := s.price * 100
	in := usecase.ServiceInput{Name: &s.name, DurationMinutes: &s.minutes, BufferAfterMinutes: &s.buffer, PriceMinor: &price, Sensitive: &s.sensitive}
	if s.description != "" {
		in.DescriptionSet, in.Description = true, &s.description
	}
	made, err := d.providers.CreateService(ctx, c, providerID, in)
	if err != nil {
		return err
	}
	for _, o := range s.options {
		extra := o.price * 100
		if _, err := d.providers.CreateOption(ctx, c, providerID, made.ID, usecase.OptionInput{Name: &o.name, ExtraMinutes: &o.minutes, ExtraPriceMinor: &extra}); err != nil {
			return err
		}
	}
	for _, staffID := range staff {
		if _, err := d.conn.Exec(ctx, `INSERT INTO staff_services (id, provider_id, staff_id, service_id, created_at) VALUES ($1, $2, $3, $4, $5)`,
			id.NewUUID(), providerID, staffID, made.ID, d.clock.Now()); err != nil {
			return err
		}
	}
	return nil
}

// hours writes the opening hours, or those of one staff member.
func (d *demo) hours(ctx context.Context, providerID string, staffID *string, b demoBusiness) error {
	for weekday := range b.days {
		if _, err := d.conn.Exec(ctx, `INSERT INTO schedule_rules (id, provider_id, staff_id, weekday, start_local, end_local, effective_from)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			id.New(id.ScheduleRule), providerID, staffID, weekday, b.opens, b.closes, d.clock.Now()); err != nil {
			return fmt.Errorf("hours: %w", err)
		}
	}
	return nil
}

func (d *demo) apply(ctx context.Context, owner, providerID string) (string, error) {
	var documents []string
	for _, title := range []string{"Business licence", "Owner ID"} {
		file, err := d.files.Upload(ctx, owner, "verification_document", demoPDF(title))
		if err != nil {
			return "", fmt.Errorf("upload %s: %w", title, err)
		}
		documents = append(documents, file.ID)
	}
	rate := float64(10 + d.random.IntN(15))
	a, err := d.providers.SubmitApplication(ctx, d.as(owner), providerID, usecase.ApplicationInput{DocumentIDs: documents, BaselineNoShowRate: &rate})
	if err != nil {
		return "", fmt.Errorf("apply: %w", err)
	}
	return a.ID, nil
}

// approvedBefore gives a business of the plain seed, which starts verified, the
// application that it would have sent.
func (d *demo) approvedBefore(ctx context.Context, providerID string) error {
	file, err := d.files.Upload(ctx, d.owner, "verification_document", demoPDF("Business licence"))
	if err != nil {
		return err
	}
	_, err = d.conn.Exec(ctx, `INSERT INTO provider_applications (
			id, provider_id, document_attachment_ids, submitted_at, status, reviewer_user_id, reason, decided_at
		) VALUES ($1, $2, ARRAY[$3], $4, 'approved', $5, 'The documents match the business.', $4)`,
		id.New(id.ProviderApplication), providerID, file.ID, d.now.AddDate(0, 0, -90), d.adminUser)
	return err
}

func (d *demo) photo(ctx context.Context, owner, providerID, slug string) error {
	data, err := photos.ReadFile("photos/" + slug + ".jpg")
	if err != nil {
		return err
	}
	file, err := d.files.Upload(ctx, owner, "provider_photo", data)
	if err != nil {
		return fmt.Errorf("upload the photo of %s: %w", slug, err)
	}
	if _, err := d.providers.SetPhoto(ctx, d.as(owner), providerID, file.ID); err != nil {
		return fmt.Errorf("show the photo of %s: %w", slug, err)
	}
	return nil
}

// demoPDF is a one-page document that says what it stands for.
func demoPDF(title string) []byte {
	text := fmt.Sprintf("BT /F1 28 Tf 72 720 Td (%s) Tj /F1 14 Tf 0 -36 Td (Made up for the Schedora demo.) Tj ET", title)
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(text), text),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, o := range objects {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return out.Bytes()
}

// at is a time of day in New York, some days from today.
func (d *demo) at(days int, clockTime string) time.Time {
	t, err := time.Parse("15:04", clockTime)
	if err != nil {
		panic(err) // a typo in demo_data.go
	}
	day := d.today.AddDate(0, 0, days)
	return time.Date(day.Year(), day.Month(), day.Day(), t.Hour(), t.Minute(), 0, 0, day.Location())
}

// taken says that the app refused a booking for an ordinary reason, such as a
// day off: the demo then leaves that time free.
func taken(err error) bool {
	e, ok := errs.As(err)
	return ok && (e.Code == errs.SlotUnavailable || e.Code == errs.OutsideWorkingHours || e.Code == errs.AttendeeOverlap ||
		e.Code == errs.BookingCapReached || e.Code == errs.NoticeTooShort)
}

// calendar fills the two seeded shops from three weeks ago to ten days ahead.
// Foxglove Barbers confirms each request by hand, so its bookings come from the
// front desk.
func (d *demo) calendar(ctx context.Context) error {
	var customers []string
	for i, name := range demoCustomers {
		userID, err := d.user(ctx, fmt.Sprintf("tg_demo_%d", i+1), name, fmt.Sprintf("+191755501%02d", i+1))
		if err != nil {
			return err
		}
		customers = append(customers, userID)
	}
	for day := -21; day <= 10; day++ {
		busy := 75
		if day > 0 {
			busy = 70 - 6*day // the further ahead, the emptier
		}
		for _, s := range juniperDay {
			if err := d.fill(ctx, providerID, customers, s, day, busy, d.random.IntN(3) == 0); err != nil {
				return err
			}
		}
		for _, s := range foxgloveDay {
			if err := d.fill(ctx, approvalProviderID, customers, s, day, busy, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// fill books one time of a day, or leaves it free.
func (d *demo) fill(ctx context.Context, providerID string, customers []string, s demoSlot, day, busy int, byDesk bool) error {
	who, start := d.random.IntN(len(customers)), d.at(day, s.at)
	if d.random.IntN(100) >= busy {
		return nil
	}
	var b usecase.BookingView
	var err error
	if byDesk {
		b, err = d.bookByDesk(ctx, providerID, demoCustomers[who], s, start)
	} else {
		booked := start.Add(-time.Duration(20+d.random.IntN(70)) * time.Hour)
		if booked.After(d.now) {
			booked = d.now.Add(-time.Duration(d.random.IntN(600)) * time.Minute)
		}
		b, err = d.book(ctx, customers[who], providerID, s.service, s.staff, start, booked)
	}
	if taken(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s on day %d: %w", s.at, day, err)
	}
	return d.attend(ctx, b, start)
}

// book does what a customer does in the app: read the terms, then accept them.
func (d *demo) book(ctx context.Context, userID, providerID, serviceID, staffID string, start, booked time.Time) (usecase.BookingView, error) {
	d.clock.Set(booked)
	var out usecase.BookingView
	r := usecase.BookingRequest{ProviderID: providerID, ServiceID: serviceID, StaffID: staffID, Start: start}
	if err := d.conn.QueryRow(ctx, `SELECT id FROM attendee_profiles WHERE owner_user_id = $1 AND kind = 'self'`, userID).Scan(&r.AttendeeID); err != nil {
		return out, err
	}
	quote, err := d.bookings.Quote(ctx, userID, r)
	if err != nil {
		return out, err
	}
	err = d.asCustomer(ctx, userID, func(ctx context.Context, tx pgx.Tx) error {
		out, err = d.bookings.Create(ctx, tx, d.as(userID), r, usecase.AcceptedTerms{
			PolicyVersionID: quote.PolicyVersionID, TotalMinor: quote.Total.AmountMinor,
		}, d.limits)
		return err
	})
	return out, err
}

func (d *demo) bookByDesk(ctx context.Context, providerID, name string, s demoSlot, start time.Time) (usecase.BookingView, error) {
	d.clock.Set(earlier(start.Add(-3*time.Hour), d.now.Add(-time.Hour)))
	var out usecase.DeskBookingView
	err := d.asMember(ctx, d.owner, providerID, func(ctx context.Context, tx pgx.Tx) (err error) {
		out, err = d.bookings.CreateByDesk(ctx, tx, d.as(d.owner), providerID, usecase.DeskBookingRequest{
			ServiceID: s.service, StaffID: s.staff, Start: start, DisplayName: name,
		}, d.limits)
		return err
	})
	return out.Booking, err
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// attend records what became of a booking whose time has come.
func (d *demo) attend(ctx context.Context, b usecase.BookingView, start time.Time) error {
	if !start.Before(d.now) {
		return nil
	}
	return d.asMember(ctx, d.owner, b.Provider.ID, func(ctx context.Context, tx pgx.Tx) error {
		if start.Before(d.today) && d.random.IntN(14) == 0 {
			d.clock.Set(start.Add(25 * time.Minute))
			_, err := d.bookings.MarkNoShow(ctx, tx, d.as(d.owner), b.Provider.ID, b.ID, b.Version, "Did not come and did not call.")
			return err
		}
		d.clock.Set(start.Add(-4 * time.Minute))
		b, err := d.bookings.RecordArrival(ctx, tx, d.as(d.owner), b.Provider.ID, b.ID, b.Version)
		if err != nil || b.Appointment.End.After(d.now) {
			return err
		}
		d.clock.Set(b.Appointment.End)
		_, err = d.bookings.Complete(ctx, tx, d.as(d.owner), b.Provider.ID, b.ID, b.Version)
		return err
	})
}

func (d *demo) asCustomer(ctx context.Context, userID string, do repository.TxFunc) error {
	return d.db.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, do)
}

func (d *demo) asMember(ctx context.Context, userID, providerID string, do repository.TxFunc) error {
	return d.db.InTx(ctx, repository.Scope{Kind: repository.ScopeProvider, UserID: userID, ProviderID: providerID}, do)
}

// catalog finds a service and one of its staff by name.
func (d *demo) catalog(ctx context.Context, slug, service string) (providerID, serviceID, staffID string, err error) {
	err = d.conn.QueryRow(ctx, `SELECT p.id, s.id, ss.staff_id FROM providers p JOIN services s ON s.provider_id = p.id JOIN staff_services ss ON ss.service_id = s.id
		JOIN staff st ON st.id = ss.staff_id
		WHERE p.slug = $1 AND s.name = $2 ORDER BY st.display_name LIMIT 1`, slug, service).Scan(&providerID, &serviceID, &staffID)
	return providerID, serviceID, staffID, err
}

// bookFirst books the first free time from a day on; the day may be a holiday.
func (d *demo) bookFirst(ctx context.Context, userID, slug, service string, day, step int, clockTime string, ahead time.Duration) (usecase.BookingView, time.Time, error) {
	providerID, serviceID, staffID, err := d.catalog(ctx, slug, service)
	if err != nil {
		return usecase.BookingView{}, time.Time{}, fmt.Errorf("find %s at %s: %w", service, slug, err)
	}
	for range 10 {
		start := d.at(day, clockTime)
		b, err := d.book(ctx, userID, providerID, serviceID, staffID, start, earlier(start.Add(-ahead), d.now.Add(-10*time.Minute)))
		if !taken(err) {
			return b, start, err
		}
		day += step
	}
	return usecase.BookingView{}, time.Time{}, errors.New("no free time for " + service)
}

// customer gives the demo's customer a past and a future.
func (d *demo) customer(ctx context.Context) error {
	p := usecase.DemoCustomer
	userID, err := d.user(ctx, p.Subject, p.DisplayName, p.Phone)
	if err != nil {
		return err
	}
	for _, v := range []struct {
		slug, service string
		day, step     int
		at            string
	}{
		{"fernhollow-spa", "Facial", -33, -1, "16:00"},
		{"quillstone-dental", "Dental check-up", -12, -1, "09:00"},
		{"larkspur-nails", "Gel manicure", 2, 1, "17:00"},
		{"fernhollow-spa", "Full body massage", 6, 1, "18:00"},
	} {
		b, start, err := d.bookFirst(ctx, userID, v.slug, v.service, v.day, v.step, v.at, 50*time.Hour)
		if err != nil {
			return err
		}
		if err := d.complete(ctx, b, start); err != nil {
			return err
		}
	}
	return nil
}

// complete ends a past booking at a business of another owner.
func (d *demo) complete(ctx context.Context, b usecase.BookingView, start time.Time) error {
	if !start.Before(d.today) {
		return nil
	}
	owner, err := d.ownerOf(ctx, b.Provider.ID)
	if err != nil {
		return err
	}
	return d.asMember(ctx, owner, b.Provider.ID, func(ctx context.Context, tx pgx.Tx) error {
		d.clock.Set(b.Appointment.End)
		_, err := d.bookings.Complete(ctx, tx, d.as(owner), b.Provider.ID, b.ID, b.Version)
		return err
	})
}

func (d *demo) ownerOf(ctx context.Context, providerID string) (owner string, err error) {
	err = d.conn.QueryRow(ctx, `SELECT user_id FROM memberships WHERE provider_id = $1 AND role = 'owner' AND removed_at IS NULL`, providerID).Scan(&owner)
	return owner, err
}

// requests leaves three bookings at Foxglove Barbers for the front desk to answer.
func (d *demo) requests(ctx context.Context) error {
	for i, service := range []string{"Shave", "Hair color", "Shave"} {
		userID, err := d.user(ctx, fmt.Sprintf("tg_demo_asks_%d", i+1), []string{"Michael Stone", "Leila Rahman", "Victor Lind"}[i], fmt.Sprintf("+164655501%02d", i+1))
		if err != nil {
			return err
		}
		if _, _, err := d.bookFirst(ctx, userID, approvalProviderSlug, service, 4+i, 1, []string{"10:00", "15:00", "12:20"}[i], 0); err != nil {
			return err
		}
	}
	// Two hours are usual, and too short for a demo that people open days later.
	_, err := d.conn.Exec(ctx, `UPDATE bookings SET expires_at = lower(appointment_during) - interval '2 hours'
		WHERE status = 'pending' AND booking_account_id IN (SELECT user_id FROM identities WHERE subject LIKE 'tg_demo_asks_%')`)
	return err
}

// cases gives the admin a dispute with evidence and a report to decide.
func (d *demo) cases(ctx context.Context) error {
	late, err := d.user(ctx, "tg_demo_dispute", "Nora Lindqvist", "+16465550141")
	if err != nil {
		return err
	}
	b, start, err := d.bookFirst(ctx, late, "copperjack-barbershop", "Skin fade", -1, -1, "17:00", 30*time.Hour)
	if err != nil {
		return err
	}
	owner, err := d.ownerOf(ctx, b.Provider.ID)
	if err != nil {
		return err
	}
	if err := d.asMember(ctx, owner, b.Provider.ID, func(ctx context.Context, tx pgx.Tx) error {
		d.clock.Set(start.Add(20 * time.Minute))
		_, err := d.bookings.MarkNoShow(ctx, tx, d.as(owner), b.Provider.ID, b.ID, b.Version, "Nobody came at 5 PM.")
		return err
	}); err != nil {
		return err
	}
	d.clock.Set(start.Add(70 * time.Minute))
	receipt, err := photos.ReadFile("photos/receipt.jpg")
	if err != nil {
		return err
	}
	file, err := d.files.Upload(ctx, late, "evidence", receipt)
	if err != nil {
		return err
	}
	if err := d.asCustomer(ctx, late, func(ctx context.Context, tx pgx.Tx) error {
		_, err := d.bookings.OpenDispute(ctx, tx, d.as(late), b.ID, usecase.DisputeRequest{
			ClaimType: "attended_served", AttachmentIDs: []string{file.ID},
			Reason: "I was there at five and Nico cut my hair, because Felix was busy. I paid in cash and have the receipt.",
		})
		return err
	}); err != nil {
		return fmt.Errorf("open the dispute: %w", err)
	}

	waited, err := d.user(ctx, lastDemoSubject, "Henry Abbott", "+16465550142")
	if err != nil {
		return err
	}
	b, start, err = d.bookFirst(ctx, waited, "cedarloft-wellness", "Sports massage", -1, -1, "11:00", 30*time.Hour)
	if err != nil {
		return err
	}
	// The report below marks the demo as complete, so nothing may come after it.
	if err := d.quietOldMessages(ctx); err != nil {
		return fmt.Errorf("quiet old messages: %w", err)
	}
	d.clock.Set(start.Add(30 * time.Minute))
	return d.asCustomer(ctx, waited, func(ctx context.Context, tx pgx.Tx) error {
		_, err := d.bookings.ReportFailure(ctx, tx, d.as(waited), b.ID,
			"The gate was locked. I called twice and waited for half an hour, but nobody came.", nil)
		return err
	})
}

// quietOldMessages keeps the worker from announcing a month of bookings at
// once: only what happened since yesterday reaches the inboxes.
func (d *demo) quietOldMessages(ctx context.Context) error {
	_, err := d.conn.Exec(ctx, `UPDATE outbox_events SET status = 'processed', processed_at = created_at
		WHERE status = 'pending' AND (event_type LIKE 'booking.%' OR event_type LIKE 'provider.application%') AND created_at < $1`,
		d.now.Add(-24*time.Hour))
	return err
}
