package surplus

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func ptrF(v float64) *float64 { return &v }
func ptrB(v bool) *bool       { return &v }

func TestEvaluatorGridExportAndHysteresis(t *testing.T) {
	cfg := DefaultConfig()
	eval := NewEvaluator(cfg)
	t0 := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	// Before any telemetry: stale fail-safe OFF.
	st := eval.Status(t0)
	if st.Surplus || !st.Stale || st.Reason != "no_data" || st.State != "OFF" {
		t.Fatalf("initial status = %+v, want OFF/stale/no_data", st)
	}

	// Exporting 300 W (< 400 W on threshold): stays OFF.
	st = eval.Update(Telemetry{GridPowerW: ptrF(-300), PVPowerW: ptrF(800)}, t0)
	if st.Surplus || st.Reason != "insufficient_surplus" {
		t.Fatalf("300W export status = %+v, want OFF/insufficient_surplus", st)
	}

	// Exporting 450 W (>= 400 W): activates immediately on first transition.
	t1 := t0.Add(15 * time.Second)
	st = eval.Update(Telemetry{GridPowerW: ptrF(-450), PVPowerW: ptrF(950)}, t1)
	if !st.Surplus || st.State != "ON" || st.Reason != "grid_export" {
		t.Fatalf("450W export status = %+v, want ON/grid_export", st)
	}

	// Dehumidifier turns on (+300 W load), export drops to 150 W: stays ON via hysteresis.
	t2 := t1.Add(15 * time.Second)
	st = eval.Update(Telemetry{GridPowerW: ptrF(-150), PVPowerW: ptrF(950)}, t2)
	if !st.Surplus || st.Reason != "hysteresis_hold" {
		t.Fatalf("150W hysteresis status = %+v, want ON/hysteresis_hold", st)
	}

	// Brief cloud: importing 50 W (within OffImportWatts=100 and OffWatts=-100): stays ON.
	t3 := t2.Add(15 * time.Second)
	st = eval.Update(Telemetry{GridPowerW: ptrF(50)}, t3)
	if !st.Surplus {
		t.Fatalf("50W import status = %+v, want ON", st)
	}

	// Heavy cloud: importing 200 W while inside MinOn (10m) hold -> held ON.
	t4 := t3.Add(15 * time.Second)
	st = eval.Update(Telemetry{GridPowerW: ptrF(200)}, t4)
	if !st.Surplus || st.Reason != "min_on_hold" || st.HoldRemainingSeconds <= 0 {
		t.Fatalf("200W inside min_on = %+v, want ON/min_on_hold with hold>0", st)
	}

	// Keep feeding telemetry up to 12:10:00 (still inside 10m MinOn from t1=12:00:15).
	now := t4
	for now.Before(t1.Add(cfg.MinOn - 15*time.Second)) {
		now = now.Add(30 * time.Second)
		st = eval.Update(Telemetry{GridPowerW: ptrF(200)}, now)
		if !st.Surplus || st.Reason != "min_on_hold" {
			t.Fatalf("at %v (inside min_on) = %+v, want ON/min_on_hold", now, st)
		}
	}
	// First tick at/after t1+MinOn transitions OFF with exact turn-off reason.
	now = t1.Add(cfg.MinOn)
	st = eval.Update(Telemetry{GridPowerW: ptrF(200)}, now)
	if st.Surplus || st.Reason != "grid_import" {
		t.Fatalf("200W at min_on expiry = %+v, want OFF/grid_import", st)
	}

	// Sun returns immediately (600 W export) while inside MinOff (5m) -> held OFF.
	offAt := now
	now = now.Add(15 * time.Second)
	st = eval.Update(Telemetry{GridPowerW: ptrF(-600)}, now)
	if st.Surplus || st.Reason != "min_off_hold" || st.HoldRemainingSeconds <= 0 {
		t.Fatalf("600W inside min_off = %+v, want OFF/min_off_hold with hold>0", st)
	}

	// Advance to offAt+MinOff while feeding telemetry.
	for now.Before(offAt.Add(cfg.MinOff - 15*time.Second)) {
		now = now.Add(30 * time.Second)
		st = eval.Update(Telemetry{GridPowerW: ptrF(-600)}, now)
	}
	now = offAt.Add(cfg.MinOff)
	st = eval.Update(Telemetry{GridPowerW: ptrF(-600)}, now)
	if !st.Surplus || st.Reason != "grid_export" {
		t.Fatalf("600W after min_off = %+v, want ON/grid_export", st)
	}
}

