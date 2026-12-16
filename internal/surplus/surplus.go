package surplus

import (
	"math"
	"sync"
	"time"
)

// Config controls how PV surplus energy availability is computed.
type Config struct {
	// OnWatts is the minimum surplus power (W) required to activate surplus.
	OnWatts float64
	// OffWatts is the net surplus power (W) below which surplus deactivates.
	// Typically negative (e.g. -100 W) to provide hysteresis and ride through brief dips.
	OffWatts float64
	// OffImportWatts is the grid import power (W) above which surplus deactivates.
	OffImportWatts float64
	// OnSoCPercent is the minimum battery SoC (%) required to treat battery-charging PV
	// excess as surplus. Values > 100 require active grid export only.
	OnSoCPercent float64
	// OffSoCPercent is the battery SoC (%) below which surplus deactivates when not
	// actively exporting to the grid.
	OffSoCPercent float64
	// MinOn is the minimum duration surplus stays ON once activated (compressor protection).
	MinOn time.Duration
	// MinOff is the minimum duration surplus stays OFF once deactivated.
	MinOff time.Duration
	// MaxAge is the maximum age of cached telemetry before it is considered stale.
	MaxAge time.Duration
}

// DefaultConfig returns sensible defaults for a typical 250-400 W dehumidifier
// paired with a Fronius GEN24 hybrid inverter and BYD battery.
func DefaultConfig() Config {
	return Config{
		OnWatts:        400,
		OffWatts:       -100,
		OffImportWatts: 100,
		OnSoCPercent:   90,
		OffSoCPercent:  80,
		MinOn:          10 * time.Minute,
		MinOff:         5 * time.Minute,
		MaxAge:         60 * time.Second,
	}
}

// maxGridImportForBatterySurplus allows minor GEN24 Smart Meter control jitter
// around 0 W while charging the battery from PV.
const maxGridImportForBatterySurplus = 50.0

// Telemetry holds the latest inverter/meter/battery snapshot needed to decide surplus.
type Telemetry struct {
	// GridPowerW uses Fronius sign convention: positive = importing, negative = exporting.
	GridPowerW *float64
	// PVPowerW is total PV generation in Watts (>= 0).
	PVPowerW *float64
	// LoadPowerW is household load in Watts (>= 0).
	LoadPowerW *float64
	// BatteryPowerW uses Fronius sign convention: positive = discharging, negative = charging.
	BatteryPowerW *float64
	// BatterySoCPct is battery state of charge in percent (0..100).
	BatterySoCPct *float64
	// BackupMode is true when operating in off-grid emergency power mode.
	BackupMode bool
	// InverterSurplusAvailable mirrors GEN24 POWERMANAGER_VALUE_SURPLUS_POWER_AVAILABLE_U8 if known.
	InverterSurplusAvailable *bool
}

// Valid reports whether Telemetry contains finite grid power data required for evaluation.
func (t Telemetry) Valid() bool {
	return isFinitePtr(t.GridPowerW)
}

// Status is the JSON-serializable response returned by the /surplus HTTP endpoint.
type Status struct {
	Surplus                  bool       `json:"surplus"`
	State                    string     `json:"state"`
	Reason                   string     `json:"reason"`
	SurplusWatts             *float64   `json:"surplus_watts,omitempty"`
	GridPowerWatts           *float64   `json:"grid_power_watts,omitempty"`
	GridExportWatts          *float64   `json:"grid_export_watts,omitempty"`
	PVPowerWatts             *float64   `json:"pv_power_watts,omitempty"`
	LoadPowerWatts           *float64   `json:"load_power_watts,omitempty"`
	BatteryPowerWatts        *float64   `json:"battery_power_watts,omitempty"`
	BatterySoCPercent        *float64   `json:"battery_soc_percent,omitempty"`
	BackupMode               bool       `json:"backup_mode"`
	InverterSurplusAvailable *bool      `json:"inverter_surplus_available,omitempty"`
	Stale                    bool       `json:"stale"`
	AgeSeconds               *float64   `json:"age_seconds,omitempty"`
	HoldRemainingSeconds     int        `json:"hold_remaining_seconds"`
	UpdatedAt                *time.Time `json:"updated_at,omitempty"`
}

