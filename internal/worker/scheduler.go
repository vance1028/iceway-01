package worker

import (
	"log"
	"sync"
	"time"

	"arcticexpress/internal/app"
)

// Scheduler periodically reclaims dangerous-goods slots whose holders failed to
// gather to port by the deadline, backfilling from the waitlist. This is the
// platform's failure-recovery loop.
type Scheduler struct {
	svc      *app.Service
	interval time.Duration
	stop     chan struct{}
	done     chan struct{}
	mu       sync.Mutex
	running  bool
}

// New constructs a scheduler that ticks at the given interval.
func New(svc *app.Service, interval time.Duration) *Scheduler {
	return &Scheduler{
		svc:      svc,
		interval: interval,
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
}

// Start launches the background loop. It is a no-op if already running.
func (s *Scheduler) Start() {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	s.mu.Unlock()
	go s.run()
}

func (s *Scheduler) run() {
	defer close(s.done)
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.Tick()
		}
	}
}

// Tick performs one reclaim sweep. Exposed so tests can drive a single tick
// without waiting for the interval.
func (s *Scheduler) Tick() {
	notices, err := s.svc.ReclaimExpiredAllocations()
	if err != nil {
		log.Printf("reclaim sweep failed: %v", err)
		return
	}
	for _, n := range notices {
		log.Printf("reschedule notice: voyage=%s reclaimed=%s promoted=%s reason=%s",
			n.VoyageID, n.BookingID, n.PromotedID, n.Reason)
	}
}

// Stop signals the loop to exit and waits for it to drain. Idempotent.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	s.running = false
	s.mu.Unlock()
	close(s.stop)
	<-s.done
}
