package http_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/schedora/schedora/internal/platform/id"
)

func resolvePath(kind, caseID string) string { return "/v1/admin/" + kind + "/" + caseID + "/resolve" }

func decided(outcome string) map[string]any {
	return map[string]any{"outcome": outcome, "note": "Both sides were heard"}
}

// paidDeposit makes a booking look as if its deposit had been paid (S11).
func (h *providerHarness) paidDeposit(t *testing.T, bookingID string) {
	t.Helper()
	h.exec(t, `UPDATE bookings SET payment_status = 'paid', snapshot = jsonb_set(snapshot, '{deposit_minor}', '18000') WHERE id = $1`, bookingID)
}

// settled sums up what a decision did: booking, deposit, penalty, strike,
// ledger and what counts against the business.
func (h *providerHarness) settled(t *testing.T, bookingID string) string {
	t.Helper()
	return h.scan1(t, `SELECT concat_ws(' ', b.status, b.payment_status, CASE WHEN b.penalty_applied_at IS NULL THEN 'free' ELSE 'penalty' END,
		'strike:' || (SELECT s.status FROM strikes s WHERE s.booking_id = b.id),
		'ledger:' || (SELECT string_agg(l.entry_type, ',') FROM ledger_entries l WHERE l.booking_id = b.id),
		'counts:' || (SELECT string_agg(e.kind, ',') FROM reliability_events e WHERE e.booking_id = b.id))
		FROM bookings b WHERE b.id = $1`, bookingID)
}

// TSP §5.8: each outcome of a dispute, in one transaction.
func TestAdminResolvesDispute_EachOutcome(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		outcome string
		late    bool // a late cancellation rather than a no-show
		want    string
	}{
		{"completed", false, "completed paid free strike:voided"},
		{"provider_no_show", false, "provider_no_show refund_due free strike:voided ledger:refund_due counts:provider_no_show"},
		{"upheld_no_show", false, "no_show forfeited penalty strike:active ledger:forfeited"},
		{"penalty_removed", true, "cancelled refund_due free strike:voided ledger:refund_due"},
		{"upheld_no_show", true, "cancelled forfeited penalty strike:active ledger:forfeited"},
	} {
		name := tt.outcome
		if tt.late {
			name += " after a late cancellation"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newNotifyRig(t)
			tn := r.bookableTenant(t, "disputes")
			r.exec(t, `UPDATE providers SET min_notice_minutes = 0 WHERE id = $1`, tn.providerID)
			admin := r.newAdmin(t)
			c, att := r.newCustomer(t, "Selam")
			claim := "attended_served"
			var bookingID string
			if tt.late {
				b := r.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
				r.mustWrite(t, c, cancelPath(b.ID), cancelBody(1, true))
				bookingID, claim = b.ID, "penalty_incorrect"
			} else {
				bookingID = r.missed(t, tn, c, att, "10:00").ID
			}
			r.paidDeposit(t, bookingID)
			r.clock.Advance(time.Minute)
			d := r.mustOpen(t, c, disputePath(bookingID), disputeBody(claim, r.mustUpload(t, c, "evidence")))
			r.work(t)
			before := len(r.inbox(t, c, "").Items)
			r.clock.Advance(time.Minute)

			for name, body := range map[string]map[string]any{
				"no note": {"outcome": tt.outcome}, "short note": {"outcome": tt.outcome, "note": "No"}, "unknown outcome": decided("forgiven"),
				"an outcome of the other kind": decided(map[bool]string{true: "completed", false: "penalty_removed"}[tt.late]),
			} {
				status, env := r.write(t, admin, resolvePath("disputes", d.ID), body)
				expectError(t, name, status, env, http.StatusBadRequest, "VALIDATION_FAILED")
			}
			var detail struct {
				Booking  idOnly   `json:"booking"`
				Dispute  caseJSON `json:"dispute"`
				Evidence []idOnly `json:"evidence"`
				Outcomes []string `json:"outcomes"`
				History  []struct {
					Action string `json:"action"`
				} `json:"history"`
			}
			r.must(t, admin, http.MethodGet, "/v1/admin/cases/dispute/"+d.ID, nil, &detail)
			if detail.Booking.ID != bookingID || len(detail.Evidence) != 1 || !slices.Contains(detail.Outcomes, tt.outcome) || detail.History[0].Action != "dispute_opened" {
				t.Errorf("case = %+v", detail)
			}

			key := id.NewUUID()
			for range 2 { // the second is a retry after a lost answer
				status, env := r.doKey(t, admin, http.MethodPost, resolvePath("disputes", d.ID), key, decided(tt.outcome))
				if status != http.StatusOK {
					t.Fatalf("resolve = %d %+v", status, env.Error)
				}
			}
			if got := r.settled(t, bookingID); got != tt.want {
				t.Errorf("after %s:\n got %s\nwant %s", tt.outcome, got, tt.want)
			}
			status, env := r.write(t, admin, resolvePath("disputes", d.ID), decided(tt.outcome))
			expectError(t, "resolved twice", status, env, http.StatusConflict, "INVALID_TRANSITION")

			r.work(t)
			if told := r.inbox(t, c, "").Items; len(told) != before+1 || told[0].Type != "dispute_decided" || told[0].DeepLink != "/bookings/"+bookingID {
				t.Errorf("customer was told %+v", told)
			}
			var mine items[caseJSON]
			r.must(t, c, http.MethodGet, disputePath(bookingID), nil, &mine)
			if mine.Items[0].Status != "resolved" {
				t.Errorf("customer sees %+v", mine.Items)
			}
			if got := r.scan1(t, `SELECT (before->>'booking_status') || ' ' || (after->>'outcome') || ' ' || (after->>'note') FROM audit_log WHERE action = 'dispute.resolved'`); !strings.HasSuffix(got, tt.outcome+" Both sides were heard") {
				t.Errorf("audit = %s", got)
			}
			if got := r.scan1(t, `SELECT coalesce(string_agg(after::text, ''), '') FROM booking_history WHERE booking_id = $1`, bookingID); strings.Contains(got, "heard") {
				t.Error("the note is in the history that the business reads")
			}
			// Nothing is left for the settlement job.
			runJob(t, settlement(r.workerDB(t, r.clock.Now().Add(72*time.Hour))), 0)
		})
	}
}

