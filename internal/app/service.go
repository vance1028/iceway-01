package app

import (
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"arcticexpress/internal/domain"
	"arcticexpress/internal/persistence"
)

// Sentinel errors surfaced to the HTTP layer for status mapping.
var (
	ErrVoyageNotFound   = errors.New("voyage not found")
	ErrBookingNotFound  = errors.New("booking not found")
	ErrCustomsNotFound  = errors.New("customs declaration not found")
	ErrLoadingNotFound  = errors.New("loading plan not found")
	ErrDuplicateVoyage  = errors.New("voyage already exists")
	ErrDuplicateBooking = errors.New("booking already exists")
	ErrDuplicateCustoms = errors.New("customs declaration already exists")
	ErrPlanNotEffective = errors.New("loading plan not effective")
)

// Service orchestrates the booking coordination workflow. It is safe for
// concurrent use: every public operation runs inside a store transaction.
type Service struct {
	store *persistence.Store
	now   func() time.Time
	idSeq atomic.Uint64
}

// New constructs a service backed by the given store.
func New(store *persistence.Store) *Service {
	return &Service{store: store, now: time.Now}
}

// WithClock replaces the clock used for timestamps and deadline checks. Tests
// use it to advance simulated time without sleeping.
func (s *Service) WithClock(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

func (s *Service) clock() time.Time { return s.now() }

func (s *Service) nextID(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, s.idSeq.Add(1))
}

// CreateVoyage registers a sailing with its dangerous-goods quota and lithium
// power threshold.
func (s *Service) CreateVoyage(v domain.Voyage) error {
	if err := v.Validate(); err != nil {
		return err
	}
	var err error
	s.store.WithLock(func(tx *persistence.Tx) {
		if _, ok := tx.GetVoyage(v.ID); ok {
			err = ErrDuplicateVoyage
			return
		}
		tx.PutVoyage(v)
	})
	return err
}

// GetVoyage returns a voyage by id.
func (s *Service) GetVoyage(id string) (domain.Voyage, error) {
	var (
		v  domain.Voyage
		ok bool
	)
	s.store.WithLock(func(tx *persistence.Tx) {
		v, ok = tx.GetVoyage(id)
	})
	if !ok {
		return domain.Voyage{}, ErrVoyageNotFound
	}
	return v, nil
}

// SubmitBooking accepts a manufacturer booking application from a booking agent.
func (s *Service) SubmitBooking(b domain.BookingApplication) error {
	b.Normalise()
	if err := b.Validate(); err != nil {
		return err
	}
	b.Status = domain.StatusSubmitted
	now := s.clock()
	if b.CreatedAt.IsZero() {
		b.CreatedAt = now
	}
	b.UpdatedAt = now
	b.Version = 1
	var err error
	s.store.WithLock(func(tx *persistence.Tx) {
		if _, ok := tx.GetVoyage(b.VoyageID); !ok {
			err = ErrVoyageNotFound
			return
		}
		if _, ok := tx.GetBooking(b.ID); ok {
			err = ErrDuplicateBooking
			return
		}
		tx.PutBooking(b)
	})
	return err
}

// GetBooking returns a booking by id.
func (s *Service) GetBooking(id string) (domain.BookingApplication, error) {
	var (
		b  domain.BookingApplication
		ok bool
	)
	s.store.WithLock(func(tx *persistence.Tx) {
		b, ok = tx.GetBooking(id)
	})
	if !ok {
		return domain.BookingApplication{}, ErrBookingNotFound
	}
	return b, nil
}

// PayDeposit records the booking deposit and enqueues the application. It is
// idempotent: paying twice leaves the booking queued.
func (s *Service) PayDeposit(bookingID string) error {
	now := s.clock()
	var err error
	s.store.WithLock(func(tx *persistence.Tx) {
		b, ok := tx.GetBooking(bookingID)
		if !ok {
			err = ErrBookingNotFound
			return
		}
		if err = b.PayDeposit(now); err != nil {
			return
		}
		if err = b.Enqueue(now); err != nil {
			return
		}
		tx.PutBooking(b)
	})
	return err
}

