package app

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"arcticexpress/internal/domain"
	"arcticexpress/internal/persistence"
)

func newService(t *testing.T) (*Service, *time.Time) {
	t.Helper()
	now := time.Date(2026, 9, 25, 8, 0, 0, 0, time.UTC)
	svc := New(persistence.New())
	svc.WithClock(func() time.Time { return now })
	return svc, &now
}

// validVoyage returns a voyage whose schedule satisfies every rule.
func validVoyage(id string, quota int, lithium float64) domain.Voyage {
	return domain.Voyage{
		ID: id, ShipName: "Polaris",
		SailingAt: time.Date(2026, 9, 30, 8, 0, 0, 0, time.UTC),
		CutoffAt:  time.Date(2026, 9, 28, 8, 0, 0, 0, time.UTC),
		DGQuota:   quota, LithiumPowerLimit: lithium,
	}
}

// declaredBooking builds a booking whose declaration was completed before the
// seven-day deadline.
func declaredBooking(id, voyage string, ct domain.CargoType, value float64, slots int, power float64) domain.BookingApplication {
	return domain.BookingApplication{
		ID: id, VoyageID: voyage, Manufacturer: "MFG-" + id, BookingAgent: "Agent",
		CargoType: ct, CargoValue: value, SlotCount: slots, LithiumPower: power,
		Declaration: domain.Declaration{
			CompletedAt:       time.Date(2026, 9, 20, 8, 0, 0, 0, time.UTC),
			SafetyDataSheetOK: true,
		},
	}
}

func submitAndPay(t *testing.T, svc *Service, b domain.BookingApplication) {
	t.Helper()
	if err := svc.SubmitBooking(b); err != nil {
		t.Fatalf("submit %s: %v", b.ID, err)
	}
	if err := svc.PayDeposit(b.ID); err != nil {
		t.Fatalf("deposit %s: %v", b.ID, err)
	}
}

func statusOf(t *testing.T, svc *Service, id string) domain.BookingStatus {
	t.Helper()
	b, err := svc.GetBooking(id)
	if err != nil {
		t.Fatalf("get booking %s: %v", id, err)
	}
	return b.Status
}

func TestPayDeposit_IdempotentQueues(t *testing.T) {
	svc, _ := newService(t)
	if err := svc.CreateVoyage(validVoyage("v1", 5, 1000)); err != nil {
		t.Fatal(err)
	}
	submitAndPay(t, svc, declaredBooking("b1", "v1", domain.CargoPVModule, 100, 1, 0))
	if s := statusOf(t, svc, "b1"); s != domain.StatusQueued {
		t.Fatalf("status = %s, want queued", s)
	}
	// paying again must not error and must keep the booking queued
	if err := svc.PayDeposit("b1"); err != nil {
		t.Fatalf("idempotent deposit: %v", err)
	}
	if s := statusOf(t, svc, "b1"); s != domain.StatusQueued {
		t.Fatalf("status = %s, want queued", s)
	}
}

func TestAllocate_NoDepositExcluded(t *testing.T) {
	svc, _ := newService(t)
	if err := svc.CreateVoyage(validVoyage("v1", 5, 1000)); err != nil {
		t.Fatal(err)
	}
	b := declaredBooking("b1", "v1", domain.CargoPVModule, 100, 1, 0)
	if err := svc.SubmitBooking(b); err != nil {
		t.Fatal(err)
	}
	// no deposit paid
	res, err := svc.Allocate("v1")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Allocated) != 0 {
		t.Fatalf("expected no allocations, got %v", res.Allocated)
	}
	if s := statusOf(t, svc, "b1"); s != domain.StatusSubmitted {
		t.Fatalf("status = %s, want submitted (no deposit)", s)
	}
}

