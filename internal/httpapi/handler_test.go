package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"arcticexpress/internal/app"
	"arcticexpress/internal/domain"
	"arcticexpress/internal/persistence"
)

func newHandler(t *testing.T) (http.Handler, *app.Service, *time.Time) {
	t.Helper()
	now := time.Date(2026, 9, 25, 8, 0, 0, 0, time.UTC)
	svc := app.New(persistence.New())
	svc.WithClock(func() time.Time { return now })
	return New(svc).Routes(), svc, &now
}

func doJSON(t *testing.T, h http.Handler, method, target string, body any) (int, any) {
	t.Helper()
	var r *http.Request
	if body == nil {
		r = httptest.NewRequest(method, target, nil)
	} else {
		buf, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		r = httptest.NewRequest(method, target, bytes.NewReader(buf))
	}
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func field(t *testing.T, body any, key string) any {
	t.Helper()
	m, ok := body.(map[string]any)
	if !ok {
		t.Fatalf("body is not an object: %v", body)
	}
	return m[key]
}

func createVoyageHTTP(t *testing.T, h http.Handler, id string, quota int, lithium float64) {
	code, body := doJSON(t, h, "POST", "/api/voyages", map[string]any{
		"id": id, "ship_name": "Polaris",
		"sailing_at": "2026-09-30T08:00:00Z", "cutoff_at": "2026-09-28T08:00:00Z",
		"dg_quota": quota, "lithium_power_limit": lithium,
	})
	if code != http.StatusCreated {
		t.Fatalf("create voyage: %d %v", code, body)
	}
}

func submitBookingHTTP(t *testing.T, h http.Handler, id, voyage, cargo string, value float64, power float64, declAt string) {
	code, body := doJSON(t, h, "POST", "/api/bookings", map[string]any{
		"id": id, "voyage_id": voyage, "manufacturer": "MFG", "booking_agent": "AG",
		"cargo_type": cargo, "cargo_value": value, "slot_count": 1, "lithium_power": power,
		"declaration_at": declAt, "sds_complete": true,
	})
	if code != http.StatusCreated {
		t.Fatalf("submit booking: %d %v", code, body)
	}
}

func TestHTTP_SubmitAllocateSnapshot(t *testing.T) {
	h, svc, _ := newHandler(t)
	createVoyageHTTP(t, h, "v1", 2, 10000)
	submitBookingHTTP(t, h, "A", "v1", "pv_module", 1000, 0, "2026-09-20T08:00:00Z")
	submitBookingHTTP(t, h, "B", "v1", "pv_module", 800, 0, "2026-09-20T08:00:00Z")
	submitBookingHTTP(t, h, "C", "v1", "pv_module", 500, 0, "2026-09-20T08:00:00Z")

	for _, id := range []string{"A", "B", "C"} {
		if code, _ := doJSON(t, h, "POST", "/api/bookings/"+id+"/deposit", nil); code != http.StatusOK {
			t.Fatalf("deposit %s: %d", id, code)
		}
	}
	code, body := doJSON(t, h, "POST", "/api/voyages/v1/allocate", nil)
	if code != http.StatusOK {
		t.Fatalf("allocate: %d %v", code, body)
	}
	if len(field(t, body, "allocated").([]any)) != 2 {
		t.Fatalf("allocated = %v, want 2", field(t, body, "allocated"))
	}
	if len(field(t, body, "waitlisted").([]any)) != 1 {
		t.Fatalf("waitlisted = %v, want 1", field(t, body, "waitlisted"))
	}

	code, snap := doJSON(t, h, "GET", "/api/voyages/v1/allocations", nil)
	if code != http.StatusOK {
		t.Fatalf("snapshot: %d", code)
	}
	if used, _ := field(t, snap, "used_slots").(float64); int(used) != 2 {
		t.Fatalf("used_slots = %v, want 2", field(t, snap, "used_slots"))
	}
	// verify via the service that C is waitlisted
	if s, _ := svc.GetBooking("C"); s.Status != domain.StatusWaitlisted {
		t.Fatalf("C status = %s, want waitlisted", s.Status)
	}
}

func TestHTTP_RejectCustomsBackfill(t *testing.T) {
	h, svc, _ := newHandler(t)
	createVoyageHTTP(t, h, "v1", 2, 10000)
	submitBookingHTTP(t, h, "A", "v1", "power_battery", 1000, 10, "2026-09-20T08:00:00Z")
	submitBookingHTTP(t, h, "B", "v1", "power_battery", 800, 10, "2026-09-20T08:00:00Z")
	submitBookingHTTP(t, h, "C", "v1", "power_battery", 500, 10, "2026-09-20T08:00:00Z")
	for _, id := range []string{"A", "B", "C"} {
		doJSON(t, h, "POST", "/api/bookings/"+id+"/deposit", nil)
	}
	doJSON(t, h, "POST", "/api/voyages/v1/allocate", nil)
	doJSON(t, h, "POST", "/api/customs", map[string]any{"id": "cdA", "booking_id": "A", "broker": "BRK"})
	code, body := doJSON(t, h, "POST", "/api/customs/cdA/reject?reason=bad-manifest", nil)
	if code != http.StatusOK {
		t.Fatalf("reject: %d %v", code, body)
	}
	reclaimed, _ := field(t, body, "reclaimed").([]any)
	if len(reclaimed) != 1 || reclaimed[0] != "A" {
		t.Fatalf("reclaimed = %v, want [A]", reclaimed)
	}
	promoted, _ := field(t, body, "promoted").([]any)
	if len(promoted) != 1 || promoted[0] != "C" {
		t.Fatalf("promoted = %v, want [C]", promoted)
	}
	if s, _ := svc.GetBooking("C"); s.Status != domain.StatusAllocated {
		t.Fatalf("C status = %s, want allocated", s.Status)
	}
	code, notices := doJSON(t, h, "GET", "/api/notices", nil)
	if code != http.StatusOK {
		t.Fatalf("notices: %d", code)
	}
	arr, _ := notices.([]any)
	if len(arr) != 1 {
		t.Fatalf("notices = %v, want 1", notices)
	}
}

func TestHTTP_LoadingDualSignAndLoad(t *testing.T) {
	h, svc, now := newHandler(t)
	createVoyageHTTP(t, h, "v1", 2, 10000)
	submitBookingHTTP(t, h, "A", "v1", "pv_module", 1000, 0, "2026-09-20T08:00:00Z")
	doJSON(t, h, "POST", "/api/bookings/A/deposit", nil)
	doJSON(t, h, "POST", "/api/voyages/v1/allocate", nil)
	doJSON(t, h, "POST", "/api/customs", map[string]any{"id": "cdA", "booking_id": "A", "broker": "BRK"})
	doJSON(t, h, "POST", "/api/customs/cdA/clear", nil)
	// gather (no temp control required -> succeeds)
	if code, _ := doJSON(t, h, "POST", "/api/bookings/A/gather", nil); code != http.StatusOK {
		t.Fatalf("gather: %d", code)
	}
	// create loading plan
	if code, _ := doJSON(t, h, "POST", "/api/loadings", map[string]any{
		"id": "L1", "voyage_id": "v1", "port_area": "Chuanshan", "booking_ids": []string{"A"},
	}); code != http.StatusCreated {
		t.Fatalf("create loading: %d", code)
	}
	// load before dual signature fails
	if code, _ := doJSON(t, h, "POST", "/api/bookings/A/load", map[string]any{"plan_id": "L1"}); code == http.StatusOK {
		t.Fatal("expected load to fail before dual signature")
	}
	doJSON(t, h, "POST", "/api/loadings/L1/sign", map[string]any{"signer": "port"})
	doJSON(t, h, "POST", "/api/loadings/L1/sign", map[string]any{"signer": "shipowner"})
	if code, _ := doJSON(t, h, "POST", "/api/bookings/A/load", map[string]any{"plan_id": "L1"}); code != http.StatusOK {
		t.Fatalf("load after dual sign: %d", code)
	}
	if s, _ := svc.GetBooking("A"); s.Status != domain.StatusLoaded {
		t.Fatalf("A status = %s, want loaded", s.Status)
	}
	_ = now
}

func TestHTTP_ErrorPaths(t *testing.T) {
	h, _, _ := newHandler(t)
	// unknown voyage -> 404
	if code, _ := doJSON(t, h, "GET", "/api/voyages/missing", nil); code != http.StatusNotFound {
		t.Fatalf("unknown voyage: %d, want 404", code)
	}
	// duplicate voyage -> 409
	createVoyageHTTP(t, h, "v1", 2, 10000)
	if code, _ := doJSON(t, h, "POST", "/api/voyages", map[string]any{
		"id": "v1", "ship_name": "Polaris",
		"sailing_at": "2026-09-30T08:00:00Z", "cutoff_at": "2026-09-28T08:00:00Z",
		"dg_quota": 2, "lithium_power_limit": 10000,
	}); code != http.StatusConflict {
		t.Fatalf("duplicate voyage: %d, want 409", code)
	}
	// invalid voyage body -> 400
	if code, _ := doJSON(t, h, "POST", "/api/voyages", map[string]any{
		"id": "v2", "ship_name": "Polaris", "dg_quota": 0, "lithium_power_limit": 100,
	}); code != http.StatusBadRequest {
		t.Fatalf("invalid voyage: %d, want 400", code)
	}
}
