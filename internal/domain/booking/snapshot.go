package booking

// Snapshot is the commercial record of a booking, written once at creation and
// never changed (FR-016). JSON names are part of the stored format.
type Snapshot struct {
	ServiceName         string           `json:"service_name"`
	Sensitive           bool             `json:"sensitive"`
	Currency            string           `json:"currency"`
	PriceMinor          int64            `json:"price_minor"`
	OptionsTotalMinor   int64            `json:"options_total_minor"`
	TotalMinor          int64            `json:"total_minor"`
	DepositMinor        int64            `json:"deposit_minor"`
	DurationMinutes     int              `json:"duration_minutes"` // service plus options
	BufferBeforeMinutes int              `json:"buffer_before_minutes"`
	BufferAfterMinutes  int              `json:"buffer_after_minutes"`
	Options             []SnapshotOption `json:"options"`
	Policy              SnapshotPolicy   `json:"policy"`
	// ApprovalRequired is the booking mode at creation: the business may
	// switch modes while requests are waiting.
	ApprovalRequired bool `json:"approval_required"`
}

// SnapshotOption is one selected option.
type SnapshotOption struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	ExtraMinutes    int    `json:"extra_minutes"`
	ExtraPriceMinor int64  `json:"extra_price_minor"`
}

// SnapshotPolicy repeats the accepted policy version's terms, so a booking
// stays readable whatever happens to its provider.
type SnapshotPolicy struct {
	CancellationCutoffHours int    `json:"cancellation_cutoff_hours"`
	LateCancelConsequence   string `json:"late_cancel_consequence"`
	RescheduleLimit         int    `json:"reschedule_limit"`
	DepositType             string `json:"deposit_type"`
	DepositValue            int64  `json:"deposit_value"`
}

// Operational is where and with whom the appointment happens. Unlike the
// snapshot it is rewritten when those facts change (TSP §5.10).
type Operational struct {
	StaffName    string  `json:"staff_name"`
	ProviderName string  `json:"provider_name"`
	Lat          float64 `json:"lat"`
	Lng          float64 `json:"lng"`
	Landmark     string  `json:"landmark"`
	SubCity      string  `json:"sub_city"`
	Woreda       string  `json:"woreda,omitempty"`
	ArrivalNotes string  `json:"arrival_notes,omitempty"`
	TimeZone     string  `json:"time_zone"`
}