func TestAllocate_DualKeySortNoOversell(t *testing.T) {
	svc, _ := newService(t)
	if err := svc.CreateVoyage(validVoyage("v1", 2, 10000)); err != nil {
		t.Fatal(err)
	}
	t1 := time.Date(2026, 9, 19, 8, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 9, 21, 8, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 9, 22, 8, 0, 0, 0, time.UTC)
	// C has the highest value, A next, B lowest -> allocate C and A, waitlist B
	c := declaredBooking("C", "v1", domain.CargoPVModule, 1200, 1, 0)
	a := declaredBooking("A", "v1", domain.CargoPVModule, 1000, 1, 0)
	b := declaredBooking("B", "v1", domain.CargoPVModule, 800, 1, 0)
	a.Declaration.CompletedAt = t2
	b.Declaration.CompletedAt = t3
	c.Declaration.CompletedAt = t1
	for _, bk := range []domain.BookingApplication{a, b, c} {
		submitAndPay(t, svc, bk)
	}
	res, err := svc.Allocate("v1")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Allocated) != 2 || len(res.Waitlisted) != 1 {
		t.Fatalf("allocated=%v waitlisted=%v", res.Allocated, res.Waitlisted)
	}
	if res.Waitlisted[0] != "B" {
		t.Fatalf("expected B waitlisted, got %s", res.Waitlisted[0])
	}
	snap, _ := svc.Snapshot("v1")
	if snap.UsedSlots != 2 || snap.RemainingSlots != 0 {
		t.Fatalf("snapshot oversell: used=%d remaining=%d", snap.UsedSlots, snap.RemainingSlots)
	}
}

func TestAllocate_EqualValueTieBreak(t *testing.T) {
	svc, _ := newService(t)
	if err := svc.CreateVoyage(validVoyage("v1", 1, 10000)); err != nil {
		t.Fatal(err)
	}
	t1 := time.Date(2026, 9, 19, 8, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 9, 21, 8, 0, 0, 0, time.UTC)
	early := declaredBooking("early", "v1", domain.CargoPVModule, 1000, 1, 0)
	late := declaredBooking("late", "v1", domain.CargoPVModule, 1000, 1, 0)
	early.Declaration.CompletedAt = t1
	late.Declaration.CompletedAt = t2
	submitAndPay(t, svc, late)
	submitAndPay(t, svc, early)
	res, err := svc.Allocate("v1")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Allocated) != 1 || res.Allocated[0] != "early" {
		t.Fatalf("expected early to win tie, got %v", res.Allocated)
	}
	if len(res.Waitlisted) != 1 || res.Waitlisted[0] != "late" {
		t.Fatalf("expected late waitlisted, got %v", res.Waitlisted)
	}
}

func TestAllocate_LithiumLimit(t *testing.T) {
	svc, _ := newService(t)
	if err := svc.CreateVoyage(validVoyage("v1", 10, 100)); err != nil {
		t.Fatal(err)
	}
	submitAndPay(t, svc, declaredBooking("A", "v1", domain.CargoPowerBattery, 500, 1, 60))
	submitAndPay(t, svc, declaredBooking("B", "v1", domain.CargoPowerBattery, 400, 1, 50))
	res, err := svc.Allocate("v1")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Allocated) != 1 || res.Allocated[0] != "A" {
		t.Fatalf("expected A allocated, got %v", res.Allocated)
	}
	if len(res.Waitlisted) != 1 || res.Waitlisted[0] != "B" {
		t.Fatalf("expected B waitlisted on lithium limit, got %v", res.Waitlisted)
	}
	snap, _ := svc.Snapshot("v1")
	if snap.UsedLithium != 60 {
		t.Fatalf("used lithium = %v, want 60", snap.UsedLithium)
	}
}