// TSP §5.8: a report is upheld or rejected, during or after the appointment.
func TestAdminResolvesReport_EachOutcome(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, outcome string
		at            time.Duration // since the start of the 60 minutes
		cancelled     bool
		want          string
	}{
		{"upheld", "upheld", 10 * time.Minute, false, "provider_no_show refund_due free ledger:refund_due counts:provider_no_show"},
		{"rejected during the appointment", "rejected", 10 * time.Minute, false, "confirmed paid free"},
		{"rejected afterwards", "rejected", 2 * time.Hour, false, "completed paid free"},
		{"upheld, cancelled meanwhile", "upheld", 10 * time.Minute, true, "cancelled refund_due free strike:voided ledger:refund_due counts:provider_no_show"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newNotifyRig(t)
			tn := r.bookableTenant(t, "reports")
			admin := r.newAdmin(t)
			c, att := r.newCustomer(t, "Selam")
			b := r.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
			r.paidDeposit(t, b.ID)
			r.clock.Set(b.Appointment.Start.Add(5 * time.Minute))
			rep := r.mustOpen(t, c, reportPath(b.ID), reportBody())
			if tt.cancelled {
				r.mustWrite(t, c, cancelPath(b.ID), cancelBody(1, true))
			}
			r.work(t) // earlier messages are out before the decision
			r.clock.Set(b.Appointment.Start.Add(tt.at))
			status, env := r.write(t, admin, resolvePath("provider-failure-reports", rep.ID), decided("completed"))
			expectError(t, "an outcome of a dispute", status, env, http.StatusBadRequest, "VALIDATION_FAILED")

			var out caseJSON
			status, env = r.write(t, admin, resolvePath("provider-failure-reports", rep.ID), decided(tt.outcome))
			if status != http.StatusOK {
				t.Fatalf("resolve = %d %+v", status, env.Error)
			}
			r.must(t, admin, http.MethodGet, "/v1/admin/cases/provider_failure_report/"+rep.ID, nil, &struct {
				Report *caseJSON `json:"report"`
			}{&out})
			if out.Status != tt.outcome {
				t.Errorf("report = %+v", out)
			}
			if got := r.settled(t, b.ID); got != tt.want {
				t.Errorf("after %s:\n got %s\nwant %s", tt.name, got, tt.want)
			}
			status, env = r.write(t, admin, resolvePath("provider-failure-reports", rep.ID), decided(tt.outcome))
			expectError(t, "resolved twice", status, env, http.StatusConflict, "INVALID_TRANSITION")
			r.work(t)
			if told := r.inbox(t, c, "").Items; told[0].Type != "report_decided" {
				t.Errorf("customer was told %+v", told[0])
			}
			if got := r.scan1(t, `SELECT (reliability_score < 100)::text FROM providers WHERE id = $1`, tn.providerID); got != map[string]string{"upheld": "true", "rejected": "false"}[tt.outcome] {
				t.Errorf("counts against the business: %s", got)
			}
		})
	}
}

