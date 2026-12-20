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
	cfg.OnDelay = 0
	cfg.OffDelay = 0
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
	cfg.OnDelay = 0
	cfg.OffDelay = 0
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
	cfg.OnDelay = 0
	cfg.OffDelay = 0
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
	cfg.OnDelay = 0
	cfg.OffDelay = 1 * time.Minute
	eval := NewEvaluator(cfg)
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	st := eval.Update(Telemetry{GridPowerW: ptrF(-1000)}, now)
	if !st.Surplus {
		t.Fatalf("expected ON, got %+v", st)
	}

	// 5 seconds later, off-grid backup mode activates -> must turn OFF immediately despite MinOn and OffDelay.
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
	cfg.OnDelay = 0
	cfg.OffDelay = 0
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
	cfg := DefaultConfig()
	cfg.OnDelay = 0
	eval := NewEvaluator(cfg)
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

func TestEvaluatorRejectsBatteryDischargeOvershoot(t *testing.T) {
	cfg := DefaultConfig()
	cfg.OnDelay = 0
	cfg.OffDelay = 0
	eval := NewEvaluator(cfg)
	now := time.Date(2026, 12, 17, 7, 2, 15, 0, time.UTC)

	// Nighttime load drop-off: battery discharging 592 W spills -480 W briefly into grid.
	// Net surplus is -112 W (deficit) and battery is discharging -> must NOT activate.
	st := eval.Update(Telemetry{
		GridPowerW:    ptrF(-480),
		PVPowerW:      ptrF(0.9),
		BatteryPowerW: ptrF(592),
		BatterySoCPct: ptrF(38.4),
	}, now)
	if st.Surplus || st.Reason != "insufficient_surplus" {
		t.Fatalf("battery discharge overshoot = %+v, want OFF/insufficient_surplus", st)
	}

	// Timestamp-skewed load drop-off: GridPowerW=-1580 W, BatteryPowerW=+868 W gives
	// apparent surplusW=+712 W, but battery is heavily discharging -> must NOT activate.
	now = now.Add(15 * time.Second)
	st = eval.Update(Telemetry{
		GridPowerW:    ptrF(-1580),
		PVPowerW:      ptrF(195),
		BatteryPowerW: ptrF(868),
		BatterySoCPct: ptrF(13.3),
	}, now)
	if st.Surplus || st.Reason != "insufficient_surplus" {
		t.Fatalf("skewed battery discharge overshoot = %+v, want OFF/insufficient_surplus", st)
	}

	// Minor battery idle jitter (+20 W <= 50 W) with genuine export 600 W (surplus 580 W >= 400 W) -> activates.
	now = now.Add(15 * time.Second)
	st = eval.Update(Telemetry{
		GridPowerW:    ptrF(-600),
		PVPowerW:      ptrF(900),
		BatteryPowerW: ptrF(20),
		BatterySoCPct: ptrF(100),
	}, now)
	if !st.Surplus || st.Reason != "grid_export" {
		t.Fatalf("genuine export with minor idle jitter = %+v, want ON/grid_export", st)
	}
}