func TestAllocate_ConcurrentNoOversell(t *testing.T) {
	svc, _ := newService(t)
	const quota = 5
	if err := svc.CreateVoyage(validVoyage("v1", quota, 100000)); err != nil {
		t.Fatal(err)
	}
	// 20 bookings competing for 5 slots
	for i := 0; i < 20; i++ {
		b := declaredBooking(bookingID(i), "v1", domain.CargoPVModule, float64(1000-i), 1, 0)
		submitAndPay(t, svc, b)
	}
	var wg sync.WaitGroup
	var calls atomic.Int64
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = svc.Allocate("v1")
			calls.Add(1)
		}()
	}
	wg.Wait()

	snap, err := svc.Snapshot("v1")
	if err != nil {
		t.Fatal(err)
	}
	if snap.UsedSlots != quota {
		t.Fatalf("oversell detected: used=%d quota=%d", snap.UsedSlots, quota)
	}
	if len(snap.Allocated) != quota {
		t.Fatalf("allocated count = %d, want %d", len(snap.Allocated), quota)
	}
	if calls.Load() != 16 {
		t.Fatalf("not all goroutines ran: %d", calls.Load())
	}
}

func bookingID(i int) string {
	const letters = "abcdefghijklmnopqrst"
	if i < len(letters) {
		return string(letters[i])
	}
	return "b" + itoa(i)
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var buf [20]byte
	pos := len(buf)
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(buf[pos:])
}

func TestRejectCustoms_ReclaimAndBackfill(t *testing.T) {
	svc, _ := newService(t)
	if err := svc.CreateVoyage(validVoyage("v1", 2, 10000)); err != nil {
		t.Fatal(err)
	}
	submitAndPay(t, svc, declaredBooking("A", "v1", domain.CargoPowerBattery, 1000, 1, 10))
	submitAndPay(t, svc, declaredBooking("B", "v1", domain.CargoPowerBattery, 800, 1, 10))
	submitAndPay(t, svc, declaredBooking("C", "v1", domain.CargoPowerBattery, 500, 1, 10))
	if _, err := svc.Allocate("v1"); err != nil {
		t.Fatal(err)
	}
	// A holds a slot; C is on the waitlist
	if err := svc.SubmitCustomsDeclaration(domain.CustomsDeclaration{ID: "cdA", BookingID: "A", Broker: "BRK"}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.RejectCustoms("cdA", "incomplete manifest")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Reclaimed) != 1 || res.Reclaimed[0] != "A" {
		t.Fatalf("reclaimed = %v, want [A]", res.Reclaimed)
	}
	if len(res.Promoted) != 1 || res.Promoted[0] != "C" {
		t.Fatalf("promoted = %v, want [C]", res.Promoted)
	}
	if len(res.Notices) != 1 || res.Notices[0].BookingID != "A" || res.Notices[0].PromotedID != "C" {
		t.Fatalf("notice = %+v", res.Notices)
	}
	if s := statusOf(t, svc, "A"); s != domain.StatusReclaimed {
		t.Fatalf("A status = %s, want reclaimed", s)
	}
	if s := statusOf(t, svc, "C"); s != domain.StatusAllocated {
		t.Fatalf("C status = %s, want allocated", s)
	}
	notices := svc.ListNotices()
	if len(notices) != 1 {
		t.Fatalf("notices = %d, want 1", len(notices))
	}
}