// Allocate runs the dual-key allocation for a voyage: queued applications with a
// valid declaration are ordered by descending cargo value then ascending
// declaration completion time, and quota is frozen greedily without oversell.
// Candidates that cannot fit (slot or lithium budget) are waitlisted.
func (s *Service) Allocate(voyageID string) (*domain.AllocationResult, error) {
	now := s.clock()
	result := &domain.AllocationResult{VoyageID: voyageID}
	var err error
	s.store.WithLock(func(tx *persistence.Tx) {
		v, ok := tx.GetVoyage(voyageID)
		if !ok {
			err = ErrVoyageNotFound
			return
		}
		err = s.allocateLocked(tx, v, now, result)
	})
	return result, err
}

func (s *Service) allocateLocked(tx *persistence.Tx, v domain.Voyage, now time.Time, result *domain.AllocationResult) error {
	bookings := tx.ListBookingsByVoyage(v.ID)
	usedSlots, usedLithium := 0, 0.0
	var candidates []domain.BookingApplication
	for _, b := range bookings {
		if domain.IsAllocatedState(b.Status) {
			usedSlots += b.SlotCount
			usedLithium += b.LithiumPower
		} else if b.Status == domain.StatusQueued {
			if b.DeclarationReadyFor(v) == nil {
				candidates = append(candidates, b)
			}
		}
	}
	domain.SortByPriority(candidates)

	existingWaitlisted := 0
	for _, b := range bookings {
		if b.Status == domain.StatusWaitlisted {
			existingWaitlisted++
		}
	}
	rank := existingWaitlisted
	for i := range candidates {
		c := &candidates[i]
		if usedSlots+c.SlotCount <= v.DGQuota && usedLithium+c.LithiumPower <= v.LithiumPowerLimit {
			c.MarkAllocated(now)
			usedSlots += c.SlotCount
			usedLithium += c.LithiumPower
			tx.PutBooking(*c)
			result.Allocated = append(result.Allocated, c.ID)
		} else {
			rank++
			c.MarkWaitlisted(rank, now)
			tx.PutBooking(*c)
			result.Waitlisted = append(result.Waitlisted, c.ID)
		}
	}
	return nil
}

// AllocationSnapshot summarises the current slot usage of a voyage.
type AllocationSnapshot struct {
	VoyageID       string
	DGQuota        int
	UsedSlots      int
	RemainingSlots int
	LithiumLimit   float64
	UsedLithium    float64
	Allocated      []domain.BookingApplication
	Waitlisted     []domain.BookingApplication
}

// Snapshot returns the current allocation state of a voyage.
func (s *Service) Snapshot(voyageID string) (*AllocationSnapshot, error) {
	var (
		snap AllocationSnapshot
		err  error
	)
	s.store.WithLock(func(tx *persistence.Tx) {
		v, ok := tx.GetVoyage(voyageID)
		if !ok {
			err = ErrVoyageNotFound
			return
		}
		snap = AllocationSnapshot{VoyageID: voyageID, DGQuota: v.DGQuota, LithiumLimit: v.LithiumPowerLimit}
		for _, b := range tx.ListBookingsByVoyage(voyageID) {
			if domain.IsAllocatedState(b.Status) {
				snap.UsedSlots += b.SlotCount
				snap.UsedLithium += b.LithiumPower
				snap.Allocated = append(snap.Allocated, b)
			} else if b.Status == domain.StatusWaitlisted {
				snap.Waitlisted = append(snap.Waitlisted, b)
			}
		}
		snap.RemainingSlots = v.DGQuota - snap.UsedSlots
	})
	if err != nil {
		return nil, err
	}
	return &snap, nil
}

// SubmitCustomsDeclaration files a broker declaration for an allocated booking.
func (s *Service) SubmitCustomsDeclaration(c domain.CustomsDeclaration) error {
	if err := c.Validate(); err != nil {
		return err
	}
	now := s.clock()
	c.Status = domain.CustomsSubmitted
	if c.SubmittedAt.IsZero() {
		c.SubmittedAt = now
	}
	var err error
	s.store.WithLock(func(tx *persistence.Tx) {
		b, ok := tx.GetBooking(c.BookingID)
		if !ok {
			err = ErrBookingNotFound
			return
		}
		if !domain.IsAllocatedState(b.Status) {
			err = fmt.Errorf("cannot file customs: booking %s not allocated", b.Status)
			return
		}
		if _, ok := tx.GetCustomsByBooking(c.BookingID); ok {
			err = ErrDuplicateCustoms
			return
		}
		tx.PutCustoms(c)
	})
	return err
}

