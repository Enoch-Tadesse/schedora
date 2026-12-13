// Package id generates prefixed entity IDs and UUID v4 values (TSP §3.2).
package id

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
)

// Prefix is the 3-letter entity prefix of an ID.
type Prefix string

// Entity prefixes from TSP §3.2.
const (
	Attachment            Prefix = "atc"
	AttendeeProfile       Prefix = "att"
	AuditLog              Prefix = "aud"
	Booking               Prefix = "bkg"
	ScheduleBreak         Prefix = "brk"
	AdminCaseNote         Prefix = "cnt"
	Dispute               Prefix = "dsp"
	OutboxEvent           Prefix = "evt"
	PublicHoliday         Prefix = "hol"
	BookingHistory        Prefix = "hst"
	Identity              Prefix = "idn"
	Incident              Prefix = "inc"
	LedgerEntry           Prefix = "led"
	Membership            Prefix = "mbr"
	Notification          Prefix = "ntf"
	ServiceOption         Prefix = "opt"
	ProviderApplication   Prefix = "pap"
	PushAttempt           Prefix = "pat"
	PaymentClaim          Prefix = "pcl"
	PushDelivery          Prefix = "pdl"
	PolicyVersion         Prefix = "pol"
	Provider              Prefix = "prv"
	PushSubscription      Prefix = "psb"
	ReviewAppeal          Prefix = "rap"
	ReliabilityEvent      Prefix = "rel"
	Review                Prefix = "rev"
	ReviewFlag            Prefix = "rfl"
	Reminder              Prefix = "rmd"
	ReviewReply           Prefix = "rpl"
	ProviderFailureReport Prefix = "rpt"
	ScheduleRule          Prefix = "srl"
	Staff                 Prefix = "stf"
	Strike                Prefix = "stk"
	Service               Prefix = "svc"
	TimeOff               Prefix = "tof"
	User                  Prefix = "usr"
)

// crockford is the lowercase Crockford base32 alphabet (no i, l, o, u).
const crockford = "0123456789abcdefghjkmnpqrstvwxyz"

const randomChars = 20

var (
	prefixPattern = regexp.MustCompile(`^[a-z]{3}$`)
	idPattern     = regexp.MustCompile(`^[a-z]{3}_[0-9abcdefghjkmnpqrstvwxyz]{20}$`)
)

// New returns a new ID such as bkg_7m2q9x4k1c8v3h6t0r5w (100 random bits).
func New(p Prefix) string {
	if !prefixPattern.MatchString(string(p)) {
		panic(fmt.Sprintf("id: invalid prefix %q", p))
	}
	var raw [randomChars]byte
	mustRead(raw[:])
	out := make([]byte, 0, len(p)+1+randomChars)
	out = append(out, p...)
	out = append(out, '_')
	for _, b := range raw {
		// 256 is a multiple of 32, so the low 5 bits are uniform.
		out = append(out, crockford[b&31])
	}
	return string(out)
}

// Valid reports whether s is a well-formed ID with prefix p.
func Valid(p Prefix, s string) bool {
	return idPattern.MatchString(s) && s[:3] == string(p)
}

// NewUUID returns a random RFC 4122 version 4 UUID string, for tokens,
// sessions and junction rows.
func NewUUID() string {
	b := NewUUIDBytes()
	var buf [36]byte
	hex.Encode(buf[0:8], b[0:4])
	buf[8] = '-'
	hex.Encode(buf[9:13], b[4:6])
	buf[13] = '-'
	hex.Encode(buf[14:18], b[6:8])
	buf[18] = '-'
	hex.Encode(buf[19:23], b[8:10])
	buf[23] = '-'
	hex.Encode(buf[24:], b[10:])
	return string(buf[:])
}

// NewUUIDBytes returns the 16 bytes of a random version 4 UUID.
func NewUUIDBytes() [16]byte {
	var b [16]byte
	mustRead(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return b
}

func mustRead(b []byte) {
	// crypto/rand.Read never returns an error on supported platforms.
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("id: read random bytes: %v", err))
	}
}
