package domain

import (
	"fmt"
	"time"
)

// CustomsStatus is the lifecycle state of a customs declaration.
type CustomsStatus string

const (
	CustomsSubmitted CustomsStatus = "submitted"
	CustomsCleared   CustomsStatus = "cleared"
	CustomsRejected  CustomsStatus = "rejected"
)

// CustomsDeclaration is filed by a customs broker once a booking is allocated.
type CustomsDeclaration struct {
	ID           string
	BookingID    string
	Broker       string
	Status       CustomsStatus
	SubmittedAt  time.Time
	ClearedAt    *time.Time
	RejectedAt   *time.Time
	RejectReason string
}

// Validate checks the invariants of a customs declaration.
func (c CustomsDeclaration) Validate() error {
	if c.ID == "" {
		return fmt.Errorf("customs declaration id is required")
	}
	if c.BookingID == "" {
		return fmt.Errorf("booking id is required")
	}
	if c.Broker == "" {
		return fmt.Errorf("broker is required")
	}
	return nil
}

// Clear releases the declaration. Idempotent.
func (c *CustomsDeclaration) Clear(at time.Time) error {
	if c.Status == CustomsCleared {
		return nil
	}
	if c.Status != CustomsSubmitted {
		return fmt.Errorf("cannot clear customs from status %s", c.Status)
	}
	c.Status = CustomsCleared
	c.ClearedAt = ptr(at)
	return nil
}

// Reject rejects the declaration. Idempotent.
func (c *CustomsDeclaration) Reject(at time.Time, reason string) error {
	if c.Status == CustomsRejected {
		return nil
	}
	if c.Status != CustomsSubmitted {
		return fmt.Errorf("cannot reject customs from status %s", c.Status)
	}
	c.Status = CustomsRejected
	c.RejectedAt = ptr(at)
	c.RejectReason = reason
	return nil
}