func TestEvaluatorOnDelayFiltersSpikesAndPulsingLoads(t *testing.T) {
	cfg := DefaultConfig() // OnDelay = 3m, OffDelay = 1m
	eval := NewEvaluator(cfg)
	now := time.Date(2026, 12, 11, 10, 51, 0, 0, time.UTC)

	// Pulsing induction stove pattern: alternating -900 W export and +2 W import every 15s.
	for i := 0; i < 12; i++ {
		gridW := -900.0
		if i%2 == 1 {
			gridW = 2.0
		}
		st := eval.Update(Telemetry{
			GridPowerW:    ptrF(gridW),
			BatteryPowerW: ptrF(0),
			BatterySoCPct: ptrF(26),
		}, now)
		if st.Surplus {
			t.Fatalf("step %d (gridW=%v): pulsing load must not activate surplus: %+v", i, gridW, st)
		}
		if i%2 == 0 {
			if st.Reason != "on_delay" || st.DelayRemainingSeconds != 180 {
				t.Fatalf("step %d: got reason=%q delay=%d, want on_delay/180", i, st.Reason, st.DelayRemainingSeconds)
			}
		} else {
			if st.Reason != "insufficient_surplus" || st.DelayRemainingSeconds != 0 {
				t.Fatalf("step %d: got reason=%q delay=%d, want insufficient_surplus/0", i, st.Reason, st.DelayRemainingSeconds)
			}
		}
		now = now.Add(15 * time.Second)
	}

	// Brief 2m 30s export burst (< 3m OnDelay) followed by return to 0 W -> must never activate.
	for i := 0; i < 10; i++ { // 0s..135s elapsed (< 180s)
		st := eval.Update(Telemetry{
			GridPowerW:    ptrF(-750),
			BatteryPowerW: ptrF(0),
			BatterySoCPct: ptrF(50),
		}, now)
		if st.Surplus || st.Reason != "on_delay" {
			t.Fatalf("burst step %d: got %+v, want OFF/on_delay", i, st)
		}
		now = now.Add(15 * time.Second)
	}
	st := eval.Update(Telemetry{GridPowerW: ptrF(50), BatteryPowerW: ptrF(-500), BatterySoCPct: ptrF(50)}, now)
	if st.Surplus || st.Reason != "insufficient_surplus" || st.DelayRemainingSeconds != 0 {
		t.Fatalf("after burst ended: got %+v, want OFF/insufficient_surplus/delay=0", st)
	}

	// Sustained genuine export for full 3m OnDelay -> activates cleanly on the 180s mark.
	now = now.Add(15 * time.Second)
	start := now
	for elapsed := time.Duration(0); elapsed < cfg.OnDelay; elapsed += 15 * time.Second {
		ts := start.Add(elapsed)
		st = eval.Update(Telemetry{
			GridPowerW:    ptrF(-600),
			BatteryPowerW: ptrF(-1),
			BatterySoCPct: ptrF(100),
		}, ts)
		wantDelay := int((cfg.OnDelay - elapsed).Seconds())
		if st.Surplus || st.Reason != "on_delay" || st.DelayRemainingSeconds != wantDelay {
			t.Fatalf("sustained at +%v: got surplus=%v reason=%q delay=%d, want false/on_delay/%d",
				elapsed, st.Surplus, st.Reason, st.DelayRemainingSeconds, wantDelay)
		}
	}
	st = eval.Update(Telemetry{
		GridPowerW:    ptrF(-600),
		BatteryPowerW: ptrF(-1),
		BatterySoCPct: ptrF(100),
	}, start.Add(cfg.OnDelay))
	if !st.Surplus || st.State != "ON" || st.Reason != "grid_export" || st.DelayRemainingSeconds != 0 {
		t.Fatalf("at OnDelay expiry: got %+v, want ON/grid_export/delay=0", st)
	}
}

