package domain

import (
	"sort"
	"time"
)

// Reclaim reasons recorded on reschedule notices.
const (
	ReasonCustomsRejected   = "customs_rejected"
	ReasonPortGatherTimeout = "port_gather_timeout"
)

// RescheduleNotice is emitted whenever a slot is reclaimed and the freed quota
// is offered to a waitlisted booking, so affected parties are notified.
type RescheduleNotice struct {
	ID         string
	VoyageID   string
	BookingID  string // the booking whose slot was reclaimed
	PromotedID string // the first waitlisted booking promoted (empty if none)
	Reason     string
	CreatedAt  time.Time
}

// AllocationResult summarises the outcome of an allocation or backfill run.
type AllocationResult struct {
	VoyageID   string
	Allocated  []string
	Waitlisted []string
	Reclaimed  []string
	Promoted   []string
	Notices    []RescheduleNotice
}

// SortByPriority orders bookings by the dual-key rule used to freeze remaining
// quota: descending cargo value, then ascending declaration completion time.
// Equal values keep their stable input order.
func SortByPriority(bs []BookingApplication) {
	sort.SliceStable(bs, func(i, j int) bool {
		if bs[i].CargoValue != bs[j].CargoValue {
			return bs[i].CargoValue > bs[j].CargoValue
		}
		return bs[i].Declaration.CompletedAt.Before(bs[j].Declaration.CompletedAt)
	})
}
