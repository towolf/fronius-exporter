package solarapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	pathInternalReadable      = "/components/readable"
	pathInternalEvents        = "/api/status/events"
	pathInternalBatteryConfig = "/api/config/batteries"
	sentinelEventID           = uint64(4294967295) // 0xFFFFFFFF internal marker (e.g. BYD3 viewer=3)
)

// ErrInternalAPIUnauthorized is returned when GEN24 firmware requires authentication
// for the undocumented /components/readable endpoint.
var ErrInternalAPIUnauthorized = errors.New("GEN24 internal API returned 401/403 (authentication required by firmware)")

// InternalBMSData holds extra BYD BMS metrics exposed only by GEN24's internal web API.
type InternalBMSData struct {
	ComponentID          string
	Manufacturer         string
	Model                string
	Serial               string
	SWVersion            string
	HWVersion            string
	StateOfHealthRatio   *float64 // 0..1
	CellTempMinC         *float64
	CellTempMaxC         *float64
	AmbientTempC         *float64
	MaxCapacityWh        *float64 // Converted from Ws to Wh
	RemainingEnergyWh    *float64 // BAT_ENERGYACTIVE_ESTIMATION_MAX_CAPACITY_F64 / 3600 (actual remaining stored energy)
	LifetimeChargedWh    *float64 // Converted from Ws to Wh (BMS kWh resolution)
	LifetimeDischargedWh *float64 // Converted from Ws to Wh (BMS kWh resolution)
	ChargePowerLimitW    *float64 // DCLINK_POWERACTIVE_MAX_F32 (dynamic BMS charge limit)
	DischargePowerLimitW *float64 // DCLINK_POWERACTIVE_LIMIT_DISCHARGE_F64 (dynamic BMS discharge limit)
	BatteryStatusMask    *float64 // BAT_MODE_STATUS_BATTERY_U32
	BMSStatusMask        *float64 // BAT_MODE_STATUS_BMS_U32
	WarningCode          *float64 // BAT_VALUE_WARNING_CODE_U16
}

// InternalCacheData holds extra inverter thermal, fan, uptime, and high-resolution DC battery
// energy counter metrics from /components/readable.
type InternalCacheData struct {
	ComponentID             string
	AmbientTempC            *float64
	ModuleTempsC            map[string]float64 // sensor index (e.g. "01", "03", "04") -> °C
	FanSpeedRatios          map[string]float64 // fan index (e.g. "01", "02") -> 0..1
	PowerActivePhaseW       map[string]float64 // phase ("L1", "L2", "L3") -> W
	UptimeSeconds           *float64
	BackupUptimeSeconds     *float64
	DCLinkVoltageV          *float64
	IsolationResistanceOhms *float64
	BatteryChargedWh        *float64 // BAT_ENERGYACTIVE_ACTIVECHARGE_SUM_01_U64 / 3600
	BatteryDischargedWh     *float64 // BAT_ENERGYACTIVE_ACTIVEDISCHARGE_SUM_01_U64 / 3600
	SurplusPowerAvailable   *float64 // POWERMANAGER_VALUE_SURPLUS_POWER_AVAILABLE_U8
}

// InternalMeterData holds Smart Meter active power channels from /components/readable,
// sampled in the same response as inverter AC bridge channels for time-aligned per-phase load.
type InternalMeterData struct {
	ComponentID       string
	MeterLocation     string             // attributes["meter-location"], e.g. "0" (feed-in), "1" (consumption)
	PowerActivePhaseW map[string]float64 // phase ("L1", "L2", "L3") -> W
}

// InternalEvent represents a single service message / error condition from GEN24 /api/status/events.
type InternalEvent struct {
	UUID        string
	Prefix      string // e.g. "GEN24", "BYD3"
	EventID     uint64 // e.g. 1245, 1240, 1175
	Code        string // e.g. "GEN24-1245"
	Label       string // e.g. "SmartMeterCommunicationError"
	SourceID    uint64 // e.g. 65537 (Smart Meter), 65536 (Battery), 5 (Inverter DC)
	Severity    int    // 1=error, 2=warning/service, 3=info
	Type        int    // 0=state condition, 1=point event
	Viewer      int    // 1=customer-visible Service-Meldung
	Timestamp   int64  // start Unix seconds
	ActiveUntil *int64 // nil while currently active; end Unix seconds once resolved
}

