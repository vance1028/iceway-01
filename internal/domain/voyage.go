package domain

import (
	"errors"
	"time"
)

// Voyage models a single sailing of a ship on the Arctic express route.
// The dispatch manager allocates dangerous-goods slots per voyage against a
// fixed dangerous-goods quota and a single-ship lithium power threshold.
type Voyage struct {
	ID                string
	ShipName          string
	SailingAt         time.Time
	CutoffAt          time.Time
	DGQuota           int     // dangerous-goods slot quota for the voyage
	LithiumPowerLimit float64 // kWh ceiling for lithium-type cargo on board
}

// DeclarationDeadline is the latest instant at which a dangerous-goods
// declaration may be completed: seven natural days before sailing.
func (v Voyage) DeclarationDeadline() time.Time {
	return v.SailingAt.AddDate(0, 0, -7)
}

// PackingDeadline is the latest instant at which temperature-controlled cargo
// may finish packing: twelve hours before cut-off.
func (v Voyage) PackingDeadline() time.Time {
	return v.CutoffAt.Add(-12 * time.Hour)
}

// GatherDeadline is the latest instant at which an allocated booking must
// gather to port before its slot is reclaimed.
func (v Voyage) GatherDeadline() time.Time {
	return v.CutoffAt
}

// Validate enforces the schedule invariants of the voyage.
func (v Voyage) Validate() error {
	if v.ID == "" {
		return errors.New("voyage id is required")
	}
	if v.ShipName == "" {
		return errors.New("ship name is required")
	}
	if v.DGQuota <= 0 {
		return errors.New("dangerous-goods quota must be positive")
	}
	if v.LithiumPowerLimit <= 0 {
		return errors.New("lithium power limit must be positive")
	}
	if v.SailingAt.IsZero() {
		return errors.New("sailing time is required")
	}
	if v.CutoffAt.IsZero() {
		return errors.New("cutoff time is required")
	}
	if !v.CutoffAt.Before(v.SailingAt) {
		return errors.New("cutoff must be before sailing")
	}
	return nil
}