func TestReclaimExpiredAllocations_Backfill(t *testing.T) {
	svc, now := newService(t)
	if err := svc.CreateVoyage(validVoyage("v1", 2, 10000)); err != nil {
		t.Fatal(err)
	}
	submitAndPay(t, svc, declaredBooking("A", "v1", domain.CargoPVModule, 1000, 1, 0))
	submitAndPay(t, svc, declaredBooking("B", "v1", domain.CargoPVModule, 800, 1, 0))
	submitAndPay(t, svc, declaredBooking("C", "v1", domain.CargoPVModule, 500, 1, 0))
	if _, err := svc.Allocate("v1"); err != nil {
		t.Fatal(err)
	}
	// B gathers to port (clears customs first), A does not
	if err := svc.SubmitCustomsDeclaration(domain.CustomsDeclaration{ID: "cdB", BookingID: "B", Broker: "BRK"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ClearCustoms("cdB"); err != nil {
		t.Fatal(err)
	}
	if err := svc.GatherToPort("B"); err != nil {
		t.Fatal(err)
	}
	// advance past the gather deadline (cutoff 2026-09-28)
	*now = time.Date(2026, 9, 28, 9, 0, 0, 0, time.UTC)
	notices, err := svc.ReclaimExpiredAllocations()
	if err != nil {
		t.Fatal(err)
	}
	if len(notices) != 1 {
		t.Fatalf("notices = %d, want 1", len(notices))
	}
	if notices[0].BookingID != "A" || notices[0].PromotedID != "C" {
		t.Fatalf("notice = %+v", notices[0])
	}
	if s := statusOf(t, svc, "A"); s != domain.StatusReclaimed {
		t.Fatalf("A status = %s, want reclaimed", s)
	}
	if s := statusOf(t, svc, "B"); s != domain.StatusPortGathered {
		t.Fatalf("B status = %s, want port_gathered", s)
	}
	if s := statusOf(t, svc, "C"); s != domain.StatusAllocated {
		t.Fatalf("C status = %s, want allocated (backfill)", s)
	}
}

func TestFullFlow_AllocateClearGatherSignLoad(t *testing.T) {
	svc, now := newService(t)
	if err := svc.CreateVoyage(validVoyage("v1", 2, 10000)); err != nil {
		t.Fatal(err)
	}
	b := declaredBooking("A", "v1", domain.CargoEnergyStorage, 1000, 1, 10)
	b.TempControl = &domain.TempControlPlan{Required: true}
	submitAndPay(t, svc, b)
	if _, err := svc.Allocate("v1"); err != nil {
		t.Fatal(err)
	}
	if err := svc.SubmitCustomsDeclaration(domain.CustomsDeclaration{ID: "cdA", BookingID: "A", Broker: "BRK"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ClearCustoms("cdA"); err != nil {
		t.Fatal(err)
	}
	// gather fails: temp-controlled cargo not yet packed with records
	if err := svc.GatherToPort("A"); err == nil {
		t.Fatal("expected gather to fail without temp control packing")
	}
	// pack before packing deadline (2026-09-27T20:00:00Z) and record a measurement
	packed := time.Date(2026, 9, 26, 8, 0, 0, 0, time.UTC)
	*now = packed
	updated, _ := svc.GetBooking("A")
	updated.TempControl.PackedAt = &packed
	updated.TempControl.Records = []domain.TemperatureRecord{{At: packed, Value: 19.0}}
	if err := svc.SetTemperaturePacking("A", packed, []domain.TemperatureRecord{{At: packed, Value: 19.0}}); err != nil {
		t.Fatal(err)
	}
	if err := svc.GatherToPort("A"); err != nil {
		t.Fatalf("gather after packing: %v", err)
	}
	if err := svc.CreateLoadingPlan(domain.LoadingPlan{ID: "L1", VoyageID: "v1", PortArea: "Chuanshan", BookingIDs: []string{"A"}}); err != nil {
		t.Fatal(err)
	}
	// loading before dual signature fails
	if err := svc.LoadCargo("A", "L1"); err == nil {
		t.Fatal("expected load to fail before dual signature")
	}
	if err := svc.SignLoadingPlan("L1", domain.SignerPort); err != nil {
		t.Fatal(err)
	}
	if err := svc.SignLoadingPlan("L1", domain.SignerShipowner); err != nil {
		t.Fatal(err)
	}
	if err := svc.LoadCargo("A", "L1"); err != nil {
		t.Fatalf("load after dual sign: %v", err)
	}
	if s := statusOf(t, svc, "A"); s != domain.StatusLoaded {
		t.Fatalf("A status = %s, want loaded", s)
	}
}
