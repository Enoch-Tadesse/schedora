package worker

import (
	"testing"

	"github.com/schedora/schedora/internal/usecase"
)

// An event without a handler is retried for an hour and then reported as failed.
func TestRegisterBookingHandlers_CoverEveryBookingEvent(t *testing.T) {
	t.Parallel()
	d := NewOutboxDispatcher(nil, nil, nil)
	RegisterBookingHandlers(d)
	for _, event := range usecase.BookingEvents {
		if _, ok := d.handler(event); !ok {
			t.Errorf("no handler for %s", event)
		}
	}
}