// ClearCustoms releases a declaration and advances the booking.
func (s *Service) ClearCustoms(declarationID string) error {
	now := s.clock()
	var err error
	s.store.WithLock(func(tx *persistence.Tx) {
		c, ok := tx.GetCustoms(declarationID)
		if !ok {
			err = ErrCustomsNotFound
			return
		}
		if err = c.Clear(now); err != nil {
			return
		}
		tx.PutCustoms(c)
		b, ok := tx.GetBooking(c.BookingID)
		if !ok {
			err = ErrBookingNotFound
			return
		}
		if err = b.ClearCustoms(now); err != nil {
			return
		}
		tx.PutBooking(b)
	})
	return err
}

// RejectCustoms rejects a declaration, reclaims the slot and backfills from
// the waitlist, emitting a reschedule notice to affected parties.
func (s *Service) RejectCustoms(declarationID, reason string) (*domain.AllocationResult, error) {
	now := s.clock()
	result := &domain.AllocationResult{}
	var err error
	s.store.WithLock(func(tx *persistence.Tx) {
		c, ok := tx.GetCustoms(declarationID)
		if !ok {
			err = ErrCustomsNotFound
			return
		}
		if err = c.Reject(now, reason); err != nil {
			return
		}
		tx.PutCustoms(c)
		b, ok := tx.GetBooking(c.BookingID)
		if !ok {
			err = ErrBookingNotFound
			return
		}
		err = s.reclaimAndBackfillLocked(tx, b, domain.ReasonCustomsRejected, now, result)
	})
	return result, err
}

// GatherToPort moves a customs-cleared booking to the port, enforcing the
// temperature-control and gather-deadline rules.
func (s *Service) GatherToPort(bookingID string) error {
	now := s.clock()
	var err error
	s.store.WithLock(func(tx *persistence.Tx) {
		b, ok := tx.GetBooking(bookingID)
		if !ok {
			err = ErrBookingNotFound
			return
		}
		v, ok := tx.GetVoyage(b.VoyageID)
		if !ok {
			err = ErrVoyageNotFound
			return
		}
		if err = b.GatherToPort(v, now); err != nil {
			return
		}
		tx.PutBooking(b)
	})
	return err
}

// SetTemperaturePacking records packing completion and measurement records for
// a temperature-controlled booking. The port uses it to confirm packing at a
// Chuanshan temperature node so the twelve-hour cut-off rule can be enforced.
func (s *Service) SetTemperaturePacking(bookingID string, packedAt time.Time, records []domain.TemperatureRecord) error {
	var err error
	s.store.WithLock(func(tx *persistence.Tx) {
		b, ok := tx.GetBooking(bookingID)
		if !ok {
			err = ErrBookingNotFound
			return
		}
		if b.TempControl == nil {
			b.TempControl = &domain.TempControlPlan{}
		}
		b.SetPacking(packedAt, records, s.clock())
		tx.PutBooking(b)
	})
	return err
}

// CreateLoadingPlan registers a port stowage plan.
func (s *Service) CreateLoadingPlan(l domain.LoadingPlan) error {
	if err := l.Validate(); err != nil {
		return err
	}
	var err error
	s.store.WithLock(func(tx *persistence.Tx) {
		if _, ok := tx.GetVoyage(l.VoyageID); !ok {
			err = ErrVoyageNotFound
			return
		}
		if _, ok := tx.GetLoading(l.ID); ok {
			err = errors.New("loading plan already exists")
			return
		}
		tx.PutLoading(l)
	})
	return err
}

// SignLoadingPlan applies a port or shipowner signature. The plan becomes
// effective once both have signed.
func (s *Service) SignLoadingPlan(planID string, signer domain.SignerType) error {
	now := s.clock()
	var err error
	s.store.WithLock(func(tx *persistence.Tx) {
		l, ok := tx.GetLoading(planID)
		if !ok {
			err = ErrLoadingNotFound
			return
		}
		if err = l.Sign(signer, now); err != nil {
			return
		}
		tx.PutLoading(l)
	})
	return err
}