func TestEvaluatorBatterySoCSurplus(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinOn = 2 * time.Minute
	cfg.MinOff = 1 * time.Minute
	eval := NewEvaluator(cfg)
	now := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)

	// Battery at 60%, charging at 3000 W, grid = 0 W -> prioritize charging battery (OFF).
	st := eval.Update(Telemetry{
		GridPowerW:    ptrF(0),
		BatteryPowerW: ptrF(-3000),
		BatterySoCPct: ptrF(60),
	}, now)
	if st.Surplus {
		t.Fatalf("60%% SoC charging should stay OFF, got %+v", st)
	}

	// Forced grid charging: SoC 95%, grid importing 1500 W, battery charging 2000 W -> must stay OFF!
	now = now.Add(15 * time.Second)
	st = eval.Update(Telemetry{
		GridPowerW:    ptrF(1500),
		BatteryPowerW: ptrF(-2000),
		BatterySoCPct: ptrF(95),
	}, now)
	if st.Surplus {
		t.Fatalf("forced grid charging must not trigger surplus, got %+v", st)
	}

	// Battery at 92% (>= 90%), charging at 1200 W, grid = +15 W (minor jitter <= 50 W) -> turns ON!
	now = now.Add(15 * time.Second)
	st = eval.Update(Telemetry{
		GridPowerW:    ptrF(15),
		BatteryPowerW: ptrF(-1200),
		BatterySoCPct: ptrF(92),
	}, now)
	if !st.Surplus || st.Reason != "pv_surplus_high_soc" {
		t.Fatalf("92%% SoC PV surplus = %+v, want ON/pv_surplus_high_soc", st)
	}
	if st.SurplusWatts == nil || *st.SurplusWatts != 1185 {
		t.Fatalf("surplus_watts = %v, want 1185", st.SurplusWatts)
	}

	// Sunset: PV dies, battery discharges 600 W while SoC is still 91% -> turns OFF at MinOn expiry.
	onAt := now
	for now.Before(onAt.Add(cfg.MinOn - 30*time.Second)) {
		now = now.Add(30 * time.Second)
		st = eval.Update(Telemetry{
			GridPowerW:    ptrF(0),
			BatteryPowerW: ptrF(600),
			BatterySoCPct: ptrF(91),
		}, now)
		if !st.Surplus || st.Reason != "min_on_hold" {
			t.Fatalf("sunset inside min_on = %+v, want ON/min_on_hold", st)
		}
	}
	now = onAt.Add(cfg.MinOn)
	st = eval.Update(Telemetry{
		GridPowerW:    ptrF(0),
		BatteryPowerW: ptrF(600),
		BatterySoCPct: ptrF(91),
	}, now)
	if st.Surplus || st.Reason != "deficit" {
		t.Fatalf("sunset battery discharge = %+v, want OFF/deficit", st)
	}
}

func TestEvaluatorLowSoCTurnOffWhenNotExporting(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinOn = 0
	cfg.MinOff = 0
	eval := NewEvaluator(cfg)
	now := time.Date(2026, 7, 1, 11, 0, 0, 0, time.UTC)

	// Battery at 40%, charging at max 7000 W, exporting 1500 W -> turns ON via grid_export.
	st := eval.Update(Telemetry{
		GridPowerW:    ptrF(-1500),
		BatteryPowerW: ptrF(-7000),
		BatterySoCPct: ptrF(40),
	}, now)
	if !st.Surplus || st.Reason != "grid_export" {
		t.Fatalf("high PV export at 40%% SoC = %+v, want ON/grid_export", st)
	}

	// Export drops to 0 W while SoC is still 40% (< OffSoCPercent=80%) -> returns power to battery.
	now = now.Add(15 * time.Second)
	st = eval.Update(Telemetry{
		GridPowerW:    ptrF(0),
		BatteryPowerW: ptrF(-5000),
		BatterySoCPct: ptrF(40),
	}, now)
	if st.Surplus || st.Reason != "low_battery_soc" {
		t.Fatalf("zero export at 40%% SoC = %+v, want OFF/low_battery_soc", st)
	}
}

