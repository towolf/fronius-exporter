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
	// OnDelay is the minimum continuous duration turn-on surplus conditions must hold
	// before activating surplus, filtering out brief Smart Meter / inverter regulation spikes
	// and fleeting cloud gaps.
	OnDelay time.Duration
	// OffDelay is the minimum continuous duration turn-off conditions must hold before
	// deactivating surplus (after MinOn), riding through brief transient load/meter blips.
	OffDelay time.Duration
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
		OnDelay:        3 * time.Minute,
		OffDelay:       1 * time.Minute,
		MaxAge:         60 * time.Second,
	}
}

// maxGridImportForBatterySurplus allows minor GEN24 Smart Meter control jitter
// around 0 W while charging the battery from PV.
const maxGridImportForBatterySurplus = 50.0

// maxBatteryDischargeForSurplus allows minor battery idle/standby jitter around 0 W
// while rejecting battery-discharge overshoot spikes spilling briefly into the grid.
const maxBatteryDischargeForSurplus = 50.0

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

// Hold timer state codes for Prometheus metrics and dashboards.
const (
	HoldNone   = 0
	HoldMinOn  = 1
	HoldMinOff = 2
)

// Sustain delay timer state codes for Prometheus metrics and dashboards.
const (
	DelayNone = 0
	DelayOn   = 1
	DelayOff  = 2
)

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
	DelayRemainingSeconds    int        `json:"delay_remaining_seconds"`
	UpdatedAt                *time.Time `json:"updated_at,omitempty"`
}

// HoldState reports the active minimum hold timer state:
// HoldNone (0), HoldMinOn (1), or HoldMinOff (2).
func (s Status) HoldState() int {
	if s.Stale || s.HoldRemainingSeconds <= 0 {
		return HoldNone
	}
	if s.Surplus {
		return HoldMinOn
	}
	return HoldMinOff
}

// DelayState reports the active sustain delay timer state:
// DelayNone (0), DelayOn (1), or DelayOff (2).
func (s Status) DelayState() int {
	if s.Stale || s.DelayRemainingSeconds <= 0 {
		return DelayNone
	}
	if s.Surplus {
		return DelayOff
	}
	return DelayOn
}

// Evaluator maintains stateful hysteresis, sustain/debounce delays, and minimum on/off hold timers for PV surplus.
type Evaluator struct {
	cfg Config
	now func() time.Time

	mu              sync.Mutex
	hasData         bool
	telemetry       Telemetry
	surplusWatts    float64
	gridExportW     float64
	updatedAt       time.Time
	active          bool
	reason          string
	lastTransition  time.Time
	onPendingSince  time.Time
	offPendingSince time.Time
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
		e.onPendingSince = time.Time{}
		e.offPendingSince = time.Time{}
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
		e.onPendingSince = time.Time{}
		e.offPendingSince = time.Time{}
		e.reason = "backup_mode"
		return e.statusLocked(ts)
	}

	if !e.active {
		e.offPendingSince = time.Time{}
		wantOn, onReason := e.shouldTurnOn(gridExport, gridImport, batW, surplusW, t.BatterySoCPct)
		if wantOn {
			if e.onPendingSince.IsZero() || ts.Before(e.onPendingSince) {
				e.onPendingSince = ts
			}
			holdRem := e.holdRemainingLocked(ts)
			delayRem := e.onDelayRemainingLocked(ts)
			switch {
			case holdRem > 0:
				e.reason = "min_off_hold"
			case delayRem > 0:
				e.reason = "on_delay"
			default:
				e.active = true
				e.lastTransition = ts
				e.onPendingSince = time.Time{}
				e.reason = onReason
			}
		} else {
			e.onPendingSince = time.Time{}
			e.reason = "insufficient_surplus"
		}
	} else {
		e.onPendingSince = time.Time{}
		wantOff, offReason := e.shouldTurnOff(gridExport, gridImport, surplusW, hasBattery, t.BatterySoCPct)
		if wantOff {
			if e.offPendingSince.IsZero() || ts.Before(e.offPendingSince) {
				e.offPendingSince = ts
			}
			holdRem := e.holdRemainingLocked(ts)
			delayRem := e.offDelayRemainingLocked(ts)
			switch {
			case holdRem > 0:
				e.reason = "min_on_hold"
			case delayRem > 0:
				e.reason = "off_delay"
			default:
				e.active = false
				e.lastTransition = ts
				e.offPendingSince = time.Time{}
				e.reason = offReason
			}
		} else {
			e.offPendingSince = time.Time{}
			// Refresh active reason to reflect current surplus source.
			if gridExport >= e.cfg.OnWatts && surplusW >= e.cfg.OnWatts && batW <= maxBatteryDischargeForSurplus {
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

func (e *Evaluator) shouldTurnOn(gridExport, gridImport, batW, surplusW float64, socPct *float64) (bool, string) {
	// Reject activation while the battery is actively discharging: brief negative grid spikes
	// during load step-downs are Smart Meter / inverter regulation overshoots, not PV surplus.
	if batW > maxBatteryDischargeForSurplus {
		return false, ""
	}
	if gridExport >= e.cfg.OnWatts && surplusW >= e.cfg.OnWatts {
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

func (e *Evaluator) onDelayRemainingLocked(now time.Time) time.Duration {
	if e.active || e.onPendingSince.IsZero() || e.cfg.OnDelay <= 0 {
		return 0
	}
	rem := e.cfg.OnDelay - now.Sub(e.onPendingSince)
	if rem < 0 {
		return 0
	}
	return rem
}

func (e *Evaluator) offDelayRemainingLocked(now time.Time) time.Duration {
	if !e.active || e.offPendingSince.IsZero() || e.cfg.OffDelay <= 0 {
		return 0
	}
	rem := e.cfg.OffDelay - now.Sub(e.offPendingSince)
	if rem < 0 {
		return 0
	}
	return rem
}

func (e *Evaluator) delayRemainingLocked(now time.Time) time.Duration {
	if e.active {
		return e.offDelayRemainingLocked(now)
	}
	return e.onDelayRemainingLocked(now)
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
		DelayRemainingSeconds:    int(math.Ceil(e.delayRemainingLocked(now).Seconds())),
		UpdatedAt:                &updated,
	}

	if stale {
		// Fail safe when inverter data is stale: report OFF and reset active state so
		// recovery evaluates cleanly without stale min_on_hold or pending timers.
		e.active = false
		e.lastTransition = time.Time{}
		e.onPendingSince = time.Time{}
		e.offPendingSince = time.Time{}
		st.Surplus = false
		st.State = "OFF"
		st.Reason = "stale_data"
		st.HoldRemainingSeconds = 0
		st.DelayRemainingSeconds = 0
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