// LoadCargo loads a port-gathered booking onto an effective stowage plan.
func (s *Service) LoadCargo(bookingID, planID string) error {
	now := s.clock()
	var err error
	s.store.WithLock(func(tx *persistence.Tx) {
		b, ok := tx.GetBooking(bookingID)
		if !ok {
			err = ErrBookingNotFound
			return
		}
		l, ok := tx.GetLoading(planID)
		if !ok {
			err = ErrLoadingNotFound
			return
		}
		if !l.Effective {
			err = ErrPlanNotEffective
			return
		}
		if err = b.Load(now); err != nil {
			return
		}
		tx.PutBooking(b)
	})
	return err
}

// reclaimAndBackfillLocked reclaims a booking's slot and offers the freed quota
// to waitlisted bookings in dual-key priority order. It appends a reschedule
// notice describing the affected parties. Must be called within a transaction.
func (s *Service) reclaimAndBackfillLocked(tx *persistence.Tx, b domain.BookingApplication, reason string, now time.Time, result *domain.AllocationResult) error {
	v, ok := tx.GetVoyage(b.VoyageID)
	if !ok {
		return ErrVoyageNotFound
	}
	if !domain.IsAllocatedState(b.Status) {
		// nothing to reclaim (e.g. already reclaimed); still emit a notice
		return nil
	}
	if err := b.Reclaim(now); err != nil {
		return err
	}
	tx.PutBooking(b)
	result.Reclaimed = append(result.Reclaimed, b.ID)

	usedSlots, usedLithium := 0, 0.0
	for _, bb := range tx.ListBookingsByVoyage(b.VoyageID) {
		if domain.IsAllocatedState(bb.Status) {
			usedSlots += bb.SlotCount
			usedLithium += bb.LithiumPower
		}
	}

	waitlisted := tx.ListWaitlistedByVoyage(b.VoyageID)
	domain.SortByPriority(waitlisted)

	promotedFirst := ""
	for i := range waitlisted {
		c := &waitlisted[i]
		if usedSlots+c.SlotCount <= v.DGQuota && usedLithium+c.LithiumPower <= v.LithiumPowerLimit {
			if err := c.Promote(now); err != nil {
				return err
			}
			usedSlots += c.SlotCount
			usedLithium += c.LithiumPower
			tx.PutBooking(*c)
			result.Promoted = append(result.Promoted, c.ID)
			if promotedFirst == "" {
				promotedFirst = c.ID
			}
		}
	}

	notice := domain.RescheduleNotice{
		ID:         s.nextID("notice"),
		VoyageID:   b.VoyageID,
		BookingID:  b.ID,
		PromotedID: promotedFirst,
		Reason:     reason,
		CreatedAt:  now,
	}
	tx.AddNotice(notice)
	result.Notices = append(result.Notices, notice)
	return nil
}

// ReclaimExpiredAllocations is the background recovery sweep: any allocated
// booking that has not gathered to port by the gather deadline is reclaimed and
// its slot is backfilled from the waitlist.
func (s *Service) ReclaimExpiredAllocations() ([]domain.RescheduleNotice, error) {
	now := s.clock()
	var (
		notices []domain.RescheduleNotice
		err     error
	)
	s.store.WithLock(func(tx *persistence.Tx) {
		for _, v := range tx.ListVoyages() {
			deadline := v.GatherDeadline()
			if now.Before(deadline) {
				continue
			}
			// snapshot holders so promotions during the sweep do not get
			// reclaimed again in the same pass.
			holders := tx.ListAllocatedByVoyage(v.ID)
			for _, b := range holders {
				if b.Status != domain.StatusAllocated && b.Status != domain.StatusCustomsCleared {
					continue
				}
				res := &domain.AllocationResult{VoyageID: v.ID}
				if rerr := s.reclaimAndBackfillLocked(tx, b, domain.ReasonPortGatherTimeout, now, res); rerr != nil {
					err = rerr
					return
				}
				notices = append(notices, res.Notices...)
			}
		}
	})
	return notices, err
}

// ListNotices returns all reschedule notices, oldest first.
func (s *Service) ListNotices() []domain.RescheduleNotice {
	var out []domain.RescheduleNotice
	s.store.WithLock(func(tx *persistence.Tx) {
		out = tx.ListNotices()
	})
	return out
}