// IsActive reports whether the service condition is currently active.
func (e InternalEvent) IsActive() bool {
	return e.ActiveUntil == nil || *e.ActiveUntil == 0
}

// InternalBatteryConfig holds configured battery limits and operating flags from
// GEN24's authenticated /api/config/batteries endpoint.
type InternalBatteryConfig struct {
	SoCMaxRatio            *float64 // BAT_M0_SOC_MAX / 100 (0..1)
	SoCMinRatio            *float64 // BAT_M0_SOC_MIN / 100 (0..1)
	SoCMode                string   // BAT_M0_SOC_MODE ("auto" | "manual")
	BackupReservedRatio    *float64 // HYB_BACKUP_RESERVED / 100 (0..1)
	BackupCriticalSoCRatio *float64 // HYB_BACKUP_CRITICALSOC / 100 (0..1)
	CalibrationEnabled     *bool    // BAT_CALIBRATION
	ServiceModeEnabled     *bool    // BAT_SERVICE_ON
	ChargeFromGridEnabled  *bool    // HYB_EVU_CHARGEFROMGRID
	ChargeFromACEnabled    *bool    // HYB_BM_CHARGEFROMAC
	SupportSoCActive       *bool    // supportSocActive
	SupportSoCRatio        *float64 // supportSoc / 100 (0..1)
	SupportSoCMode         string   // supportSocMode ("auto" | "manual")
}

// InternalSnapshot aggregates optional opt-in GEN24 internal endpoint results.
type InternalSnapshot struct {
	BMS              []InternalBMSData
	Cache            []InternalCacheData
	Meters           []InternalMeterData
	Events           []InternalEvent
	EventsOK         bool
	Devices          []InternalDeviceStatus
	FirmwareVersions map[string]string
	NetworkIfs       []InternalNetworkInterface
	UpdateRunning    *bool
	BatteryConfig    *InternalBatteryConfig
	PowerUnitConfig  *InternalPowerUnitConfig
	CommandStatus    *InternalCommandStatus
	Errors           map[string]error
}

// AnySuccess returns true if at least one internal component returned usable data.
func (s *InternalSnapshot) AnySuccess() bool {
	if s == nil {
		return false
	}
	return len(s.BMS) > 0 || len(s.Cache) > 0 || len(s.Meters) > 0 || s.EventsOK ||
		len(s.Devices) > 0 || len(s.FirmwareVersions) > 0 || len(s.NetworkIfs) > 0 ||
		s.UpdateRunning != nil || s.BatteryConfig != nil || s.PowerUnitConfig != nil ||
		s.CommandStatus != nil
}

type internalComponentEntry struct {
	Attributes map[string]string  `json:"attributes"`
	Channels   map[string]float64 `json:"channels"`
}

