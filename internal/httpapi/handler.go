package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"arcticexpress/internal/app"
	"arcticexpress/internal/domain"
)

// Handler exposes the booking coordination workflow over HTTP.
type Handler struct {
	svc *app.Service
}

// New constructs an HTTP handler set.
func New(svc *app.Service) *Handler { return &Handler{svc: svc} }

// Routes builds the request multiplexer. Uses the Go 1.22+ method+pattern mux.
func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/voyages", h.createVoyage)
	mux.HandleFunc("GET /api/voyages/{id}", h.getVoyage)
	mux.HandleFunc("POST /api/bookings", h.submitBooking)
	mux.HandleFunc("GET /api/bookings/{id}", h.getBooking)
	mux.HandleFunc("POST /api/bookings/{id}/deposit", h.payDeposit)
	mux.HandleFunc("POST /api/voyages/{id}/allocate", h.allocate)
	mux.HandleFunc("GET /api/voyages/{id}/allocations", h.snapshot)
	mux.HandleFunc("POST /api/customs", h.submitCustoms)
	mux.HandleFunc("POST /api/customs/{id}/clear", h.clearCustoms)
	mux.HandleFunc("POST /api/customs/{id}/reject", h.rejectCustoms)
	mux.HandleFunc("POST /api/bookings/{id}/gather", h.gatherToPort)
	mux.HandleFunc("POST /api/loadings", h.createLoading)
	mux.HandleFunc("POST /api/loadings/{id}/sign", h.signLoading)
	mux.HandleFunc("POST /api/bookings/{id}/load", h.loadCargo)
	mux.HandleFunc("POST /api/admin/reclaim", h.reclaimSweep)
	mux.HandleFunc("GET /api/notices", h.listNotices)
	return mux
}

// --- shared helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	defer r.Body.Close()
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

type errorBody struct {
	Error string `json:"error"`
}

func writeError(w http.ResponseWriter, err error) {
	writeJSON(w, statusFor(err), errorBody{Error: err.Error()})
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, app.ErrVoyageNotFound),
		errors.Is(err, app.ErrBookingNotFound),
		errors.Is(err, app.ErrCustomsNotFound),
		errors.Is(err, app.ErrLoadingNotFound):
		return http.StatusNotFound
	case errors.Is(err, app.ErrDuplicateVoyage),
		errors.Is(err, app.ErrDuplicateBooking),
		errors.Is(err, app.ErrDuplicateCustoms):
		return http.StatusConflict
	}
	return http.StatusBadRequest
}

func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339, s)
}

// --- request / response payloads ---

type createVoyageReq struct {
	ID                string  `json:"id"`
	ShipName          string  `json:"ship_name"`
	SailingAt         string  `json:"sailing_at"`
	CutoffAt          string  `json:"cutoff_at"`
	DGQuota           int     `json:"dg_quota"`
	LithiumPowerLimit float64 `json:"lithium_power_limit"`
}

type voyageResp struct {
	ID                string    `json:"id"`
	ShipName          string    `json:"ship_name"`
	SailingAt         time.Time `json:"sailing_at"`
	CutoffAt          time.Time `json:"cutoff_at"`
	DGQuota           int       `json:"dg_quota"`
	LithiumPowerLimit float64   `json:"lithium_power_limit"`
}

type temperatureRecordPayload struct {
	At    string  `json:"at"`
	Value float64 `json:"value"`
}

type tempControlPayload struct {
	Required bool                       `json:"required"`
	PackedAt string                     `json:"packed_at"`
	Records  []temperatureRecordPayload `json:"records"`
}

type submitBookingReq struct {
	ID            string              `json:"id"`
	VoyageID      string              `json:"voyage_id"`
	Manufacturer  string              `json:"manufacturer"`
	BookingAgent  string              `json:"booking_agent"`
	CargoType     string              `json:"cargo_type"`
	CargoValue    float64             `json:"cargo_value"`
	SlotCount     int                 `json:"slot_count"`
	LithiumPower  float64             `json:"lithium_power"`
	DeclarationAt string              `json:"declaration_at"`
	SDS           bool                `json:"sds_complete"`
	TempControl   *tempControlPayload `json:"temp_control"`
}

type bookingResp struct {
	ID            string              `json:"id"`
	VoyageID      string              `json:"voyage_id"`
	Manufacturer  string              `json:"manufacturer"`
	BookingAgent  string              `json:"booking_agent"`
	CargoType     string              `json:"cargo_type"`
	CargoValue    float64             `json:"cargo_value"`
	SlotCount     int                 `json:"slot_count"`
	LithiumPower  float64             `json:"lithium_power"`
	DepositPaid   bool                `json:"deposit_paid"`
	Status        string              `json:"status"`
	WaitlistRank  int                 `json:"waitlist_rank"`
	DeclarationAt time.Time           `json:"declaration_at"`
	SDS           bool                `json:"sds_complete"`
	TempControl   *tempControlPayload `json:"temp_control,omitempty"`
}