// Evaluator maintains stateful hysteresis and minimum on/off hold timers for PV surplus.
type Evaluator struct {
	cfg Config
	now func() time.Time

	mu             sync.Mutex
	hasData        bool
	telemetry      Telemetry
	surplusWatts   float64
	gridExportW    float64
	updatedAt      time.Time
	active         bool
	reason         string
	lastTransition time.Time
}

// NewEvaluator constructs an Evaluator with the given Config.
func NewEvaluator(cfg Config) *Evaluator {
	if cfg.MaxAge <= 0 {
		cfg.MaxAge = DefaultConfig().MaxAge
	}
	return &Evaluator{
		cfg:    cfg,
		now:    time.Now,
		reason: "no_data",
	}
}

// Update ingests a fresh telemetry sample at timestamp ts and updates the surplus state machine.
// Invalid telemetry (missing GridPowerW) is ignored so the existing freshness timestamp ages naturally.
func (e *Evaluator) Update(t Telemetry, ts time.Time) Status {
	e.mu.Lock()
	defer e.mu.Unlock()

	if ts.IsZero() {
		ts = e.now()
	}
	if !t.Valid() {
		return e.statusLocked(ts)
	}

	if e.hasData && ts.Sub(e.updatedAt) > e.cfg.MaxAge {
		e.active = false
		e.lastTransition = time.Time{}
	}

	t = sanitizeTelemetry(t)
	e.hasData = true
	e.telemetry = t
	e.updatedAt = ts

	gridW := *t.GridPowerW
	gridExport := math.Max(0, -gridW)
	gridImport := math.Max(0, gridW)

	batW := 0.0
	hasBattery := false
	if t.BatteryPowerW != nil {
		batW = *t.BatteryPowerW
		hasBattery = true
	}
	if t.BatterySoCPct != nil {
		hasBattery = true
	}

	// Net PV surplus above current household load:
	//   -gridW (>0 when exporting) + -batW (>0 when charging battery).
	surplusW := -gridW - batW
	e.surplusWatts = surplusW
	e.gridExportW = gridExport

	// Hard safety override: never report surplus during off-grid emergency backup mode.
	if t.BackupMode {
		if e.active {
			e.active = false
			e.lastTransition = ts
		}
		e.reason = "backup_mode"
		return e.statusLocked(ts)
	}

	if !e.active {
		wantOn, onReason := e.shouldTurnOn(gridExport, gridImport, surplusW, t.BatterySoCPct)
		if wantOn {
			if e.holdRemainingLocked(ts) > 0 {
				e.reason = "min_off_hold"
			} else {
				e.active = true
				e.lastTransition = ts
				e.reason = onReason
			}
		} else {
			e.reason = "insufficient_surplus"
		}
	} else {
		wantOff, offReason := e.shouldTurnOff(gridExport, gridImport, surplusW, hasBattery, t.BatterySoCPct)
		if wantOff {
			if e.holdRemainingLocked(ts) > 0 {
				e.reason = "min_on_hold"
			} else {
				e.active = false
				e.lastTransition = ts
				e.reason = offReason
			}
		} else {
			// Refresh active reason to reflect current surplus source.
			if gridExport >= e.cfg.OnWatts {
				e.reason = "grid_export"
			} else if t.BatterySoCPct != nil && *t.BatterySoCPct >= e.cfg.OnSoCPercent && surplusW >= 0 {
				e.reason = "pv_surplus_high_soc"
			} else {
				e.reason = "hysteresis_hold"
			}
		}
	}

	return e.statusLocked(ts)
}

func (e *Evaluator) shouldTurnOn(gridExport, gridImport, surplusW float64, socPct *float64) (bool, string) {
	if gridExport >= e.cfg.OnWatts {
		return true, "grid_export"
	}
	if socPct != nil && e.cfg.OnSoCPercent <= 100 && *socPct >= e.cfg.OnSoCPercent {
		if surplusW >= e.cfg.OnWatts && gridImport <= maxGridImportForBatterySurplus {
			return true, "pv_surplus_high_soc"
		}
	}
	return false, ""
}

func (e *Evaluator) shouldTurnOff(gridExport, gridImport, surplusW float64, hasBattery bool, socPct *float64) (bool, string) {
	if gridImport > e.cfg.OffImportWatts {
		return true, "grid_import"
	}
	if surplusW < e.cfg.OffWatts {
		return true, "deficit"
	}
	if hasBattery && socPct != nil && *socPct < e.cfg.OffSoCPercent && gridExport <= 0 {
		return true, "low_battery_soc"
	}
	return false, ""
}