// ScrapeInternal fetches the opt-in GEN24 internal endpoints concurrently:
//   - Live every scrape: /components/readable, /api/status/events, /api/status/devices
//   - Cached (ConfigCacheTTL): /api/status/{version,network,common}
//   - Authenticated & cached (when auth credentials are set):
//     /api/config/batteries, /api/config/powerunit, and /api/commands/{GetCloudConnectionStatus,GetNightPreservationLimit,StandbyState}
func (c *Client) ScrapeInternal(ctx context.Context) *InternalSnapshot {
	snap := &InternalSnapshot{
		Errors: make(map[string]error),
	}

	var (
		entries      map[string]internalComponentEntry
		compErr      error
		events       []InternalEvent
		eventsErr    error
		devices      []InternalDeviceStatus
		devicesErr   error
		cachedStatus *internalCachedStatus
		statusErrs   map[string]error
		batCfg       *InternalBatteryConfig
		batCfgErr    error
		puCfg        *InternalPowerUnitConfig
		puCfgErr     error
		cmdStatus    *InternalCommandStatus
		cmdErrs      map[string]error
		wg           sync.WaitGroup
	)

	wg.Add(4)
	go func() {
		defer wg.Done()
		entries, compErr = c.fetchInternalComponents(ctx, pathInternalReadable)
	}()
	go func() {
		defer wg.Done()
		events, eventsErr = c.fetchInternalEvents(ctx, pathInternalEvents)
	}()
	go func() {
		defer wg.Done()
		devices, devicesErr = c.fetchInternalDevices(ctx)
	}()
	go func() {
		defer wg.Done()
		cachedStatus, statusErrs = c.getInternalCachedStatus(ctx)
	}()
	if c.digest != nil {
		wg.Add(3)
		go func() {
			defer wg.Done()
			batCfg, batCfgErr = c.getInternalBatteryConfig(ctx)
		}()
		go func() {
			defer wg.Done()
			puCfg, puCfgErr = c.getInternalPowerUnitConfig(ctx)
		}()
		go func() {
			defer wg.Done()
			cmdStatus, cmdErrs = c.getInternalCommands(ctx)
		}()
	}
	wg.Wait()

	if compErr != nil {
		snap.Errors["internal_readable"] = compErr
		c.logger.Warn("Internal API scrape failed", "path", pathInternalReadable, "err", compErr)
	} else {
		for _, id := range sortedKeys(entries) {
			entry := entries[id]
			switch classifyInternalComponent(entry.Channels) {
			case componentBMS:
				if bms := parseInternalBMS(id, entry); bms != nil {
					snap.BMS = append(snap.BMS, *bms)
				}
			case componentInverter:
				if inv := parseInternalCache(id, entry); inv != nil {
					snap.Cache = append(snap.Cache, *inv)
				}
			case componentSmartMeter:
				if m := parseInternalMeter(id, entry); m != nil {
					snap.Meters = append(snap.Meters, *m)
				}
			}
		}
	}

	if eventsErr != nil {
		snap.Errors["internal_events"] = eventsErr
		c.logger.Warn("Internal events API scrape failed", "path", pathInternalEvents, "err", eventsErr)
	} else {
		snap.Events = events
		snap.EventsOK = true
	}

	if devicesErr != nil {
		if !errors.Is(devicesErr, errOptionalEndpointSkipped) {
			snap.Errors["internal_devices"] = devicesErr
			c.logger.Warn("Internal devices API scrape failed", "path", pathInternalStatusDevices, "err", devicesErr)
		}
	} else if len(devices) > 0 {
		snap.Devices = devices
	}

	for k, err := range statusErrs {
		snap.Errors[k] = err
		c.logger.Warn("Internal status API scrape failed", "endpoint", k, "err", err)
	}
	if cachedStatus != nil {
		snap.FirmwareVersions = cachedStatus.FirmwareVersions
		snap.NetworkIfs = cachedStatus.NetworkIfs
		snap.UpdateRunning = cachedStatus.UpdateRunning
	}

	if c.digest != nil {
		if batCfgErr != nil {
			snap.Errors["internal_battery_config"] = batCfgErr
			c.logger.Warn("Internal battery config API scrape failed", "path", pathInternalBatteryConfig, "err", batCfgErr)
		} else if batCfg != nil {
			snap.BatteryConfig = batCfg
		}

		if puCfgErr != nil {
			if !errors.Is(puCfgErr, errOptionalEndpointSkipped) {
				snap.Errors["internal_powerunit_config"] = puCfgErr
				c.logger.Warn("Internal powerunit config API scrape failed", "path", pathInternalPowerUnit, "err", puCfgErr)
			}
		} else if puCfg != nil {
			snap.PowerUnitConfig = puCfg
		}

		for k, err := range cmdErrs {
			snap.Errors[k] = err
			c.logger.Warn("Internal command API scrape failed", "endpoint", k, "err", err)
		}
		if cmdStatus != nil {
			snap.CommandStatus = cmdStatus
		}
	}

	return snap
}

