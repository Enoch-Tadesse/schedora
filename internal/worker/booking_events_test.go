package worker

import (
	"slices"
	"testing"

	"github.com/schedora/schedora/internal/usecase"
)

// An event without a handler is retried for an hour and then reported as failed.
func TestRegisterNotificationHandlers_CoverEveryEvent(t *testing.T) {
	t.Parallel()
	d := NewOutboxDispatcher(nil, nil, nil)
	RegisterNotificationHandlers(d, nil)
	for _, event := range slices.Concat(usecase.BookingEvents, usecase.ReminderEvents, []string{usecase.EventNewDevice}) {
		if _, ok := d.handler(event); !ok {
			t.Errorf("no handler for %s", event)
		}
	}
}
