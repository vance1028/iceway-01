package persistence

import (
	"sync"
	"sync/atomic"
	"testing"

	"arcticexpress/internal/domain"
)

func TestStore_TransactionSerializes(t *testing.T) {
	s := New()
	_ = s.WithLock // sanity: method exists

	// Two transactions appending to a shared counter must never overlap.
	var inflight atomic.Int64
	var maxInflight atomic.Int64
	var wg sync.WaitGroup
	const goroutines = 50
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			s.WithLock(func(tx *Tx) {
				cur := inflight.Add(1)
				for {
					old := maxInflight.Load()
					if cur <= old || maxInflight.CompareAndSwap(old, cur) {
						break
					}
				}
				// hold the lock briefly to force contention
				tx.PutBooking(domain.BookingApplication{ID: "b"})
				inflight.Add(-1)
			})
		}(i)
	}
	wg.Wait()
	if maxInflight.Load() != 1 {
		t.Fatalf("max concurrent transactions = %d, want 1 (lock not serializing)", maxInflight.Load())
	}
}

func TestStore_BookingCRUD(t *testing.T) {
	s := New()
	s.WithLock(func(tx *Tx) {
		tx.PutVoyage(domain.Voyage{ID: "v1"})
		tx.PutBooking(domain.BookingApplication{ID: "b1", VoyageID: "v1", Status: domain.StatusQueued})
	})
	var got domain.BookingApplication
	var queued, waitlisted []domain.BookingApplication
	s.WithLock(func(tx *Tx) {
		got, _ = tx.GetBooking("b1")
		queued = tx.ListQueuedByVoyage("v1")
		waitlisted = tx.ListWaitlistedByVoyage("v1")
	})
	if got.ID != "b1" {
		t.Fatalf("get booking = %+v", got)
	}
	if len(queued) != 1 {
		t.Fatalf("queued = %d, want 1", len(queued))
	}
	if len(waitlisted) != 0 {
		t.Fatalf("waitlisted = %d, want 0", len(waitlisted))
	}
}

func TestStore_NoticesAndCustoms(t *testing.T) {
	s := New()
	s.WithLock(func(tx *Tx) {
		tx.PutCustoms(domain.CustomsDeclaration{ID: "c1", BookingID: "b1", Broker: "BRK"})
		tx.AddNotice(domain.RescheduleNotice{ID: "n1", VoyageID: "v1"})
	})
	var c domain.CustomsDeclaration
	var byBooking domain.CustomsDeclaration
	var ok bool
	var notices []domain.RescheduleNotice
	s.WithLock(func(tx *Tx) {
		c, _ = tx.GetCustoms("c1")
		byBooking, ok = tx.GetCustomsByBooking("b1")
		notices = tx.ListNotices()
	})
	if c.ID != "c1" {
		t.Fatalf("customs = %+v", c)
	}
	if !ok || byBooking.ID != "c1" {
		t.Fatalf("customs by booking lookup failed: %+v ok=%v", byBooking, ok)
	}
	if len(notices) != 1 || notices[0].ID != "n1" {
		t.Fatalf("notices = %+v", notices)
	}
}