type rawInternalBatteryConfig struct {
	SoCMaxPct             *float64 `json:"BAT_M0_SOC_MAX"`
	SoCMinPct             *float64 `json:"BAT_M0_SOC_MIN"`
	SoCMode               string   `json:"BAT_M0_SOC_MODE"`
	BackupReservedPct     *float64 `json:"HYB_BACKUP_RESERVED"`
	BackupCriticalSoCPct  *float64 `json:"HYB_BACKUP_CRITICALSOC"`
	Calibration           *bool    `json:"BAT_CALIBRATION"`
	ServiceOn             *bool    `json:"BAT_SERVICE_ON"`
	ChargeFromGrid        *bool    `json:"HYB_EVU_CHARGEFROMGRID"`
	ChargeFromAC          *bool    `json:"HYB_BM_CHARGEFROMAC"`
	SupportSoCActive      *bool    `json:"supportSocActive"`
	SupportSoCPct         *float64 `json:"supportSoc"`
	SupportSoCMode        string   `json:"supportSocMode"`
}

func (c *Client) getInternalBatteryConfig(ctx context.Context) (*InternalBatteryConfig, error) {
	c.batCfgMu.Lock()
	if c.batCfg != nil && time.Since(c.batCfgAt) < c.configCacheTTL {
		cached := *c.batCfg
		c.batCfgMu.Unlock()
		return &cached, nil
	}
	c.batCfgMu.Unlock()

	cfg, err := c.fetchInternalBatteryConfig(ctx, pathInternalBatteryConfig)
	if err != nil {
		return nil, err
	}

	c.batCfgMu.Lock()
	c.batCfg = cfg
	c.batCfgAt = time.Now()
	c.batCfgMu.Unlock()

	copyCfg := *cfg
	return &copyCfg, nil
}

func (c *Client) fetchInternalBatteryConfig(ctx context.Context, path string) (*InternalBatteryConfig, error) {
	body, statusCode, err := c.doGetDigest(ctx, path)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%s: %w", path, ErrInternalAPIUnauthorized)
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: unexpected HTTP status %d", path, statusCode)
	}

	var raw rawInternalBatteryConfig
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}

	pctToRatio := func(p *float64) *float64 {
		if p == nil {
			return nil
		}
		v := *p / 100.0
		return &v
	}

	return &InternalBatteryConfig{
		SoCMaxRatio:            pctToRatio(raw.SoCMaxPct),
		SoCMinRatio:            pctToRatio(raw.SoCMinPct),
		SoCMode:                strings.TrimSpace(raw.SoCMode),
		BackupReservedRatio:    pctToRatio(raw.BackupReservedPct),
		BackupCriticalSoCRatio: pctToRatio(raw.BackupCriticalSoCPct),
		CalibrationEnabled:     raw.Calibration,
		ServiceModeEnabled:     raw.ServiceOn,
		ChargeFromGridEnabled:  raw.ChargeFromGrid,
		ChargeFromACEnabled:    raw.ChargeFromAC,
		SupportSoCActive:       raw.SupportSoCActive,
		SupportSoCRatio:        pctToRatio(raw.SupportSoCPct),
		SupportSoCMode:         strings.TrimSpace(raw.SupportSoCMode),
	}, nil
}

type rawInternalEvent struct {
	UUID        string `json:"uuid"`
	Prefix      string `json:"prefix"`
	EventID     uint64 `json:"eventID"`
	Label       string `json:"label"`
	SourceID    uint64 `json:"sourceID"`
	Severity    int    `json:"severity"`
	Type        int    `json:"type"`
	Viewer      int    `json:"viewer"`
	Timestamp   int64  `json:"timestamp"`
	ActiveUntil *int64 `json:"activeUntil"`
}

