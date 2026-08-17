package domain

import (
	"errors"
	"fmt"
	"time"
)

// CargoType enumerates the dangerous-goods categories handled by the platform.
type CargoType string

const (
	CargoEnergyStorage CargoType = "energy_storage" // 储能柜
	CargoPowerBattery  CargoType = "power_battery"  // 动力电池
	CargoPVModule      CargoType = "pv_module"      // 光伏组件
)

// IsLithiumType reports whether the cargo contributes to the single-ship
// lithium power budget.
func (c CargoType) IsLithiumType() bool {
	return c == CargoEnergyStorage || c == CargoPowerBattery
}

// BookingStatus is the lifecycle state of a booking application.
type BookingStatus string

const (
	StatusSubmitted      BookingStatus = "submitted"       // application received
	StatusDepositPaid    BookingStatus = "deposit_paid"    // booking deposit paid
	StatusQueued         BookingStatus = "queued"          // entered allocation queue
	StatusAllocated      BookingStatus = "allocated"       // dangerous-goods slot allocated
	StatusWaitlisted     BookingStatus = "waitlisted"      // awaiting backfill
	StatusCustomsCleared BookingStatus = "customs_cleared" // customs released
	StatusPortGathered   BookingStatus = "port_gathered"   // cargo gathered to port
	StatusLoaded         BookingStatus = "loaded"          // loaded on board
	StatusReclaimed      BookingStatus = "reclaimed"       // slot reclaimed
	StatusRescheduled    BookingStatus = "rescheduled"     // moved to a later voyage
	StatusCancelled      BookingStatus = "cancelled"       // withdrawn
)

// IsAllocatedState reports whether a booking currently holds a dangerous-goods
// slot (and therefore consumes quota and lithium power).
func IsAllocatedState(s BookingStatus) bool {
	switch s {
	case StatusAllocated, StatusCustomsCleared, StatusPortGathered, StatusLoaded:
		return true
	}
	return false
}

// Declaration captures the dangerous-goods declaration attached to a booking.
type Declaration struct {
	CompletedAt       time.Time // when the declaration was finalised
	SafetyDataSheetOK bool      // safety data sheet complete and on file
}

// TemperatureRecord is a single temperature measurement kept on file.
type TemperatureRecord struct {
	At    time.Time
	Value float64
}

// TempControlPlan describes the temperature-control arrangement for a booking.
type TempControlPlan struct {
	Required bool
	PackedAt *time.Time
	Records  []TemperatureRecord
}

// BookingApplication is the aggregate root for a manufacturer's booking request
// submitted through a booking agent.
type BookingApplication struct {
	ID            string
	VoyageID      string
	Manufacturer  string
	BookingAgent  string
	CargoType     CargoType
	CargoValue    float64
	SlotCount     int
	LithiumPower  float64
	Declaration   Declaration
	TempControl   *TempControlPlan
	DepositPaid   bool
	DepositPaidAt *time.Time
	Status        BookingStatus
	AllocatedAt   *time.Time
	WaitlistRank  int
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Version       int
}

func ptr[T any](v T) *T { return &v }

// Validate checks the invariants of a booking at submission time.
func (b BookingApplication) Validate() error {
	if b.ID == "" {
		return errors.New("booking id is required")
	}
	if b.VoyageID == "" {
		return errors.New("voyage id is required")
	}
	if b.Manufacturer == "" {
		return errors.New("manufacturer is required")
	}
	if b.SlotCount <= 0 {
		return errors.New("slot count must be positive")
	}
	if b.CargoValue < 0 {
		return errors.New("cargo value must be non-negative")
	}
	if b.LithiumPower < 0 {
		return errors.New("lithium power must be non-negative")
	}
	if b.CargoType.IsLithiumType() && b.LithiumPower <= 0 {
		return fmt.Errorf("lithium-type cargo %s requires positive power", b.CargoType)
	}
	if b.CargoType == "" {
		return errors.New("cargo type is required")
	}
	return nil
}

// Normalise forces non-lithium cargo to carry zero lithium power.
func (b *BookingApplication) Normalise() {
	if !b.CargoType.IsLithiumType() {
		b.LithiumPower = 0
	}
}

// DeclarationReadyFor reports whether the declaration satisfies the
// seven-natural-day rule and the safety-data-sheet requirement for a voyage.
func (b BookingApplication) DeclarationReadyFor(v Voyage) error {
	if !b.Declaration.SafetyDataSheetOK {
		return errors.New("safety data sheet incomplete")
	}
	if b.Declaration.CompletedAt.IsZero() {
		return errors.New("declaration not completed")
	}
	if b.Declaration.CompletedAt.After(v.DeclarationDeadline()) {
		return fmt.Errorf("declaration completed at %s after deadline %s",
			b.Declaration.CompletedAt.Format(time.RFC3339),
			v.DeclarationDeadline().Format(time.RFC3339))
	}
	return nil
}