func TestAdminCases_ListsOneTypeAtATime(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "case-list")
	admin := h.newAdmin(t)
	c, att := h.newCustomer(t, "Selam")
	b := h.missed(t, tn, c, att, "09:00")
	d := h.mustOpen(t, c, disputePath(b.ID), disputeBody("attended_served"))
	h.clock.Advance(5 * time.Hour)
	list := func(query string) []struct {
		ID       string `json:"id"`
		AgeHours int    `json:"age_hours"`
		Customer struct {
			DisplayName string `json:"display_name"`
		} `json:"customer"`
	} {
		var page items[struct {
			ID       string `json:"id"`
			AgeHours int    `json:"age_hours"`
			Customer struct {
				DisplayName string `json:"display_name"`
			} `json:"customer"`
		}]
		h.must(t, admin, http.MethodGet, "/v1/admin/cases?type="+query, nil, &page)
		return page.Items
	}
	if got := list("dispute"); len(got) != 1 || got[0].ID != d.ID || got[0].AgeHours != 5 || got[0].Customer.DisplayName != "Selam" {
		t.Errorf("disputes = %+v", got)
	}
	if got := list("provider_failure_report"); len(got) != 0 {
		t.Errorf("reports = %+v", got)
	}
	if status, env := h.write(t, admin, resolvePath("disputes", d.ID), decided("completed")); status != http.StatusOK {
		t.Fatalf("resolve = %d %+v", status, env.Error)
	}
	if open, done := list("dispute"), list("dispute&status=resolved"); len(open) != 0 || len(done) != 1 {
		t.Errorf("open = %+v, resolved = %+v", open, done)
	}
	for _, query := range []string{"", "?type=review_flag", "?type=dispute&status=closed"} {
		status, env := h.do(t, admin, http.MethodGet, "/v1/admin/cases"+query, nil)
		expectError(t, "cases"+query, status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	}
	for _, path := range []string{"dispute/" + id.New(id.Dispute), "review_flag/" + d.ID, "provider_failure_report/" + d.ID} {
		status, env := h.do(t, admin, http.MethodGet, "/v1/admin/cases/"+path, nil)
		expectError(t, path, status, env, http.StatusNotFound, "NOT_FOUND")
	}
}

// Two admins on one case, while the settlement job runs: one decision, one
// ledger entry.
func TestConcurrencyResolveDispute_OneDecisionStands(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "one-decision")
	admins := []caller{h.newAdmin(t), h.newAdmin(t)}
	c, att := h.newCustomer(t, "Selam")
	b := h.missed(t, tn, c, att, "09:00")
	h.paidDeposit(t, b.ID)
	d := h.mustOpen(t, c, disputePath(b.ID), disputeBody("attended_served"))
	outcomes := []string{"completed", "provider_no_show", "upheld_no_show"}
	got := tallyOK(fire(24, func(i int) (int, envelope) {
		return h.write(t, admins[i%2], resolvePath("disputes", d.ID), decided(outcomes[i%3]))
	}))
	if got["ok"] != 1 || got["409 INVALID_TRANSITION"] != 23 {
		t.Errorf("decisions = %v", got)
	}
	if n := h.count(t, `SELECT count(*) FROM audit_log WHERE action = 'dispute.resolved'`); n != 1 {
		t.Errorf("audit entries = %d", n)
	}
	if n := h.count(t, `SELECT count(*) FROM ledger_entries WHERE booking_id = $1`, b.ID); n > 1 {
		t.Errorf("ledger entries = %d", n)
	}
}