func TestEvaluatorOffDelayRidesThroughBriefBlips(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MinOn = 2 * time.Minute
	cfg.MinOff = 2 * time.Minute
	cfg.OnDelay = 1 * time.Minute
	cfg.OffDelay = 1 * time.Minute
	eval := NewEvaluator(cfg)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	// Activate after 1m OnDelay.
	for i := 0; i <= 4; i++ {
		eval.Update(Telemetry{GridPowerW: ptrF(-600), BatteryPowerW: ptrF(-2), BatterySoCPct: ptrF(100)}, now)
		now = now.Add(15 * time.Second)
	}
	// Advance past MinOn (2m) with steady surplus.
	for i := 0; i < 8; i++ {
		st := eval.Update(Telemetry{GridPowerW: ptrF(-600), BatteryPowerW: ptrF(-2), BatterySoCPct: ptrF(100)}, now)
		if !st.Surplus {
			t.Fatalf("expected steady ON, got %+v", st)
		}
		now = now.Add(15 * time.Second)
	}

	// Single 15s load spike (+1000 W grid import) -> held ON by off_delay, then recovers cleanly!
	st := eval.Update(Telemetry{GridPowerW: ptrF(1000), BatteryPowerW: ptrF(-2), BatterySoCPct: ptrF(100)}, now)
	if !st.Surplus || st.Reason != "off_delay" || st.DelayRemainingSeconds != 60 {
		t.Fatalf("brief grid import blip = %+v, want ON/off_delay/60s", st)
	}
	now = now.Add(15 * time.Second)
	st = eval.Update(Telemetry{GridPowerW: ptrF(-550), BatteryPowerW: ptrF(-2), BatterySoCPct: ptrF(100)}, now)
	if !st.Surplus || st.Reason != "grid_export" || st.DelayRemainingSeconds != 0 {
		t.Fatalf("recovery after brief blip = %+v, want ON/grid_export/0s", st)
	}

	// Real sustained cloud / grid import for full 1m OffDelay -> turns OFF at 60s.
	now = now.Add(15 * time.Second)
	cloudStart := now
	for elapsed := time.Duration(0); elapsed < cfg.OffDelay; elapsed += 15 * time.Second {
		st = eval.Update(Telemetry{GridPowerW: ptrF(300), BatteryPowerW: ptrF(0), BatterySoCPct: ptrF(100)}, cloudStart.Add(elapsed))
		if !st.Surplus || st.Reason != "off_delay" {
			t.Fatalf("cloud at +%v = %+v, want ON/off_delay", elapsed, st)
		}
	}
	st = eval.Update(Telemetry{GridPowerW: ptrF(300), BatteryPowerW: ptrF(0), BatterySoCPct: ptrF(100)}, cloudStart.Add(cfg.OffDelay))
	if st.Surplus || st.Reason != "grid_import" || st.DelayRemainingSeconds != 0 {
		t.Fatalf("cloud at OffDelay expiry = %+v, want OFF/grid_import/0s", st)
	}

	// While inside MinOff (2m), sustained surplus starts 1m before MinOff ends:
	// OnDelay (1m) elapses concurrently with MinOff so it activates right when MinOff expires.
	offAt := cloudStart.Add(cfg.OffDelay)
	for elapsed := 60 * time.Second; elapsed < cfg.MinOff; elapsed += 15 * time.Second {
		st = eval.Update(Telemetry{GridPowerW: ptrF(-700), BatteryPowerW: ptrF(-2), BatterySoCPct: ptrF(100)}, offAt.Add(elapsed))
		if st.Surplus || st.Reason != "min_off_hold" {
			t.Fatalf("during min_off at +%v = %+v, want OFF/min_off_hold", elapsed, st)
		}
	}
	st = eval.Update(Telemetry{GridPowerW: ptrF(-700), BatteryPowerW: ptrF(-2), BatterySoCPct: ptrF(100)}, offAt.Add(cfg.MinOff))
	if !st.Surplus || st.Reason != "grid_export" {
		t.Fatalf("at min_off expiry with sustained surplus = %+v, want ON/grid_export", st)
	}
}

