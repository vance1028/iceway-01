package domain

import (
	"fmt"
	"time"
)

// SignerType identifies the two parties whose signatures make a loading plan
// effective: the port and the shipowner.
type SignerType string

const (
	SignerPort      SignerType = "port"
	SignerShipowner SignerType = "shipowner"
)

// TemperatureNode is a measurement checkpoint assigned by the port at the
// Chuanshan port area for temperature-controlled cargo.
type TemperatureNode struct {
	ID        string
	BookingID string
	Location  string
}

// LoadingPlan is the port-confirmed stowage plan. It is only effective after
// both the port and the shipowner have signed.
type LoadingPlan struct {
	ID                string
	VoyageID          string
	PortArea          string
	PortSigned        bool
	PortSignedAt      *time.Time
	ShipownerSigned   bool
	ShipownerSignedAt *time.Time
	Effective         bool
	BookingIDs        []string
	TemperatureNodes  []TemperatureNode
}

// Validate checks the invariants of a loading plan.
func (l LoadingPlan) Validate() error {
	if l.ID == "" {
		return fmt.Errorf("loading plan id is required")
	}
	if l.VoyageID == "" {
		return fmt.Errorf("voyage id is required")
	}
	if l.PortArea == "" {
		return fmt.Errorf("port area is required")
	}
	return nil
}

// Sign records a signature. It is idempotent per signer; the plan becomes
// effective once both parties have signed.
func (l *LoadingPlan) Sign(signer SignerType, at time.Time) error {
	if l.Effective {
		return nil
	}
	switch signer {
	case SignerPort:
		if l.PortSigned {
			return nil
		}
		l.PortSigned = true
		l.PortSignedAt = ptr(at)
	case SignerShipowner:
		if l.ShipownerSigned {
			return nil
		}
		l.ShipownerSigned = true
		l.ShipownerSignedAt = ptr(at)
	default:
		return fmt.Errorf("unknown signer %q", signer)
	}
	if l.PortSigned && l.ShipownerSigned {
		l.Effective = true
	}
	return nil
}
