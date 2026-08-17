package persistence

import (
	"sync"

	"arcticexpress/internal/domain"
)

// Store is the in-memory persistence layer. All multi-step operations run
// inside a single transaction (WithLock) so allocation, reclaim and backfill
// are atomic and cannot oversell.
type Store struct {
	mu   sync.Mutex
	data storeData
}

type storeData struct {
	voyages  map[string]domain.Voyage
	bookings map[string]domain.BookingApplication
	customs  map[string]domain.CustomsDeclaration
	loadings map[string]domain.LoadingPlan
	notices  []domain.RescheduleNotice
}

// Tx is a transaction handle. Its methods are not locked: the caller obtains
// exclusivity through Store.WithLock.
type Tx struct {
	d *storeData
}

// New constructs an empty store.
func New() *Store {
	return &Store{data: storeData{
		voyages:  make(map[string]domain.Voyage),
		bookings: make(map[string]domain.BookingApplication),
		customs:  make(map[string]domain.CustomsDeclaration),
		loadings: make(map[string]domain.LoadingPlan),
	}}
}

// WithLock runs fn while holding the store-wide write lock.
func (s *Store) WithLock(fn func(*Tx)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&Tx{d: &s.data})
}

// --- voyages ---

func (t *Tx) PutVoyage(v domain.Voyage) { t.d.voyages[v.ID] = v }

func (t *Tx) GetVoyage(id string) (domain.Voyage, bool) {
	v, ok := t.d.voyages[id]
	return v, ok
}

func (t *Tx) ListVoyages() []domain.Voyage {
	out := make([]domain.Voyage, 0, len(t.d.voyages))
	for _, v := range t.d.voyages {
		out = append(out, v)
	}
	return out
}

// --- bookings ---

func (t *Tx) PutBooking(b domain.BookingApplication) { t.d.bookings[b.ID] = b }

func (t *Tx) GetBooking(id string) (domain.BookingApplication, bool) {
	b, ok := t.d.bookings[id]
	return b, ok
}

// ListBookingsByVoyage returns every booking attached to a voyage.
func (t *Tx) ListBookingsByVoyage(voyageID string) []domain.BookingApplication {
	out := make([]domain.BookingApplication, 0)
	for _, b := range t.d.bookings {
		if b.VoyageID == voyageID {
			out = append(out, b)
		}
	}
	return out
}

// ListQueuedByVoyage returns bookings still waiting for an allocation decision.
func (t *Tx) ListQueuedByVoyage(voyageID string) []domain.BookingApplication {
	out := make([]domain.BookingApplication, 0)
	for _, b := range t.d.bookings {
		if b.VoyageID == voyageID && b.Status == domain.StatusQueued {
			out = append(out, b)
		}
	}
	return out
}

// ListWaitlistedByVoyage returns waitlisted bookings for a voyage.
func (t *Tx) ListWaitlistedByVoyage(voyageID string) []domain.BookingApplication {
	out := make([]domain.BookingApplication, 0)
	for _, b := range t.d.bookings {
		if b.VoyageID == voyageID && b.Status == domain.StatusWaitlisted {
			out = append(out, b)
		}
	}
	return out
}

// ListAllocatedByVoyage returns bookings that currently hold a slot.
func (t *Tx) ListAllocatedByVoyage(voyageID string) []domain.BookingApplication {
	out := make([]domain.BookingApplication, 0)
	for _, b := range t.d.bookings {
		if b.VoyageID == voyageID && domain.IsAllocatedState(b.Status) {
			out = append(out, b)
		}
	}
	return out
}

// --- customs ---

func (t *Tx) PutCustoms(c domain.CustomsDeclaration) { t.d.customs[c.ID] = c }

func (t *Tx) GetCustoms(id string) (domain.CustomsDeclaration, bool) {
	c, ok := t.d.customs[id]
	return c, ok
}

func (t *Tx) GetCustomsByBooking(bookingID string) (domain.CustomsDeclaration, bool) {
	for _, c := range t.d.customs {
		if c.BookingID == bookingID {
			return c, true
		}
	}
	return domain.CustomsDeclaration{}, false
}

// --- loadings ---

func (t *Tx) PutLoading(l domain.LoadingPlan) { t.d.loadings[l.ID] = l }

func (t *Tx) GetLoading(id string) (domain.LoadingPlan, bool) {
	l, ok := t.d.loadings[id]
	return l, ok
}

// --- notices ---

func (t *Tx) AddNotice(n domain.RescheduleNotice) { t.d.notices = append(t.d.notices, n) }

func (t *Tx) ListNotices() []domain.RescheduleNotice {
	out := make([]domain.RescheduleNotice, len(t.d.notices))
	copy(out, t.d.notices)
	return out
}