// TSP §5.8: a customer who reported the business and then cancelled late loses
// nothing until the report is decided, and an upheld report also ends the
// dispute about that penalty.
func TestOpenReport_HoldsThePenaltyAndDecidesTheDispute(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ outcome, booking, dispute, decided string }{
		{"upheld", "cancelled refund_due free strike:voided ledger:refund_due counts:provider_no_show", "resolved penalty_removed", "2"},
		{"rejected", "cancelled paid penalty strike:pending", "open", "1"},
	} {
		t.Run(tt.outcome, func(t *testing.T) {
			t.Parallel()
			h := newProviderHarness(t)
			tn := h.bookableTenant(t, "both")
			admin := h.newAdmin(t)
			c, att := h.newCustomer(t, "Selam")
			b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
			h.clock.Set(b.Appointment.Start.Add(5 * time.Minute))
			rep := h.mustOpen(t, c, reportPath(b.ID), reportBody())
			h.mustWrite(t, c, cancelPath(b.ID), cancelBody(1, true))
			h.paidDeposit(t, b.ID)
			runJob(t, settlement(h.workerDB(t, h.clock.Now().Add(72*time.Hour))), 0)

			h.clock.Advance(time.Minute)
			h.mustOpen(t, c, disputePath(b.ID), disputeBody("penalty_incorrect"))
			h.clock.Advance(time.Minute)
			if status, env := h.write(t, admin, resolvePath("provider-failure-reports", rep.ID), decided(tt.outcome)); status != http.StatusOK {
				t.Fatalf("resolve = %d %+v", status, env.Error)
			}
			if got := h.settled(t, b.ID); got != tt.booking {
				t.Errorf("booking:\n got %s\nwant %s", got, tt.booking)
			}
			if got := h.scan1(t, `SELECT concat_ws(' ', status, outcome) FROM disputes WHERE booking_id = $1`, b.ID); got != tt.dispute {
				t.Errorf("dispute = %s, want %s", got, tt.dispute)
			}
			if got := h.scan1(t, `SELECT count(*)::text FROM audit_log WHERE action IN ('dispute.resolved', 'provider_failure_report.resolved')`); got != tt.decided {
				t.Errorf("audited decisions = %s, want %s", got, tt.decided)
			}
		})
	}
}

func TestListFailureReports_ShowsTheCustomerTheDecision(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "own-reports")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	var out items[struct {
		Status string  `json:"status"`
		Note   *string `json:"resolution_note"`
	}]
	h.must(t, c, http.MethodGet, reportPath(b.ID), nil, &out)
	if out.Items == nil || len(out.Items) != 0 {
		t.Errorf("before = %+v, want an empty list", out.Items)
	}
	h.clock.Set(b.Appointment.Start.Add(5 * time.Minute))
	rep := h.mustOpen(t, c, reportPath(b.ID), reportBody())
	h.mustWrite(t, h.newAdmin(t), resolvePath("provider-failure-reports", rep.ID), decided("rejected"))
	h.must(t, c, http.MethodGet, reportPath(b.ID), nil, &out)
	if len(out.Items) != 1 || out.Items[0].Status != "rejected" || out.Items[0].Note == nil || *out.Items[0].Note != "Both sides were heard" {
		t.Errorf("after = %+v", out.Items)
	}
	other, _ := h.newCustomer(t, "Hana")
	for name, who := range map[string]caller{"another customer": other, "the business": tn.owner} {
		status, env := h.do(t, who, http.MethodGet, reportPath(b.ID), nil)
		expectError(t, name, status, env, http.StatusNotFound, "NOT_FOUND")
	}
	status, env := h.do(t, caller{}, http.MethodGet, reportPath(b.ID), nil)
	expectError(t, "signed out", status, env, http.StatusUnauthorized, "UNAUTHENTICATED")
}