func (c *Client) fetchInternalEvents(ctx context.Context, path string) ([]InternalEvent, error) {
	body, statusCode, err := c.doGet(ctx, path)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%s: %w", path, ErrInternalAPIUnauthorized)
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: unexpected HTTP status %d", path, statusCode)
	}
	var raw []rawInternalEvent
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}

	out := make([]InternalEvent, 0, len(raw))
	for _, r := range raw {
		// Skip internal firmware sentinel markers (e.g. BYD3 0xFFFFFFFF viewer=3 with empty label).
		if r.EventID == sentinelEventID || (r.Viewer > 1 && strings.TrimSpace(r.Label) == "") {
			continue
		}
		prefix := strings.TrimSpace(r.Prefix)
		code := strconv.FormatUint(r.EventID, 10)
		if prefix != "" {
			code = fmt.Sprintf("%s-%d", prefix, r.EventID)
		}
		out = append(out, InternalEvent{
			UUID:        strings.TrimSpace(r.UUID),
			Prefix:      prefix,
			EventID:     r.EventID,
			Code:        code,
			Label:       strings.TrimSpace(r.Label),
			SourceID:    r.SourceID,
			Severity:    r.Severity,
			Type:        r.Type,
			Viewer:      r.Viewer,
			Timestamp:   r.Timestamp,
			ActiveUntil: r.ActiveUntil,
		})
	}
	return out, nil
}

type internalComponentKind int

const (
	componentUnknown internalComponentKind = iota
	componentBMS
	componentInverter
	componentSmartMeter
)

func classifyInternalComponent(ch map[string]float64) internalComponentKind {
	if len(ch) == 0 {
		return componentUnknown
	}
	// Inverter entries expose ACBRIDGE_*, FANCONTROL_*, MODULE_TEMPERATURE_*, or DEVICE_TIME_UPTIME_*.
	for k := range ch {
		if strings.HasPrefix(k, "FANCONTROL_") ||
			strings.HasPrefix(k, "ACBRIDGE_") ||
			strings.HasPrefix(k, "MODULE_TEMPERATURE_") ||
			k == "DEVICE_TIME_UPTIME_SUM_F32" {
			return componentInverter
		}
	}
	// BMS entries expose BAT_VALUE_STATE_OF_HEALTH_*, BAT_TEMPERATURE_CELL_*, or BAT_ENERGYACTIVE_LIFETIME_*.
	for k := range ch {
		if k == "BAT_VALUE_STATE_OF_HEALTH_RELATIVE_U16" ||
			strings.HasPrefix(k, "BAT_TEMPERATURE_CELL_") ||
			strings.HasPrefix(k, "BAT_ENERGYACTIVE_LIFETIME_") {
			return componentBMS
		}
	}
	// Smart Meter entries expose SMARTMETER_* channels.
	for k := range ch {
		if strings.HasPrefix(k, "SMARTMETER_") {
			return componentSmartMeter
		}
	}
	return componentUnknown
}

func (c *Client) fetchInternalComponents(ctx context.Context, path string) (map[string]internalComponentEntry, error) {
	body, statusCode, err := c.doGet(ctx, path)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%s: %w", path, ErrInternalAPIUnauthorized)
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: unexpected HTTP status %d", path, statusCode)
	}
	var env Envelope[map[string]internalComponentEntry]
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	if env.Head.Status.Code != 0 {
		return nil, fmt.Errorf("GET %s: internal API error code %d (%s)",
			path, env.Head.Status.Code, env.Head.Status.Reason)
	}
	return env.Body.Data, nil
}