// Status returns the current surplus decision at time now. If telemetry is missing or older
// than MaxAge, Status fails safe (Surplus=false, Stale=true).
func (e *Evaluator) Status(now time.Time) Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	if now.IsZero() {
		now = e.now()
	}
	return e.statusLocked(now)
}

// IsStale reports whether the evaluator currently has no data or data older than MaxAge.
func (e *Evaluator) IsStale(now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if now.IsZero() {
		now = e.now()
	}
	return !e.hasData || now.Sub(e.updatedAt) > e.cfg.MaxAge
}

func (e *Evaluator) holdRemainingLocked(now time.Time) time.Duration {
	if e.lastTransition.IsZero() {
		return 0
	}
	var hold time.Duration
	if e.active {
		hold = e.cfg.MinOn
	} else {
		hold = e.cfg.MinOff
	}
	if hold <= 0 {
		return 0
	}
	rem := hold - now.Sub(e.lastTransition)
	if rem < 0 {
		return 0
	}
	return rem
}

func (e *Evaluator) statusLocked(now time.Time) Status {
	if !e.hasData {
		return Status{
			Surplus: false,
			State:   "OFF",
			Reason:  "no_data",
			Stale:   true,
		}
	}

	age := now.Sub(e.updatedAt)
	if age < 0 {
		age = 0
	}
	ageSec := round1(age.Seconds())
	updated := e.updatedAt.UTC()
	stale := age > e.cfg.MaxAge

	surplusW := round1(e.surplusWatts)
	gridExportW := round1(e.gridExportW)

	st := Status{
		Surplus:                  e.active,
		State:                    boolState(e.active),
		Reason:                   e.reason,
		SurplusWatts:             &surplusW,
		GridPowerWatts:           roundPtr1(e.telemetry.GridPowerW),
		GridExportWatts:          &gridExportW,
		PVPowerWatts:             roundPtr1(e.telemetry.PVPowerW),
		LoadPowerWatts:           roundPtr1(e.telemetry.LoadPowerW),
		BatteryPowerWatts:        roundPtr1(e.telemetry.BatteryPowerW),
		BatterySoCPercent:        roundPtr1(e.telemetry.BatterySoCPct),
		BackupMode:               e.telemetry.BackupMode,
		InverterSurplusAvailable: cloneBoolPtr(e.telemetry.InverterSurplusAvailable),
		Stale:                    stale,
		AgeSeconds:               &ageSec,
		HoldRemainingSeconds:     int(math.Ceil(e.holdRemainingLocked(now).Seconds())),
		UpdatedAt:                &updated,
	}

	if stale {
		// Fail safe when inverter data is stale: report OFF and reset active state so
		// recovery evaluates cleanly without stale min_on_hold.
		e.active = false
		e.lastTransition = time.Time{}
		st.Surplus = false
		st.State = "OFF"
		st.Reason = "stale_data"
		st.HoldRemainingSeconds = 0
	}

	return st
}

func boolState(b bool) string {
	if b {
		return "ON"
	}
	return "OFF"
}

func isFinitePtr(p *float64) bool {
	return p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0)
}

func sanitizeFloatPtr(p *float64) *float64 {
	if !isFinitePtr(p) {
		return nil
	}
	v := *p
	return &v
}

func sanitizeTelemetry(t Telemetry) Telemetry {
	return Telemetry{
		GridPowerW:               sanitizeFloatPtr(t.GridPowerW),
		PVPowerW:                 sanitizeFloatPtr(t.PVPowerW),
		LoadPowerW:               sanitizeFloatPtr(t.LoadPowerW),
		BatteryPowerW:            sanitizeFloatPtr(t.BatteryPowerW),
		BatterySoCPct:            sanitizeFloatPtr(t.BatterySoCPct),
		BackupMode:               t.BackupMode,
		InverterSurplusAvailable: cloneBoolPtr(t.InverterSurplusAvailable),
	}
}

func cloneBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func round1(v float64) float64 {
	r := math.Round(v*10) / 10
	if r == 0 {
		return 0 // normalize -0.0 to 0
	}
	return r
}

func roundPtr1(p *float64) *float64 {
	if !isFinitePtr(p) {
		return nil
	}
	v := round1(*p)
	return &v
}