// TempControlReadyFor reports whether temperature-controlled cargo has been
// packed before the twelve-hour cut-off and retains measurement records.
func (b BookingApplication) TempControlReadyFor(v Voyage) error {
	if b.TempControl == nil || !b.TempControl.Required {
		return nil
	}
	if b.TempControl.PackedAt == nil {
		return errors.New("temperature-controlled cargo not packed")
	}
	if b.TempControl.PackedAt.After(v.PackingDeadline()) {
		return fmt.Errorf("packing at %s after deadline %s",
			b.TempControl.PackedAt.Format(time.RFC3339),
			v.PackingDeadline().Format(time.RFC3339))
	}
	if len(b.TempControl.Records) == 0 {
		return errors.New("missing temperature records")
	}
	return nil
}

// SetPacking records packing completion and temperature measurements for a
// temperature-controlled booking.
func (b *BookingApplication) SetPacking(packedAt time.Time, records []TemperatureRecord, at time.Time) {
	if b.TempControl == nil {
		b.TempControl = &TempControlPlan{}
	}
	b.TempControl.PackedAt = &packedAt
	b.TempControl.Records = records
	b.touch(at)
}

func (b *BookingApplication) touch(at time.Time) {
	b.UpdatedAt = at
	b.Version++
}

// PayDeposit transitions a submitted booking to deposit-paid. It is idempotent.
func (b *BookingApplication) PayDeposit(at time.Time) error {
	if b.DepositPaid {
		return nil
	}
	if b.Status != StatusSubmitted {
		return fmt.Errorf("cannot pay deposit from status %s", b.Status)
	}
	b.DepositPaid = true
	b.DepositPaidAt = ptr(at)
	b.Status = StatusDepositPaid
	b.touch(at)
	return nil
}

// Enqueue moves a deposit-paid booking into the allocation queue.
func (b *BookingApplication) Enqueue(at time.Time) error {
	if b.Status == StatusQueued {
		return nil
	}
	if !b.DepositPaid {
		return errors.New("deposit not paid; cannot enter allocation queue")
	}
	if b.Status != StatusDepositPaid {
		return fmt.Errorf("cannot enqueue from status %s", b.Status)
	}
	b.Status = StatusQueued
	b.touch(at)
	return nil
}

// MarkAllocated commits a slot to the booking.
func (b *BookingApplication) MarkAllocated(at time.Time) {
	b.Status = StatusAllocated
	b.AllocatedAt = ptr(at)
	b.WaitlistRank = 0
	b.touch(at)
}

// MarkWaitlisted parks the booking on the waitlist at the given rank.
func (b *BookingApplication) MarkWaitlisted(rank int, at time.Time) {
	b.Status = StatusWaitlisted
	b.WaitlistRank = rank
	b.touch(at)
}

// Promote lifts a waitlisted booking into an allocated slot.
func (b *BookingApplication) Promote(at time.Time) error {
	if b.Status != StatusWaitlisted {
		return fmt.Errorf("cannot promote from status %s", b.Status)
	}
	b.MarkAllocated(at)
	return nil
}

// ClearCustoms advances an allocated booking past customs release. Idempotent.
func (b *BookingApplication) ClearCustoms(at time.Time) error {
	switch b.Status {
	case StatusCustomsCleared, StatusPortGathered, StatusLoaded:
		return nil
	}
	if b.Status != StatusAllocated {
		return fmt.Errorf("cannot clear customs from status %s", b.Status)
	}
	b.Status = StatusCustomsCleared
	b.touch(at)
	return nil
}

// GatherToPort advances a customs-cleared booking to port-gathered, enforcing
// the temperature-control and gather-deadline rules. Idempotent.
func (b *BookingApplication) GatherToPort(v Voyage, at time.Time) error {
	if b.Status == StatusPortGathered || b.Status == StatusLoaded {
		return nil
	}
	if b.Status != StatusCustomsCleared {
		return fmt.Errorf("cannot gather to port from status %s", b.Status)
	}
	if err := b.TempControlReadyFor(v); err != nil {
		return err
	}
	if at.After(v.GatherDeadline()) {
		return fmt.Errorf("gather at %s after deadline %s",
			at.Format(time.RFC3339), v.GatherDeadline().Format(time.RFC3339))
	}
	b.Status = StatusPortGathered
	b.touch(at)
	return nil
}

// Reclaim releases the slot held by a booking that missed its obligations.
func (b *BookingApplication) Reclaim(at time.Time) error {
	if !IsAllocatedState(b.Status) {
		return fmt.Errorf("cannot reclaim from status %s", b.Status)
	}
	b.Status = StatusReclaimed
	b.AllocatedAt = nil
	b.touch(at)
	return nil
}

// Load marks the booking as loaded on board.
func (b *BookingApplication) Load(at time.Time) error {
	if b.Status == StatusLoaded {
		return nil
	}
	if b.Status != StatusPortGathered {
		return fmt.Errorf("cannot load from status %s", b.Status)
	}
	b.Status = StatusLoaded
	b.touch(at)
	return nil
}
