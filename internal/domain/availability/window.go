package availability

import (
	"slices"
	"time"
)

// Window holds the clock-dependent rules applied to every slot: minimum
// notice, maximum advance and, for bookings that start as pending, the
// approval cutoff (TSP §5.3).
type Window struct {
	Now        time.Time
	MinNotice  time.Duration
	MaxAdvance time.Duration
	// Hold is the response window (approval mode) or the deposit window
	// (deposit services). Zero means the booking is confirmed at once and the
	// approval cutoff does not apply.
	Hold time.Duration
	// ApprovalCutoff is the minimum time between expires_at and the start.
	ApprovalCutoff time.Duration
}

// Rejection says why a start time is not offered; empty means it is.
type Rejection string

// Rejections. Booking (S06) maps them to 422 error codes.
const (
	Accepted           Rejection = ""
	NoticeTooShort     Rejection = "notice_too_short"
	BeyondMaxAdvance   Rejection = "beyond_max_advance"
	PastApprovalCutoff Rejection = "past_approval_cutoff"
)

// Check applies the window to an appointment start.
func (w Window) Check(start time.Time) Rejection {
	if start.Before(w.Now.Add(w.MinNotice)) {
		return NoticeTooShort
	}
	if start.After(w.Now.Add(w.MaxAdvance)) {
		return BeyondMaxAdvance
	}
	if w.Hold > 0 {
		if _, ok := w.ExpiresAt(start); !ok {
			return PastApprovalCutoff
		}
	}
	return Accepted
}

// ExpiresAt returns when a pending booking for start would expire: the
// earlier of now plus the hold and start minus the approval cutoff. ok is
// false when that leaves no time to respond.
func (w Window) ExpiresAt(start time.Time) (time.Time, bool) {
	exp := w.Now.Add(w.Hold)
	if cut := start.Add(-w.ApprovalCutoff); cut.Before(exp) {
		exp = cut
	}
	return exp, exp.After(w.Now)
}

// Filter keeps the slots that pass Check.
func (w Window) Filter(slots []Slot) []Slot {
	out := make([]Slot, 0, len(slots))
	for _, s := range slots {
		if w.Check(s.Start) == Accepted {
			out = append(out, s)
		}
	}
	return out
}

// OpenSlot is a start time with every staff member free for it.
type OpenSlot struct {
	Start    time.Time
	End      time.Time
	StaffIDs []string
}

// Combine merges per-staff slots of one day into open slots ordered by start,
// each listing its staff in the order of staffIDs.
func Combine(staffIDs []string, perStaff map[string][]Slot) []OpenSlot {
	byStart := map[int64]int{}
	var out []OpenSlot
	for _, sid := range staffIDs {
		for _, s := range perStaff[sid] {
			k := s.Start.UnixNano()
			if i, ok := byStart[k]; ok {
				out[i].StaffIDs = append(out[i].StaffIDs, sid)
				continue
			}
			byStart[k] = len(out)
			out = append(out, OpenSlot{Start: s.Start, End: s.End, StaffIDs: []string{sid}})
		}
	}
	slices.SortStableFunc(out, func(a, b OpenSlot) int { return a.Start.Compare(b.Start) })
	if out == nil {
		out = []OpenSlot{}
	}
	return out
}