func TestEvaluatorStaleResetsOnDelay(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxAge = 60 * time.Second
	cfg.OnDelay = 2 * time.Minute
	eval := NewEvaluator(cfg)
	t0 := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	st := eval.Update(Telemetry{GridPowerW: ptrF(-800)}, t0)
	if st.Surplus || st.Reason != "on_delay" {
		t.Fatalf("initial sample = %+v, want OFF/on_delay", st)
	}
	// Gap > MaxAge (90s) resets onPendingSince so a later spike doesn't inherit old pending start.
	st = eval.Update(Telemetry{GridPowerW: ptrF(-800)}, t0.Add(90*time.Second))
	if st.Surplus || st.Reason != "on_delay" || st.DelayRemainingSeconds != 120 {
		t.Fatalf("after stale gap = %+v, want OFF/on_delay/120s", st)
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

func TestHoldAndDelayStates(t *testing.T) {
	cfg := DefaultConfig()
	cfg.OnDelay = 3 * time.Minute
	cfg.MinOn = 10 * time.Minute
	cfg.OffDelay = 1 * time.Minute
	cfg.MinOff = 5 * time.Minute
	eval := NewEvaluator(cfg)

	t0 := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	// No data (stale): HoldNone / DelayNone.
	st := eval.Status(t0)
	if st.HoldState() != HoldNone || st.DelayState() != DelayNone {
		t.Fatalf("stale initial states = (%d,%d), want (%d,%d)", st.HoldState(), st.DelayState(), HoldNone, DelayNone)
	}

	// Below threshold -> OFF, neither hold nor delay.
	st = eval.Update(Telemetry{GridPowerW: ptrF(-100)}, t0)
	if st.HoldState() != HoldNone || st.DelayState() != DelayNone {
		t.Fatalf("idle OFF states = (%d,%d), want (%d,%d)", st.HoldState(), st.DelayState(), HoldNone, DelayNone)
	}

	// Surplus appears -> OFF, DelayOn active, HoldNone.
	now := t0.Add(30 * time.Second)
	st = eval.Update(Telemetry{GridPowerW: ptrF(-600)}, now)
	if st.Surplus || st.HoldState() != HoldNone || st.DelayState() != DelayOn || st.DelayRemainingSeconds != 180 {
		t.Fatalf("on_delay start = %+v (hold=%d, delay=%d)", st, st.HoldState(), st.DelayState())
	}

	// Advance through OnDelay (3m) keeping samples fresh -> switches ON, starts HoldMinOn, DelayNone.
	for i := 0; i < 6; i++ {
		now = now.Add(30 * time.Second)
		st = eval.Update(Telemetry{GridPowerW: ptrF(-600)}, now)
	}
	if !st.Surplus || st.HoldState() != HoldMinOn || st.DelayState() != DelayNone || st.HoldRemainingSeconds != 600 {
		t.Fatalf("just turned ON = %+v (hold=%d, delay=%d)", st, st.HoldState(), st.DelayState())
	}

	// Cloud dip during MinOn -> BOTH HoldMinOn AND DelayOff active simultaneously!
	now = now.Add(30 * time.Second)
	st = eval.Update(Telemetry{GridPowerW: ptrF(250)}, now)
	if !st.Surplus || st.HoldState() != HoldMinOn || st.DelayState() != DelayOff || st.HoldRemainingSeconds != 570 || st.DelayRemainingSeconds != 60 {
		t.Fatalf("cloud dip during min_on = %+v (hold=%d, delay=%d)", st, st.HoldState(), st.DelayState())
	}

	// Sun returns before MinOn expires -> HoldMinOn continues, DelayNone.
	now = now.Add(30 * time.Second)
	st = eval.Update(Telemetry{GridPowerW: ptrF(-600)}, now)
	if !st.Surplus || st.HoldState() != HoldMinOn || st.DelayState() != DelayNone {
		t.Fatalf("sun returns during min_on = %+v (hold=%d, delay=%d)", st, st.HoldState(), st.DelayState())
	}

	// Wait past MinOn (remaining 9m) -> HoldNone, DelayNone.
	for i := 0; i < 18; i++ {
		now = now.Add(30 * time.Second)
		st = eval.Update(Telemetry{GridPowerW: ptrF(-600)}, now)
	}
	if !st.Surplus || st.HoldState() != HoldNone || st.DelayState() != DelayNone {
		t.Fatalf("after min_on = %+v (hold=%d, delay=%d)", st, st.HoldState(), st.DelayState())
	}

	// Sustained deficit starts DelayOff (1m).
	now = now.Add(30 * time.Second)
	st = eval.Update(Telemetry{GridPowerW: ptrF(250)}, now)
	if !st.Surplus || st.HoldState() != HoldNone || st.DelayState() != DelayOff || st.DelayRemainingSeconds != 60 {
		t.Fatalf("off_delay start = %+v (hold=%d, delay=%d)", st, st.HoldState(), st.DelayState())
	}

	// After OffDelay (1m) -> switches OFF, starts HoldMinOff (5m), DelayNone.
	for i := 0; i < 2; i++ {
		now = now.Add(30 * time.Second)
		st = eval.Update(Telemetry{GridPowerW: ptrF(250)}, now)
	}
	if st.Surplus || st.HoldState() != HoldMinOff || st.DelayState() != DelayNone || st.HoldRemainingSeconds != 300 {
		t.Fatalf("just turned OFF = %+v (hold=%d, delay=%d)", st, st.HoldState(), st.DelayState())
	}

	// Sun returns during MinOff -> BOTH HoldMinOff AND DelayOn active simultaneously!
	now = now.Add(30 * time.Second)
	st = eval.Update(Telemetry{GridPowerW: ptrF(-600)}, now)
	if st.Surplus || st.HoldState() != HoldMinOff || st.DelayState() != DelayOn || st.HoldRemainingSeconds != 270 || st.DelayRemainingSeconds != 180 {
		t.Fatalf("sun returns during min_off = %+v (hold=%d, delay=%d)", st, st.HoldState(), st.DelayState())
	}
}