type allocationResp struct {
	VoyageID   string       `json:"voyage_id"`
	Allocated  []string     `json:"allocated"`
	Waitlisted []string     `json:"waitlisted"`
	Reclaimed  []string     `json:"reclaimed"`
	Promoted   []string     `json:"promoted"`
	Notices    []noticeResp `json:"notices"`
}

type noticeResp struct {
	ID         string    `json:"id"`
	VoyageID   string    `json:"voyage_id"`
	BookingID  string    `json:"booking_id"`
	PromotedID string    `json:"promoted_id"`
	Reason     string    `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}

type snapshotResp struct {
	VoyageID       string        `json:"voyage_id"`
	DGQuota        int           `json:"dg_quota"`
	UsedSlots      int           `json:"used_slots"`
	RemainingSlots int           `json:"remaining_slots"`
	LithiumLimit   float64       `json:"lithium_limit"`
	UsedLithium    float64       `json:"used_lithium"`
	Allocated      []bookingResp `json:"allocated"`
	Waitlisted     []bookingResp `json:"waitlisted"`
}

type submitCustomsReq struct {
	ID        string `json:"id"`
	BookingID string `json:"booking_id"`
	Broker    string `json:"broker"`
}

type createLoadingReq struct {
	ID         string   `json:"id"`
	VoyageID   string   `json:"voyage_id"`
	PortArea   string   `json:"port_area"`
	BookingIDs []string `json:"booking_ids"`
}

type signLoadingReq struct {
	Signer string `json:"signer"`
}

type loadCargoReq struct {
	PlanID string `json:"plan_id"`
}

// --- handlers ---

func (h *Handler) createVoyage(w http.ResponseWriter, r *http.Request) {
	var req createVoyageReq
	if err := readJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	sailing, err := parseTime(req.SailingAt)
	if err != nil {
		writeError(w, err)
		return
	}
	cutoff, err := parseTime(req.CutoffAt)
	if err != nil {
		writeError(w, err)
		return
	}
	v := domain.Voyage{
		ID:                req.ID,
		ShipName:          req.ShipName,
		SailingAt:         sailing,
		CutoffAt:          cutoff,
		DGQuota:           req.DGQuota,
		LithiumPowerLimit: req.LithiumPowerLimit,
	}
	if err := h.svc.CreateVoyage(v); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, voyageResp{
		ID: v.ID, ShipName: v.ShipName, SailingAt: v.SailingAt,
		CutoffAt: v.CutoffAt, DGQuota: v.DGQuota, LithiumPowerLimit: v.LithiumPowerLimit,
	})
}

func (h *Handler) getVoyage(w http.ResponseWriter, r *http.Request) {
	v, err := h.svc.GetVoyage(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, voyageResp{
		ID: v.ID, ShipName: v.ShipName, SailingAt: v.SailingAt,
		CutoffAt: v.CutoffAt, DGQuota: v.DGQuota, LithiumPowerLimit: v.LithiumPowerLimit,
	})
}

func toTempControlPayload(tc *domain.TempControlPlan) *tempControlPayload {
	if tc == nil {
		return nil
	}
	out := &tempControlPayload{Required: tc.Required}
	if tc.PackedAt != nil {
		out.PackedAt = tc.PackedAt.Format(time.RFC3339)
	}
	for _, rec := range tc.Records {
		out.Records = append(out.Records, temperatureRecordPayload{
			At: rec.At.Format(time.RFC3339), Value: rec.Value,
		})
	}
	return out
}

func toBookingResp(b domain.BookingApplication) bookingResp {
	return bookingResp{
		ID: b.ID, VoyageID: b.VoyageID, Manufacturer: b.Manufacturer,
		BookingAgent: b.BookingAgent, CargoType: string(b.CargoType),
		CargoValue: b.CargoValue, SlotCount: b.SlotCount,
		LithiumPower: b.LithiumPower, DepositPaid: b.DepositPaid,
		Status: string(b.Status), WaitlistRank: b.WaitlistRank,
		DeclarationAt: b.Declaration.CompletedAt, SDS: b.Declaration.SafetyDataSheetOK,
		TempControl: toTempControlPayload(b.TempControl),
	}
}

func (h *Handler) submitBooking(w http.ResponseWriter, r *http.Request) {
	var req submitBookingReq
	if err := readJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	declAt, err := parseTime(req.DeclarationAt)
	if err != nil {
		writeError(w, err)
		return
	}
	b := domain.BookingApplication{
		ID: req.ID, VoyageID: req.VoyageID, Manufacturer: req.Manufacturer,
		BookingAgent: req.BookingAgent, CargoType: domain.CargoType(req.CargoType),
		CargoValue: req.CargoValue, SlotCount: req.SlotCount, LithiumPower: req.LithiumPower,
		Declaration: domain.Declaration{CompletedAt: declAt, SafetyDataSheetOK: req.SDS},
	}
	if req.TempControl != nil {
		tc := &domain.TempControlPlan{Required: req.TempControl.Required}
		if req.TempControl.PackedAt != "" {
			p, err := parseTime(req.TempControl.PackedAt)
			if err != nil {
				writeError(w, err)
				return
			}
			tc.PackedAt = &p
		}
		for _, rec := range req.TempControl.Records {
			at, err := parseTime(rec.At)
			if err != nil {
				writeError(w, err)
				return
			}
			tc.Records = append(tc.Records, domain.TemperatureRecord{At: at, Value: rec.Value})
		}
		b.TempControl = tc
	}
	if err := h.svc.SubmitBooking(b); err != nil {
		writeError(w, err)
		return
	}
	saved, _ := h.svc.GetBooking(b.ID)
	writeJSON(w, http.StatusCreated, toBookingResp(saved))
}

func (h *Handler) getBooking(w http.ResponseWriter, r *http.Request) {
	b, err := h.svc.GetBooking(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toBookingResp(b))
}

func (h *Handler) payDeposit(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.PayDeposit(r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	b, _ := h.svc.GetBooking(r.PathValue("id"))
	writeJSON(w, http.StatusOK, toBookingResp(b))
}

func toNoticeResp(n domain.RescheduleNotice) noticeResp {
	return noticeResp{
		ID: n.ID, VoyageID: n.VoyageID, BookingID: n.BookingID,
		PromotedID: n.PromotedID, Reason: n.Reason, CreatedAt: n.CreatedAt,
	}
}

func toAllocationResp(res *domain.AllocationResult) allocationResp {
	out := allocationResp{
		VoyageID: res.VoyageID, Allocated: res.Allocated, Waitlisted: res.Waitlisted,
		Reclaimed: res.Reclaimed, Promoted: res.Promoted,
	}
	for _, n := range res.Notices {
		out.Notices = append(out.Notices, toNoticeResp(n))
	}
	return out
}

func (h *Handler) allocate(w http.ResponseWriter, r *http.Request) {
	res, err := h.svc.Allocate(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toAllocationResp(res))
}

func (h *Handler) snapshot(w http.ResponseWriter, r *http.Request) {
	snap, err := h.svc.Snapshot(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	resp := snapshotResp{
		VoyageID: snap.VoyageID, DGQuota: snap.DGQuota, UsedSlots: snap.UsedSlots,
		RemainingSlots: snap.RemainingSlots, LithiumLimit: snap.LithiumLimit,
		UsedLithium: snap.UsedLithium,
	}
	for _, b := range snap.Allocated {
		resp.Allocated = append(resp.Allocated, toBookingResp(b))
	}
	for _, b := range snap.Waitlisted {
		resp.Waitlisted = append(resp.Waitlisted, toBookingResp(b))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) submitCustoms(w http.ResponseWriter, r *http.Request) {
	var req submitCustomsReq
	if err := readJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	c := domain.CustomsDeclaration{ID: req.ID, BookingID: req.BookingID, Broker: req.Broker}
	if err := h.svc.SubmitCustomsDeclaration(c); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": c.ID, "status": string(domain.CustomsSubmitted)})
}

func (h *Handler) clearCustoms(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.ClearCustoms(r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": r.PathValue("id"), "status": string(domain.CustomsCleared)})
}

func (h *Handler) rejectCustoms(w http.ResponseWriter, r *http.Request) {
	reason := r.URL.Query().Get("reason")
	if reason == "" {
		reason = "unspecified"
	}
	res, err := h.svc.RejectCustoms(r.PathValue("id"), reason)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toAllocationResp(res))
}

func (h *Handler) gatherToPort(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.GatherToPort(r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": r.PathValue("id"), "status": string(domain.StatusPortGathered)})
}

func (h *Handler) createLoading(w http.ResponseWriter, r *http.Request) {
	var req createLoadingReq
	if err := readJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	l := domain.LoadingPlan{
		ID: req.ID, VoyageID: req.VoyageID, PortArea: req.PortArea, BookingIDs: req.BookingIDs,
	}
	if err := h.svc.CreateLoadingPlan(l); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": l.ID, "port_area": l.PortArea})
}

func (h *Handler) signLoading(w http.ResponseWriter, r *http.Request) {
	var req signLoadingReq
	if err := readJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	if err := h.svc.SignLoadingPlan(r.PathValue("id"), domain.SignerType(req.Signer)); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": r.PathValue("id"), "signer": req.Signer})
}

func (h *Handler) loadCargo(w http.ResponseWriter, r *http.Request) {
	var req loadCargoReq
	if err := readJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	if err := h.svc.LoadCargo(r.PathValue("id"), req.PlanID); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": r.PathValue("id"), "status": string(domain.StatusLoaded)})
}

func (h *Handler) reclaimSweep(w http.ResponseWriter, r *http.Request) {
	notices, err := h.svc.ReclaimExpiredAllocations()
	if err != nil {
		writeError(w, err)
		return
	}
	resp := struct {
		Reclaimed int          `json:"reclaimed"`
		Notices   []noticeResp `json:"notices"`
	}{Reclaimed: len(notices)}
	for _, n := range notices {
		resp.Notices = append(resp.Notices, toNoticeResp(n))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) listNotices(w http.ResponseWriter, r *http.Request) {
	notices := h.svc.ListNotices()
	out := make([]noticeResp, 0, len(notices))
	for _, n := range notices {
		out = append(out, toNoticeResp(n))
	}
	writeJSON(w, http.StatusOK, out)
}