func TestEvaluatorBackupModeImmediateOff(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinOn = 10 * time.Minute
	eval := NewEvaluator(cfg)
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	st := eval.Update(Telemetry{GridPowerW: ptrF(-1000)}, now)
	if !st.Surplus {
		t.Fatalf("expected ON, got %+v", st)
	}

	// 5 seconds later, off-grid backup mode activates -> must turn OFF immediately despite MinOn.
	now = now.Add(5 * time.Second)
	st = eval.Update(Telemetry{GridPowerW: ptrF(-1000), BackupMode: true}, now)
	if st.Surplus || st.Reason != "backup_mode" || !st.BackupMode {
		t.Fatalf("backup mode status = %+v, want immediate OFF/backup_mode", st)
	}
}

func TestEvaluatorStaleFailSafeAndRecovery(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxAge = 60 * time.Second
	cfg.MinOn = 10 * time.Minute
	eval := NewEvaluator(cfg)
	t0 := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	st := eval.Update(Telemetry{GridPowerW: ptrF(-1000)}, t0)
	if !st.Surplus || st.Stale {
		t.Fatalf("fresh status = %+v, want ON/fresh", st)
	}

	// 61s later without updates: stale fail-safe OFF.
	st = eval.Status(t0.Add(61 * time.Second))
	if st.Surplus || !st.Stale || st.Reason != "stale_data" {
		t.Fatalf("stale status = %+v, want OFF/stale/stale_data", st)
	}

	// Recovery with low export after outage should remain cleanly OFF (not stuck in min_on_hold).
	st = eval.Update(Telemetry{GridPowerW: ptrF(200)}, t0.Add(62*time.Second))
	if st.Surplus || st.Stale || st.Reason != "insufficient_surplus" {
		t.Fatalf("recovery status = %+v, want OFF/fresh/insufficient_surplus", st)
	}
}

func TestEvaluatorSanitizesNaN(t *testing.T) {
	eval := NewEvaluator(DefaultConfig())
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	// NaN GridPowerW is invalid and ignored.
	st := eval.Update(Telemetry{GridPowerW: ptrF(math.NaN())}, now)
	if !st.Stale {
		t.Fatalf("NaN grid power should remain stale, got %+v", st)
	}

	// Valid GridPowerW with NaN PVPowerW succeeds and marshals cleanly to JSON.
	st = eval.Update(Telemetry{
		GridPowerW:               ptrF(-800),
		PVPowerW:                 ptrF(math.NaN()),
		InverterSurplusAvailable: ptrB(true),
	}, now)
	if !st.Surplus || st.PVPowerWatts != nil {
		t.Fatalf("sanitized status = %+v, want ON with nil PVPowerWatts", st)
	}
	if _, err := json.Marshal(st); err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
}

type staticProvider struct {
	st Status
}

func (p staticProvider) SurplusStatus(_ context.Context) Status { return p.st }

func TestHTTPHandler(t *testing.T) {
	w := ptrF(1250.5)
	h := NewHandler(staticProvider{st: Status{
		Surplus:      true,
		State:        "ON",
		Reason:       "grid_export",
		SurplusWatts: w,
		Stale:        false,
	}})

	// GET fresh -> 200 OK + JSON
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/surplus", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET fresh status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want application/json; charset=utf-8", ct)
	}
	var got Status
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode JSON failed: %v", err)
	}
	if !got.Surplus || got.State != "ON" || got.Reason != "grid_export" {
		t.Errorf("decoded status = %+v, want ON/grid_export", got)
	}

	// HEAD -> 200 OK with empty body
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodHead, "/surplus", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD status = %d len = %d, want 200 len 0", rec.Code, rec.Body.Len())
	}

	// POST -> 405 Method Not Allowed
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/surplus", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST status = %d, want 405", rec.Code)
	}

	// Stale -> 503 Service Unavailable with fail-safe JSON
	hStale := NewHandler(staticProvider{st: Status{
		Surplus: false,
		State:   "OFF",
		Reason:  "stale_data",
		Stale:   true,
	}})
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/surplus", nil)
	hStale.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET stale status = %d, want 503", rec.Code)
	}
	var gotStale Status
	if err := json.Unmarshal(rec.Body.Bytes(), &gotStale); err != nil {
		t.Fatalf("decode stale JSON failed: %v", err)
	}
	if gotStale.Surplus || !gotStale.Stale {
		t.Errorf("decoded stale status = %+v, want OFF/stale", gotStale)
	}
}
