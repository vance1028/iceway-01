package domain

import (
	"testing"
	"time"
)

func TestSortByPriority_DualKey(t *testing.T) {
	t1 := mustParse(t, "2026-09-20T08:00:00Z")
	t2 := mustParse(t, "2026-09-21T08:00:00Z")
	t3 := mustParse(t, "2026-09-22T08:00:00Z")
	bs := []BookingApplication{
		{ID: "low_late", CargoValue: 100, Declaration: Declaration{CompletedAt: t3}},
		{ID: "high_late", CargoValue: 500, Declaration: Declaration{CompletedAt: t2}},
		{ID: "high_early", CargoValue: 500, Declaration: Declaration{CompletedAt: t1}},
		{ID: "mid", CargoValue: 300, Declaration: Declaration{CompletedAt: t1}},
	}
	SortByPriority(bs)
	want := []string{"high_early", "high_late", "mid", "low_late"}
	for i, w := range want {
		if bs[i].ID != w {
			t.Fatalf("position %d = %s, want %s (full order: %v)", i, bs[i].ID, w, ids(bs))
		}
	}
}

func ids(bs []BookingApplication) []string {
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = b.ID
	}
	return out
}

func TestVoyage_Validate(t *testing.T) {
	cases := []struct {
		name    string
		v       Voyage
		wantErr bool
	}{
		{"valid", Voyage{ID: "v1", ShipName: "Polaris",
			SailingAt: mustParse(t, "2026-09-30T08:00:00Z"),
			CutoffAt:  mustParse(t, "2026-09-28T08:00:00Z"),
			DGQuota:   10, LithiumPowerLimit: 5000}, false},
		{"zero quota", Voyage{ID: "v1", ShipName: "Polaris",
			SailingAt: mustParse(t, "2026-09-30T08:00:00Z"),
			CutoffAt:  mustParse(t, "2026-09-28T08:00:00Z"),
			DGQuota:   0, LithiumPowerLimit: 5000}, true},
		{"cutoff after sailing", Voyage{ID: "v1", ShipName: "Polaris",
			SailingAt: mustParse(t, "2026-09-28T08:00:00Z"),
			CutoffAt:  mustParse(t, "2026-09-30T08:00:00Z"),
			DGQuota:   10, LithiumPowerLimit: 5000}, true},
		{"missing id", Voyage{ShipName: "Polaris",
			SailingAt: mustParse(t, "2026-09-30T08:00:00Z"),
			CutoffAt:  mustParse(t, "2026-09-28T08:00:00Z"),
			DGQuota:   10, LithiumPowerLimit: 5000}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.v.Validate()
			if tc.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestLoadingPlan_DualSignEffective(t *testing.T) {
	at := mustParse(t, "2026-09-27T08:00:00Z")
	l := LoadingPlan{ID: "l1", VoyageID: "v1", PortArea: "Chuanshan"}
	if l.Effective {
		t.Fatal("plan should not be effective before signing")
	}
	if err := l.Sign(SignerType("bogus"), at); err == nil {
		t.Fatal("expected error for unknown signer")
	}
	if err := l.Sign(SignerPort, at); err != nil {
		t.Fatalf("port sign: %v", err)
	}
	if l.Effective {
		t.Fatal("plan should not be effective after single signature")
	}
	// idempotent port sign
	if err := l.Sign(SignerPort, at.Add(time.Hour)); err != nil {
		t.Fatalf("idempotent port sign: %v", err)
	}
	if err := l.Sign(SignerShipowner, at.Add(time.Minute)); err != nil {
		t.Fatalf("shipowner sign: %v", err)
	}
	if !l.Effective {
		t.Fatal("plan should be effective after dual signature")
	}
	if err := l.Sign(SignerShipowner, at.Add(2*time.Hour)); err != nil {
		t.Fatalf("idempotent shipowner sign: %v", err)
	}
}

func TestCustoms_ClearAndReject(t *testing.T) {
	at := mustParse(t, "2026-09-27T08:00:00Z")
	c := CustomsDeclaration{ID: "c1", BookingID: "b1", Broker: "ACME", Status: CustomsSubmitted}
	if err := c.Clear(at); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if c.Status != CustomsCleared {
		t.Fatalf("status = %s", c.Status)
	}
	// cannot reject after clearing
	if err := c.Reject(at, "x"); err == nil {
		t.Fatal("expected error rejecting cleared declaration")
	}

	c2 := CustomsDeclaration{ID: "c2", BookingID: "b2", Broker: "ACME", Status: CustomsSubmitted}
	if err := c2.Reject(at, "incomplete docs"); err != nil {
		t.Fatalf("reject: %v", err)
	}
	if c2.Status != CustomsRejected || c2.RejectReason != "incomplete docs" {
		t.Fatalf("unexpected reject state: %+v", c2)
	}
	// idempotent reject
	if err := c2.Reject(at, "again"); err != nil {
		t.Fatalf("idempotent reject: %v", err)
	}
	if c2.RejectReason != "incomplete docs" {
		t.Fatalf("reject reason changed: %s", c2.RejectReason)
	}
}