func parseInternalBMS(id string, entry internalComponentEntry) *InternalBMSData {
	ch := entry.Channels
	if len(ch) == 0 {
		return nil
	}
	out := &InternalBMSData{
		ComponentID:  id,
		Manufacturer: strings.TrimSpace(entry.Attributes["manufacturer"]),
		Model:        strings.TrimSpace(entry.Attributes["model"]),
		Serial:       strings.TrimSpace(entry.Attributes["serial"]),
		SWVersion:    strings.TrimSpace(entry.Attributes["sw_version"]),
		HWVersion:    strings.TrimSpace(entry.Attributes["hw_version"]),
	}
	hasMetric := false

	if v, ok := ch["BAT_VALUE_STATE_OF_HEALTH_RELATIVE_U16"]; ok {
		r := v / 100.0
		out.StateOfHealthRatio = &r
		hasMetric = true
	}
	if v, ok := ch["BAT_TEMPERATURE_CELL_MIN_F64"]; ok {
		out.CellTempMinC = &v
		hasMetric = true
	}
	if v, ok := ch["BAT_TEMPERATURE_CELL_MAX_F64"]; ok {
		out.CellTempMaxC = &v
		hasMetric = true
	}
	if v, ok := firstChannel(ch, "DEVICE_TEMPERATURE_AMBIENTEMEAN_F32", "DEVICE_TEMPERATURE_AMBIENTMEAN_01_F32"); ok {
		out.AmbientTempC = &v
		hasMetric = true
	}
	// GEN24 internal energy channels store Watt-seconds (Joules); convert to Watt-hours.
	if v, ok := ch["BAT_ENERGYACTIVE_MAX_CAPACITY_F64"]; ok {
		wh := v / 3600.0
		out.MaxCapacityWh = &wh
		hasMetric = true
	}
	if v, ok := ch["BAT_ENERGYACTIVE_ESTIMATION_MAX_CAPACITY_F64"]; ok {
		wh := v / 3600.0
		out.RemainingEnergyWh = &wh
		hasMetric = true
	}
	if v, ok := ch["BAT_ENERGYACTIVE_LIFETIME_CHARGED_F64"]; ok {
		wh := v / 3600.0
		out.LifetimeChargedWh = &wh
		hasMetric = true
	}
	if v, ok := ch["BAT_ENERGYACTIVE_LIFETIME_DISCHARGED_F64"]; ok {
		wh := v / 3600.0
		out.LifetimeDischargedWh = &wh
		hasMetric = true
	}
	if v, ok := ch["DCLINK_POWERACTIVE_MAX_F32"]; ok {
		out.ChargePowerLimitW = &v
		hasMetric = true
	}
	if v, ok := ch["DCLINK_POWERACTIVE_LIMIT_DISCHARGE_F64"]; ok {
		out.DischargePowerLimitW = &v
		hasMetric = true
	}
	if v, ok := ch["BAT_MODE_STATUS_BATTERY_U32"]; ok {
		out.BatteryStatusMask = &v
		hasMetric = true
	}
	if v, ok := ch["BAT_MODE_STATUS_BMS_U32"]; ok {
		out.BMSStatusMask = &v
		hasMetric = true
	}
	if v, ok := ch["BAT_VALUE_WARNING_CODE_U16"]; ok {
		out.WarningCode = &v
		hasMetric = true
	}

	if !hasMetric {
		return nil
	}
	return out
}

