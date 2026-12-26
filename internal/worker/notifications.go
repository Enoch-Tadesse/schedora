package worker

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/usecase"
)

const (
	reminderBatch = 100
	pushBatch     = 100
	// pushesAtOnce bounds open connections to push services.
	pushesAtOnce = 16
)

// RegisterNotificationHandlers routes every event that people hear about.
func RegisterNotificationHandlers(d *OutboxDispatcher, n *usecase.Notifier) {
	for _, event := range usecase.BookingEvents {
		d.Register(event, n.HandleBooking)
	}
	for _, event := range usecase.ReminderEvents {
		d.Register(event, n.HandleBooking)
	}
	d.Register(usecase.EventNewDevice, n.HandleNewDevice)
	d.Register(usecase.EventApplicationDecided, n.HandleApplicationDecided)
}

// PushSender sends due push deliveries: new ones, retries and those held until
// the end of quiet hours (TSP Appendix A).
type PushSender struct {
	pusher *usecase.Pusher
	logger *slog.Logger
	poll   time.Duration
}

// NewPushSender returns the sender.
func NewPushSender(p *usecase.Pusher, logger *slog.Logger) *PushSender {
	return &PushSender{pusher: p, logger: logger, poll: DefaultPollInterval}
}

// Run sends until ctx is cancelled.
func (s *PushSender) Run(ctx context.Context) {
	for {
		n, err := s.RunOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.logger.ErrorContext(ctx, "push sending failed", "error", err)
		}
		if n == pushBatch && err == nil {
			continue
		}
		t := time.NewTimer(s.poll)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// RunOnce sends one batch and returns its size. One delivery that cannot be
// handled does not hold back the rest.
func (s *PushSender) RunOnce(ctx context.Context) (int, error) {
	ids, err := s.pusher.Claim(ctx, pushBatch)
	if err != nil {
		return 0, err
	}
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		failed error
		slots  = make(chan struct{}, pushesAtOnce)
	)
	for _, id := range ids {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if err := s.pusher.Deliver(ctx, id); err != nil {
				mu.Lock()
				failed = errors.Join(failed, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return len(ids), failed
}

// batches runs fn in worker transactions until it handles less than a batch.
func batches(ctx context.Context, db *repository.DB, size int, fn func(ctx context.Context, tx pgx.Tx) (int, error)) (int, error) {
	total := 0
	for {
		n := 0
		err := db.InTx(ctx, workerScope, func(ctx context.Context, tx pgx.Tx) (err error) {
			n, err = fn(ctx, tx)
			return err
		})
		if err != nil {
			return total, err
		}
		total += n
		if n < size {
			return total, nil
		}
	}
}

// SendReminders queues every reminder that is due (every minute).
func SendReminders(ctx context.Context, db *repository.DB) (int, error) {
	w := repository.NewOutboxWriter(db.Clock())
	return batches(ctx, db, reminderBatch, func(ctx context.Context, tx pgx.Tx) (int, error) {
		return usecase.QueueDueReminders(ctx, tx, w, reminderBatch, db.Clock().Now())
	})
}

// CheckReceipts flags reminders that no device has shown (every 5 minutes).
func CheckReceipts(ctx context.Context, db *repository.DB) (int, error) {
	w := repository.NewOutboxWriter(db.Clock())
	return batches(ctx, db, reminderBatch, func(ctx context.Context, tx pgx.Tx) (int, error) {
		return usecase.FlagUnconfirmedReminders(ctx, tx, w, reminderBatch, db.Clock().Now())
	})
}
