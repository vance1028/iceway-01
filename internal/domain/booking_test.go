package domain

import (
	"testing"
	"time"
)

func mustParse(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse time %q: %v", s, err)
	}
	return ts
}

func TestCargoType_IsLithiumType(t *testing.T) {
	if !CargoEnergyStorage.IsLithiumType() {
		t.Error("energy storage should be lithium type")
	}
	if !CargoPowerBattery.IsLithiumType() {
		t.Error("power battery should be lithium type")
	}
	if CargoPVModule.IsLithiumType() {
		t.Error("pv module should not be lithium type")
	}
}

func TestPayDeposit_TransitionsAndIdempotent(t *testing.T) {
	at := mustParse(t, "2026-09-20T08:00:00Z")
	b := BookingApplication{ID: "b1", Status: StatusSubmitted}
	if err := b.PayDeposit(at); err != nil {
		t.Fatalf("pay deposit: %v", err)
	}
	if b.Status != StatusDepositPaid || !b.DepositPaid || b.DepositPaidAt == nil {
		t.Fatalf("unexpected booking state: %+v", b)
	}
	// idempotent: paying again is a no-op
	if err := b.PayDeposit(at.Add(time.Hour)); err != nil {
		t.Fatalf("second pay deposit: %v", err)
	}
	if b.DepositPaidAt.Format(time.RFC3339) != "2026-09-20T08:00:00Z" {
		t.Fatalf("deposit timestamp changed on idempotent call: %v", b.DepositPaidAt)
	}
}

func TestEnqueue_RequiresDeposit(t *testing.T) {
	b := BookingApplication{ID: "b1", Status: StatusSubmitted}
	if err := b.Enqueue(time.Now()); err == nil {
		t.Fatal("expected error enqueuing without deposit")
	}
	at := time.Now()
	_ = b.PayDeposit(at)
	if err := b.Enqueue(at); err != nil {
		t.Fatalf("enqueue after deposit: %v", err)
	}
	if b.Status != StatusQueued {
		t.Fatalf("status = %s, want queued", b.Status)
	}
}

func TestDeclarationReadyFor_DeadlineAndSDS(t *testing.T) {
	v := Voyage{
		SailingAt: mustParse(t, "2026-09-30T08:00:00Z"),
		CutoffAt:  mustParse(t, "2026-09-28T08:00:00Z"),
	}
	deadline := v.DeclarationDeadline() // 2026-09-23
	if deadline.Format(time.RFC3339) != "2026-09-23T08:00:00Z" {
		t.Fatalf("declaration deadline = %v, want 2026-09-23", deadline)
	}

	// missing safety data sheet
	b := BookingApplication{Declaration: Declaration{CompletedAt: mustParse(t, "2026-09-20T08:00:00Z")}}
	if err := b.DeclarationReadyFor(v); err == nil {
		t.Fatal("expected error for missing SDS")
	}

	// declaration completed after the seven-day deadline
	b.Declaration.SafetyDataSheetOK = true
	b.Declaration.CompletedAt = mustParse(t, "2026-09-25T08:00:00Z")
	if err := b.DeclarationReadyFor(v); err == nil {
		t.Fatal("expected error for late declaration")
	}

	// valid declaration
	b.Declaration.CompletedAt = mustParse(t, "2026-09-20T08:00:00Z")
	if err := b.DeclarationReadyFor(v); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestTempControlReadyFor(t *testing.T) {
	v := Voyage{
		SailingAt: mustParse(t, "2026-09-30T08:00:00Z"),
		CutoffAt:  mustParse(t, "2026-09-28T08:00:00Z"),
	}
	packing := v.PackingDeadline() // 2026-09-27T20:00:00Z
	if packing.Format(time.RFC3339) != "2026-09-27T20:00:00Z" {
		t.Fatalf("packing deadline = %v, want 2026-09-27T20:00:00Z", packing)
	}

	// not required -> always ready
	b := BookingApplication{TempControl: &TempControlPlan{Required: false}}
	if err := b.TempControlReadyFor(v); err != nil {
		t.Fatalf("non-required temp control: %v", err)
	}

	// required but not packed
	b.TempControl.Required = true
	if err := b.TempControlReadyFor(v); err == nil {
		t.Fatal("expected error for unpacked temp-controlled cargo")
	}

	// packed after deadline, no records
	late := mustParse(t, "2026-09-28T06:00:00Z")
	b.TempControl.PackedAt = &late
	if err := b.TempControlReadyFor(v); err == nil {
		t.Fatal("expected error for packing after deadline")
	}

	// packed before deadline but no records
	early := mustParse(t, "2026-09-27T10:00:00Z")
	b.TempControl.PackedAt = &early
	if err := b.TempControlReadyFor(v); err == nil {
		t.Fatal("expected error for missing temperature records")
	}

	// valid
	b.TempControl.Records = []TemperatureRecord{{At: early, Value: 18.5}}
	if err := b.TempControlReadyFor(v); err != nil {
		t.Fatalf("valid temp control: %v", err)
	}
}

func TestReclaim_OnlyFromAllocatedState(t *testing.T) {
	at := time.Now()
	// reclaiming a queued booking fails
	b := BookingApplication{ID: "b1", Status: StatusQueued}
	if err := b.Reclaim(at); err == nil {
		t.Fatal("expected error reclaiming non-allocated booking")
	}
	// reclaiming an allocated booking succeeds
	b.Status = StatusAllocated
	b.AllocatedAt = &at
	if err := b.Reclaim(at); err != nil {
		t.Fatalf("reclaim allocated: %v", err)
	}
	if b.Status != StatusReclaimed || b.AllocatedAt != nil {
		t.Fatalf("unexpected state after reclaim: %+v", b)
	}
}

func TestStateFlow_AllocateToLoaded(t *testing.T) {
	v := Voyage{
		SailingAt: mustParse(t, "2026-09-30T08:00:00Z"),
		CutoffAt:  mustParse(t, "2026-09-28T08:00:00Z"),
	}
	now := mustParse(t, "2026-09-27T08:00:00Z")
	b := BookingApplication{ID: "b1", Status: StatusAllocated}
	if err := b.ClearCustoms(now); err != nil {
		t.Fatalf("clear customs: %v", err)
	}
	if b.Status != StatusCustomsCleared {
		t.Fatalf("status = %s", b.Status)
	}
	// gather requires customs cleared (satisfied) and respects deadline
	if err := b.GatherToPort(v, now); err != nil {
		t.Fatalf("gather: %v", err)
	}
	if b.Status != StatusPortGathered {
		t.Fatalf("status = %s", b.Status)
	}
	if err := b.Load(now); err != nil {
		t.Fatalf("load: %v", err)
	}
	if b.Status != StatusLoaded {
		t.Fatalf("status = %s", b.Status)
	}
	// loading again is idempotent
	if err := b.Load(now); err != nil {
		t.Fatalf("idempotent load: %v", err)
	}
}