func parseInternalCache(id string, entry internalComponentEntry) *InternalCacheData {
	ch := entry.Channels
	if len(ch) == 0 {
		return nil
	}
	out := &InternalCacheData{
		ComponentID:       id,
		ModuleTempsC:      make(map[string]float64),
		FanSpeedRatios:    make(map[string]float64),
		PowerActivePhaseW: make(map[string]float64),
	}
	hasMetric := false

	for _, p := range []struct {
		phase string
		ch    string
	}{
		{"L1", "ACBRIDGE_POWERACTIVE_MEAN_01_F32"},
		{"L2", "ACBRIDGE_POWERACTIVE_MEAN_02_F32"},
		{"L3", "ACBRIDGE_POWERACTIVE_MEAN_03_F32"},
	} {
		if v, ok := ch[p.ch]; ok {
			out.PowerActivePhaseW[p.phase] = v
			hasMetric = true
		}
	}

	// Firmware 1.42+ uses AMBIENTMEAN_01; older builds used AMBIENTEMEAN.
	if v, ok := firstChannel(ch, "DEVICE_TEMPERATURE_AMBIENTMEAN_01_F32", "DEVICE_TEMPERATURE_AMBIENTEMEAN_F32"); ok {
		out.AmbientTempC = &v
		hasMetric = true
	}
	if v, ok := ch["DEVICE_TIME_UPTIME_SUM_F32"]; ok {
		out.UptimeSeconds = &v
		hasMetric = true
	}
	if v, ok := ch["ACBRIDGE_TIME_BACKUPMODE_UPTIME_SUM_F32"]; ok {
		out.BackupUptimeSeconds = &v
		hasMetric = true
	}
	if v, ok := ch["DCLINK_VOLTAGE_MEAN_F32"]; ok {
		out.DCLinkVoltageV = &v
		hasMetric = true
	}
	if v, ok := ch["ISO_RESISTANCE_MEAN_F32"]; ok {
		out.IsolationResistanceOhms = &v
		hasMetric = true
	}
	if v, ok := ch["BAT_ENERGYACTIVE_ACTIVECHARGE_SUM_01_U64"]; ok {
		wh := v / 3600.0
		out.BatteryChargedWh = &wh
		hasMetric = true
	}
	if v, ok := ch["BAT_ENERGYACTIVE_ACTIVEDISCHARGE_SUM_01_U64"]; ok {
		wh := v / 3600.0
		out.BatteryDischargedWh = &wh
		hasMetric = true
	}
	if v, ok := ch["POWERMANAGER_VALUE_SURPLUS_POWER_AVAILABLE_U8"]; ok {
		out.SurplusPowerAvailable = &v
		hasMetric = true
	}

	for name, val := range ch {
		if strings.HasPrefix(name, "MODULE_TEMPERATURE_MEAN_") && strings.HasSuffix(name, "_F32") {
			idx := strings.TrimSuffix(strings.TrimPrefix(name, "MODULE_TEMPERATURE_MEAN_"), "_F32")
			if idx != "" {
				out.ModuleTempsC[idx] = val
				hasMetric = true
			}
		}
		if strings.HasPrefix(name, "FANCONTROL_PERCENT_") && strings.HasSuffix(name, "_F32") {
			idx := strings.TrimSuffix(strings.TrimPrefix(name, "FANCONTROL_PERCENT_"), "_F32")
			if idx != "" {
				out.FanSpeedRatios[idx] = val / 100.0
				hasMetric = true
			}
		}
	}

	if !hasMetric {
		return nil
	}
	return out
}

func parseInternalMeter(id string, entry internalComponentEntry) *InternalMeterData {
	ch := entry.Channels
	if len(ch) == 0 {
		return nil
	}
	out := &InternalMeterData{
		ComponentID:       id,
		MeterLocation:     strings.TrimSpace(entry.Attributes["meter-location"]),
		PowerActivePhaseW: make(map[string]float64),
	}
	for _, p := range []struct {
		phase string
		inst  string
		mean  string
	}{
		{"L1", "SMARTMETER_POWERACTIVE_01_F64", "SMARTMETER_POWERACTIVE_MEAN_01_F64"},
		{"L2", "SMARTMETER_POWERACTIVE_02_F64", "SMARTMETER_POWERACTIVE_MEAN_02_F64"},
		{"L3", "SMARTMETER_POWERACTIVE_03_F64", "SMARTMETER_POWERACTIVE_MEAN_03_F64"},
	} {
		if v, ok := firstChannel(ch, p.inst, p.mean); ok {
			out.PowerActivePhaseW[p.phase] = v
		}
	}
	if len(out.PowerActivePhaseW) == 0 {
		return nil
	}
	return out
}

func firstChannel(ch map[string]float64, names ...string) (float64, bool) {
	for _, n := range names {
		if v, ok := ch[n]; ok {
			return v, true
		}
	}
	return 0, false
}
