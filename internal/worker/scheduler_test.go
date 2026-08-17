package worker

import (
	"testing"
	"time"

	"arcticexpress/internal/app"
	"arcticexpress/internal/domain"
	"arcticexpress/internal/persistence"
)

func newServiceAt(now time.Time) (*app.Service, *time.Time) {
	clock := now
	svc := app.New(persistence.New())
	svc.WithClock(func() time.Time { return clock })
	return svc, &clock
}

func setupExpiredVoyage(t *testing.T, svc *app.Service) {
	t.Helper()
	v := domain.Voyage{
		ID: "v1", ShipName: "Polaris",
		SailingAt: time.Date(2026, 9, 30, 8, 0, 0, 0, time.UTC),
		CutoffAt:  time.Date(2026, 9, 28, 8, 0, 0, 0, time.UTC),
		DGQuota:   2, LithiumPowerLimit: 10000,
	}
	if err := svc.CreateVoyage(v); err != nil {
		t.Fatal(err)
	}
	mk := func(id string, value float64) domain.BookingApplication {
		return domain.BookingApplication{
			ID: id, VoyageID: "v1", Manufacturer: "M", BookingAgent: "A",
			CargoType: domain.CargoPVModule, CargoValue: value, SlotCount: 1,
			Declaration: domain.Declaration{
				CompletedAt:       time.Date(2026, 9, 20, 8, 0, 0, 0, time.UTC),
				SafetyDataSheetOK: true,
			},
		}
	}
	for _, b := range []domain.BookingApplication{mk("A", 1000), mk("B", 800), mk("C", 500)} {
		if err := svc.SubmitBooking(b); err != nil {
			t.Fatal(err)
		}
		if err := svc.PayDeposit(b.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Allocate("v1"); err != nil {
		t.Fatal(err)
	}
}

func TestScheduler_TickReclaimsExpired(t *testing.T) {
	svc, clock := newServiceAt(time.Date(2026, 9, 25, 8, 0, 0, 0, time.UTC))
	setupExpiredVoyage(t, svc)

	// B clears customs and gathers to port; A does not, so only A is reclaimed.
	if err := svc.SubmitCustomsDeclaration(domain.CustomsDeclaration{ID: "cdB", BookingID: "B", Broker: "BRK"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ClearCustoms("cdB"); err != nil {
		t.Fatal(err)
	}
	if err := svc.GatherToPort("B"); err != nil {
		t.Fatal(err)
	}
	// advance past the gather deadline (cutoff 2026-09-28) and drive a single tick
	*clock = time.Date(2026, 9, 28, 9, 0, 0, 0, time.UTC)
	sched := New(svc, time.Hour)
	sched.Tick()

	a, _ := svc.GetBooking("A")
	if a.Status != domain.StatusReclaimed {
		t.Fatalf("A status = %s, want reclaimed", a.Status)
	}
	c, _ := svc.GetBooking("C")
	if c.Status != domain.StatusAllocated {
		t.Fatalf("C status = %s, want allocated (backfill)", c.Status)
	}
	if notices := svc.ListNotices(); len(notices) != 1 {
		t.Fatalf("notices = %d, want 1", len(notices))
	}
}

func TestScheduler_StartStop(t *testing.T) {
	svc, clock := newServiceAt(time.Date(2026, 9, 25, 8, 0, 0, 0, time.UTC))
	setupExpiredVoyage(t, svc)
	// B clears customs and gathers so only A is subject to reclamation.
	if err := svc.SubmitCustomsDeclaration(domain.CustomsDeclaration{ID: "cdB", BookingID: "B", Broker: "BRK"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ClearCustoms("cdB"); err != nil {
		t.Fatal(err)
	}
	if err := svc.GatherToPort("B"); err != nil {
		t.Fatal(err)
	}
	*clock = time.Date(2026, 9, 28, 9, 0, 0, 0, time.UTC)

	sched := New(svc, 20*time.Millisecond)
	sched.Start()
	// give the loop at least one tick to run
	time.Sleep(120 * time.Millisecond)
	sched.Stop()

	// stopping twice must not panic or hang
	sched.Stop()

	a, _ := svc.GetBooking("A")
	if a.Status != domain.StatusReclaimed {
		t.Fatalf("A status = %s, want reclaimed after worker tick", a.Status)
	}
}

func TestScheduler_TickNoExpiredNoOp(t *testing.T) {
	svc, clock := newServiceAt(time.Date(2026, 9, 25, 8, 0, 0, 0, time.UTC))
	setupExpiredVoyage(t, svc)
	// clock is before the gather deadline -> sweep reclaims nothing
	sched := New(svc, time.Hour)
	sched.Tick()
	if notices := svc.ListNotices(); len(notices) != 0 {
		t.Fatalf("notices = %d, want 0 before deadline", len(notices))
	}
	_ = clock
}
