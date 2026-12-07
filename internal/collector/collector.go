package collector

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/towolf/fronius-exporter/internal/modbusclient"
	"github.com/towolf/fronius-exporter/internal/solarapi"
)

const namespace = "fronius"

// ModbusScraper abstracts Modbus TCP scraping for testing.
type ModbusScraper interface {
	Scrape(ctx context.Context) *modbusclient.Snapshot
}

// SolarAPIScraper abstracts Fronius Solar API v1 (and optional internal API) scraping.
type SolarAPIScraper interface {
	Scrape(ctx context.Context, opts solarapi.ScrapeOptions) *solarapi.Snapshot
	ScrapeInternal(ctx context.Context) *solarapi.InternalSnapshot
}

// Options configures the unified Prometheus Collector.
type Options struct {
	Modbus          ModbusScraper
	SolarAPI        SolarAPIScraper
	EnableSolarAPI  bool
	EnableInternal  bool
	ScrapeTimeout   time.Duration
	InverterLabelID string
	Logger          *slog.Logger
}

// Collector implements prometheus.Collector, querying Modbus TCP and Solar API v1 concurrently
// on each scrape and combining them without duplicate metric series.
type Collector struct {
	modbus         ModbusScraper
	solarAPI       SolarAPIScraper
	enableSolarAPI bool
	enableInternal bool
	scrapeTimeout  time.Duration
	invLabelID     string
	logger         *slog.Logger

	errMu       sync.Mutex
	errCounters map[errKey]float64

	descs []*prometheus.Desc

	// Exporter health & scrape metrics
	up             *prometheus.Desc
	scrapeDuration *prometheus.Desc
	scrapeErrors   *prometheus.Desc

	// Site power flow (Solar API)
	siteInfo             *prometheus.Desc
	sitePowerPV          *prometheus.Desc
	sitePowerGrid        *prometheus.Desc
	sitePowerBattery     *prometheus.Desc
	sitePowerLoad        *prometheus.Desc
	sitePowerLoadPhase   *prometheus.Desc
	sitePowerFlow        *prometheus.Desc
	siteAutonomyRatio    *prometheus.Desc
	siteSelfConsumpRatio *prometheus.Desc
	siteBackupMode       *prometheus.Desc
	siteBatteryStandby   *prometheus.Desc
	siteEnergyTotal      *prometheus.Desc
	siteEnergyDay        *prometheus.Desc
	siteEnergyYear       *prometheus.Desc

	// Inverter metrics
	invInfo                 *prometheus.Desc
	invPowerActive          *prometheus.Desc
	invPowerApparent        *prometheus.Desc
	invPowerReactive        *prometheus.Desc
	invPowerFactor          *prometheus.Desc
	invFrequency            *prometheus.Desc
	invCurrentACTotal       *prometheus.Desc
	invCurrentACPhase       *prometheus.Desc
	invVoltageACPhase       *prometheus.Desc
	invVoltageACPhase2Phase *prometheus.Desc
	invEnergyTotal          *prometheus.Desc
	invDCCurrent            *prometheus.Desc
	invDCVoltage            *prometheus.Desc
	invDCPower              *prometheus.Desc
	invTemperature          *prometheus.Desc
	invOperatingState       *prometheus.Desc
	invVendorState          *prometheus.Desc
	invEvents               *prometheus.Desc
	invRatedPowerActive     *prometheus.Desc
	invRatedPowerApparent   *prometheus.Desc
	invRatedCurrent         *prometheus.Desc
	invInsulationResistance *prometheus.Desc
	invConnectionStatus     *prometheus.Desc
	invActiveControl        *prometheus.Desc
	invActivePowerLimit     *prometheus.Desc
	invActivePowerLimitEna  *prometheus.Desc
	invStatusCode           *prometheus.Desc
	invErrorCode            *prometheus.Desc
	invBatteryModeInfo      *prometheus.Desc
	invFanSpeedRatio        *prometheus.Desc
	invUptimeSeconds        *prometheus.Desc
	invBackupUptimeSeconds  *prometheus.Desc
	invDCLinkVoltage        *prometheus.Desc
	invBatEnergyCharged     *prometheus.Desc
	invBatEnergyDischarged  *prometheus.Desc
	invSurplusPowerAvail    *prometheus.Desc
	invBackupModeType       *prometheus.Desc
	invIsoWarnThreshold     *prometheus.Desc
	invIsoWarnEnabled       *prometheus.Desc
	invStandby              *prometheus.Desc

	// MPPT / DC channel metrics (SunSpec Model 160 / Solar API fallback / PowerUnit config)
	mpptVoltage            *prometheus.Desc
	mpptCurrent            *prometheus.Desc
	mpptPower              *prometheus.Desc
	mpptEnergyTotal        *prometheus.Desc
	mpptState              *prometheus.Desc
	mpptTemperature        *prometheus.Desc
	mpptEvents             *prometheus.Desc
	mpptConnectedPeakPower *prometheus.Desc
	mpptDynamicPeakMode    *prometheus.Desc

	// Storage / Battery metrics (Model 124 + Solar API Storage + optional Internal BMS)
	storInfo               *prometheus.Desc
	storSoCRatio           *prometheus.Desc
	storChargeStatus       *prometheus.Desc
	storMinReserveRatio    *prometheus.Desc
	storMaxChargePower     *prometheus.Desc
	storChargeRateLimit    *prometheus.Desc
	storDischargeRateLimit *prometheus.Desc
	storControlMode        *prometheus.Desc
	storGridChargingEna    *prometheus.Desc
	storVoltageDC          *prometheus.Desc
	storCurrentDC          *prometheus.Desc
	storCellTemp           *prometheus.Desc
	storCellTempMin        *prometheus.Desc
	storCellTempMax        *prometheus.Desc
	storAmbientTemp        *prometheus.Desc
	storCapacityMax        *prometheus.Desc
	storEnergyRemaining    *prometheus.Desc
	storCapacityDesigned   *prometheus.Desc
	storCellStatus         *prometheus.Desc
	storEnabled            *prometheus.Desc
	storSoHRatio           *prometheus.Desc
	storEnergyCharged      *prometheus.Desc
	storEnergyDischarged   *prometheus.Desc
	storChargePowerLimit   *prometheus.Desc
	storDischargePowerLim  *prometheus.Desc
	storStatusBitmask      *prometheus.Desc
	storWarningCode        *prometheus.Desc
	storMaxSoCLimitRatio   *prometheus.Desc
	storMinSoCLimitRatio   *prometheus.Desc
	storBackupReserveRatio *prometheus.Desc
	storBackupCritSoCRatio *prometheus.Desc
	storSoCModeInfo        *prometheus.Desc
	storCalibrationEnabled *prometheus.Desc
	storServiceModeEnabled *prometheus.Desc
	storCfgGridChargingEna *prometheus.Desc
	storCfgACChargingEna   *prometheus.Desc
	storSupportSoCActive       *prometheus.Desc
	storSupportSoCRatio        *prometheus.Desc
	storNightPreservationRatio *prometheus.Desc

	// Smart Meter metrics (Model 213/203 + Solar API metadata/fallback)
	meterInfo                 *prometheus.Desc
	meterLocation             *prometheus.Desc
	meterPowerActiveTotal     *prometheus.Desc
	meterPowerActivePhase     *prometheus.Desc
	meterPowerApparentTotal   *prometheus.Desc
	meterPowerApparentPhase   *prometheus.Desc
	meterPowerReactiveTotal   *prometheus.Desc
	meterPowerReactivePhase   *prometheus.Desc
	meterPowerFactorTotal     *prometheus.Desc
	meterPowerFactorPhase     *prometheus.Desc
	meterCurrentACTotal       *prometheus.Desc
	meterCurrentACPhase       *prometheus.Desc
	meterVoltageLNAvg         *prometheus.Desc
	meterVoltageLNPhase       *prometheus.Desc
	meterVoltageLLAvg         *prometheus.Desc
	meterVoltageLLPhase       *prometheus.Desc
	meterFrequency            *prometheus.Desc
	meterEnergyImportTotal    *prometheus.Desc
	meterEnergyImportPhase    *prometheus.Desc
	meterEnergyExportTotal    *prometheus.Desc
	meterEnergyExportPhase    *prometheus.Desc
	meterEnergyImportApparent *prometheus.Desc
	meterEnergyExportApparent *prometheus.Desc
	meterEnergyReactive       *prometheus.Desc
	meterEvents               *prometheus.Desc

	// Ohmpilot metrics (auto-discovered via Solar API)
	ohmpilotInfo           *prometheus.Desc
	ohmpilotPowerActive    *prometheus.Desc
	ohmpilotEnergyConsumed *prometheus.Desc
	ohmpilotTemperature    *prometheus.Desc
	ohmpilotStateCode      *prometheus.Desc
	ohmpilotErrorCode      *prometheus.Desc

	// GEN24 service events / simultaneous error conditions (internal API /api/status/events)
	eventActive      *prometheus.Desc
	eventOccurrences *prometheus.Desc
	eventLastTS      *prometheus.Desc
	eventsActiveCnt  *prometheus.Desc

	// GEN24 system/status/cloud internal API metrics
	deviceStatus            *prometheus.Desc
	deviceStatusInfo        *prometheus.Desc
	firmwareInfo            *prometheus.Desc
	networkIfaceConnected   *prometheus.Desc
	firmwareUpdateRunning   *prometheus.Desc
	cloudMQTTConnected      *prometheus.Desc

	eventMu          sync.Mutex
	knownEvents      map[eventKey]struct{}
	seenEventUUIDs   map[string]struct{}
	eventOccurrencesMap map[eventKey]float64
	eventLastTSMap   map[eventKey]int64
}

type errKey struct {
	source    string
	component string
}

type eventKey struct {
	code     string
	eventID  string
	label    string
	sourceID string
	severity string
}

// New creates a configured Fronius Prometheus Collector.
func New(opts Options) *Collector {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opts.ScrapeTimeout <= 0 {
		opts.ScrapeTimeout = 10 * time.Second
	}
	if opts.InverterLabelID == "" {
		opts.InverterLabelID = "1"
	}

	c := &Collector{
		modbus:              opts.Modbus,
		solarAPI:            opts.SolarAPI,
		enableSolarAPI:      opts.EnableSolarAPI,
		enableInternal:      opts.EnableInternal,
		scrapeTimeout:       opts.ScrapeTimeout,
		invLabelID:          opts.InverterLabelID,
		logger:              opts.Logger,
		errCounters:         make(map[errKey]float64),
		knownEvents:         make(map[eventKey]struct{}),
		seenEventUUIDs:      make(map[string]struct{}),
		eventOccurrencesMap: make(map[eventKey]float64),
		eventLastTSMap:      make(map[eventKey]int64),
	}

	reg := func(name, help string, labels ...string) *prometheus.Desc {
		d := prometheus.NewDesc(prometheus.BuildFQName(namespace, "", name), help, labels, nil)
		c.descs = append(c.descs, d)
		return d
	}

	// Health & scrape
	c.up = reg("up", "[exporter] Whether the last scrape of the given Fronius data source succeeded (1=up, 0=down).", "source")
	c.scrapeDuration = reg("scrape_duration_seconds", "[exporter] Duration of the Fronius scrape in seconds.", "source")
	c.scrapeErrors = reg("scrape_errors_total", "[exporter] Total number of scrape errors by source and component.", "source", "component")

	// Site power flow
	c.siteInfo = reg("site_info", "[solar_api] Site operating mode and meter location metadata.", "mode", "meter_location")
	c.sitePowerPV = reg("site_power_pv_watts", "[solar_api] Total site photovoltaic generation power in Watts.")
	c.sitePowerGrid = reg("site_power_grid_watts", "[solar_api] Site grid power in Watts (positive = importing from grid, negative = exporting to grid).")
	c.sitePowerBattery = reg("site_power_battery_watts", "[solar_api] Site battery power in Watts (positive = discharging, negative = charging).")
	c.sitePowerLoad = reg("site_power_load_watts", "[solar_api] Calculated site household load power in Watts (Fronius sign convention: negative = consuming).")
	c.sitePowerLoadPhase = reg("site_power_load_phase_watts", "[internal_api; fallback: modbus/solar_api] Calculated site household active load power per phase in Watts (positive = consuming).", "phase")
	c.sitePowerFlow = reg("site_power_flow_watts", "[solar_api] Non-negative AC-congruent site power flow breakdown in Watts by flow direction (pv, load, consumed, from_battery, to_battery, to_grid, from_grid).", "flow")
	c.siteAutonomyRatio = reg("site_autonomy_ratio", "[solar_api] Relative site energy autonomy ratio (0 to 1).")
	c.siteSelfConsumpRatio = reg("site_self_consumption_ratio", "[solar_api] Relative site PV self-consumption ratio (0 to 1).")
	c.siteBackupMode = reg("site_backup_mode", "[solar_api] Whether the inverter is currently operating in off-grid backup mode (1=active, 0=inactive).")
	c.siteBatteryStandby = reg("site_battery_standby", "[solar_api] Whether the battery system is currently in standby (1=standby, 0=active).")
	c.siteEnergyTotal = reg("site_energy_watthours_total", "[solar_api] Lifetime total energy generated at the site in Watt-hours.")
	c.siteEnergyDay = reg("site_energy_day_watthours", "[solar_api] Energy generated at the site today in Watt-hours (omitted on GEN24 where null).")
	c.siteEnergyYear = reg("site_energy_year_watthours", "[solar_api] Energy generated at the site this year in Watt-hours (omitted on GEN24 where null).")

	// Inverter
	c.invInfo = reg("inverter_info", "[modbus] Inverter hardware and firmware metadata (SunSpec Model 1).", "inverter", "manufacturer", "model", "options", "version", "serial")
	c.invPowerActive = reg("inverter_power_active_watts", "[modbus; fallback: solar_api] Inverter AC active power in Watts.", "inverter")
	c.invPowerApparent = reg("inverter_power_apparent_volt_amperes", "[modbus; fallback: solar_api] Inverter AC apparent power in Volt-Amperes.", "inverter")
	c.invPowerReactive = reg("inverter_power_reactive_volt_amperes_reactive", "[modbus] Inverter AC reactive power in VAr.", "inverter")
	c.invPowerFactor = reg("inverter_power_factor", "[modbus] Inverter AC power factor normalized to [-1, 1].", "inverter")
	c.invFrequency = reg("inverter_frequency_hertz", "[modbus; fallback: solar_api] Inverter AC grid frequency in Hertz.", "inverter")
	c.invCurrentACTotal = reg("inverter_current_ac_total_amperes", "[modbus; fallback: solar_api] Inverter total AC current in Amperes.", "inverter")
	c.invCurrentACPhase = reg("inverter_current_ac_amperes", "[modbus; fallback: solar_api] Inverter per-phase AC current in Amperes.", "inverter", "phase")
	c.invVoltageACPhase = reg("inverter_voltage_ac_volts", "[modbus; fallback: solar_api] Inverter phase-to-neutral AC voltage in Volts.", "inverter", "phase")
	c.invVoltageACPhase2Phase = reg("inverter_voltage_ac_phase_to_phase_volts", "[modbus] Inverter phase-to-phase AC voltage in Volts.", "inverter", "phases")
	c.invEnergyTotal = reg("inverter_energy_watthours_total", "[modbus; fallback: solar_api] Inverter lifetime AC energy produced in Watt-hours.", "inverter")
	c.invDCCurrent = reg("inverter_dc_current_amperes", "[modbus] Inverter aggregate DC current in Amperes.", "inverter")
	c.invDCVoltage = reg("inverter_dc_voltage_volts", "[modbus] Inverter aggregate DC voltage in Volts.", "inverter")
	c.invDCPower = reg("inverter_dc_power_watts", "[modbus] Inverter aggregate DC power in Watts.", "inverter")
	c.invTemperature = reg("inverter_temperature_celsius", "[modbus: cabinet/heatsink/transformer/other; internal_api: cabinet fallback, module_*] Inverter internal temperature in degrees Celsius.", "inverter", "sensor")
	c.invOperatingState = reg("inverter_operating_state", "[modbus] SunSpec inverter operating state (1=Off, 2=Sleeping, 3=Starting, 4=MPPT, 5=Throttled, 6=ShuttingDown, 7=Fault, 8=Standby).", "inverter")
	c.invVendorState = reg("inverter_vendor_state", "[modbus] Fronius vendor-specific operating state from SunSpec.", "inverter")
	c.invEvents = reg("inverter_events_bitmask", "[modbus] SunSpec inverter event bitmask.", "inverter", "register")
	c.invRatedPowerActive = reg("inverter_rated_power_active_watts", "[modbus] Inverter nameplate continuous active power rating in Watts (SunSpec Model 120).", "inverter")
	c.invRatedPowerApparent = reg("inverter_rated_power_apparent_volt_amperes", "[modbus] Inverter nameplate continuous apparent power rating in VA (SunSpec Model 120).", "inverter")
	c.invRatedCurrent = reg("inverter_rated_current_amperes", "[modbus] Inverter nameplate continuous AC current rating in Amperes (SunSpec Model 120).", "inverter")
	c.invInsulationResistance = reg("inverter_insulation_resistance_ohms", "[modbus; fallback: internal_api] PV DC insulation resistance to ground in Ohms.", "inverter")
	c.invConnectionStatus = reg("inverter_connection_status_bitmask", "[modbus] SunSpec Model 122 subsystem connection status bitmask.", "inverter", "subsystem")
	c.invActiveControl = reg("inverter_active_control_bitmask", "[modbus] SunSpec Model 122 active inverter control modes bitmask.", "inverter")
	c.invActivePowerLimit = reg("inverter_active_power_limit_ratio", "[modbus] SunSpec Model 123 active power limit setpoint ratio (0 to 1).", "inverter")
	c.invActivePowerLimitEna = reg("inverter_active_power_limit_enabled", "[modbus] Whether SunSpec Model 123 active power limit is enabled (1=enabled, 0=disabled).", "inverter")
	c.invStatusCode = reg("inverter_status_code", "[solar_api] Fronius inverter DeviceStatus.StatusCode.", "inverter", "state")
	c.invErrorCode = reg("inverter_error_code", "[solar_api] Fronius inverter DeviceStatus.ErrorCode (0=no error).", "inverter")
	c.invBatteryModeInfo = reg("inverter_battery_mode_info", "[solar_api] Fronius inverter Battery_Mode metadata.", "inverter", "mode")
	c.invFanSpeedRatio = reg("inverter_fan_speed_ratio", "[internal_api] Inverter cooling fan duty cycle ratio (0 to 1).", "inverter", "fan")
	c.invUptimeSeconds = reg("inverter_uptime_seconds_total", "[internal_api] Inverter cumulative uptime in seconds.", "inverter")
	c.invBackupUptimeSeconds = reg("inverter_backup_uptime_seconds_total", "[internal_api] Inverter cumulative backup-mode uptime in seconds.", "inverter")
	c.invDCLinkVoltage = reg("inverter_dc_link_voltage_volts", "[internal_api] Inverter internal DC link voltage in Volts.", "inverter")
	c.invBatEnergyCharged = reg("inverter_battery_energy_charged_watthours_total", "[internal_api] Inverter DC-side cumulative energy charged into battery in Watt-hours.", "inverter")
	c.invBatEnergyDischarged = reg("inverter_battery_energy_discharged_watthours_total", "[internal_api] Inverter DC-side cumulative energy discharged from battery in Watt-hours.", "inverter")
	c.invSurplusPowerAvail = reg("inverter_surplus_power_available", "[internal_api] Whether inverter power manager reports surplus PV power available (1=yes, 0=no).", "inverter")
	c.invBackupModeType = reg("inverter_backup_mode_type", "[internal_api] Configured emergency backup power mode (0=Off, 1=FullBackup, 2=PvPoint, 3=PvPointComfort, 4=BackupSupport).", "inverter")
	c.invIsoWarnThreshold = reg("inverter_insulation_warning_threshold_ohms", "[internal_api] Configured PV DC insulation resistance warning threshold in Ohms.", "inverter")
	c.invIsoWarnEnabled = reg("inverter_insulation_warning_enabled", "[internal_api] Whether PV DC insulation resistance warning is enabled (1=enabled, 0=disabled).", "inverter")
	c.invStandby = reg("inverter_standby", "[internal_api] Whether the inverter is currently in standby state (1=standby, 0=active).", "inverter")

	// MPPT / DC channels
	c.mpptVoltage = reg("mppt_voltage_volts", "[modbus; fallback: solar_api] DC channel voltage in Volts (PV strings and GEN24 battery charge/discharge paths).", "inverter", "module", "name")
	c.mpptCurrent = reg("mppt_current_amperes", "[modbus; fallback: solar_api] DC channel current in Amperes.", "inverter", "module", "name")
	c.mpptPower = reg("mppt_power_watts", "[modbus] DC channel power in Watts (SunSpec Model 160).", "inverter", "module", "name")
	c.mpptEnergyTotal = reg("mppt_energy_watthours_total", "[modbus] DC channel lifetime cumulative energy in Watt-hours (SunSpec Model 160).", "inverter", "module", "name")
	c.mpptState = reg("mppt_operating_state", "[modbus] SunSpec Model 160 DC channel operating state.", "inverter", "module", "name")
	c.mpptTemperature = reg("mppt_temperature_celsius", "[modbus] SunSpec Model 160 DC channel temperature in degrees Celsius.", "inverter", "module", "name")
	c.mpptEvents = reg("mppt_events_bitmask", "[modbus] SunSpec Model 160 DC channel event bitmask.", "inverter", "module", "name")
	c.mpptConnectedPeakPower = reg("mppt_connected_peak_power_watts", "[internal_api] Configured connected PV string peak power (Wp) per MPPT input.", "inverter", "module")
	c.mpptDynamicPeakMode = reg("mppt_dynamic_peak_mode", "[internal_api] Configured Fronius Dynamic Peak Manager shadow management mode per MPPT (0=off, 1=on, 2=on_mlsd).", "inverter", "module")

	// Storage / Battery
	c.storInfo = reg("storage_info", "[solar_api] Battery storage system hardware metadata (e.g., BYD HVS+).", "storage", "manufacturer", "model", "serial")
	c.storSoCRatio = reg("storage_soc_ratio", "[modbus; fallback: solar_api] Battery state of charge ratio (0 to 1).", "storage")
	c.storChargeStatus = reg("storage_charge_status", "[modbus] SunSpec Model 124 battery charging state (1=Off, 2=Empty, 3=Discharging, 4=Charging, 5=Full, 6=Holding, 7=Testing).", "storage")
	c.storMinReserveRatio = reg("storage_min_reserve_ratio", "[modbus; fallback: internal_api] Configured minimum battery state-of-charge reserve ratio (0 to 1, SunSpec Model 124).", "storage")
	c.storMaxChargePower = reg("storage_max_charge_power_watts", "[modbus] Reference maximum storage charge power (WChaMax) in Watts (SunSpec Model 124).", "storage")
	c.storChargeRateLimit = reg("storage_charge_rate_limit_ratio", "[modbus] SunSpec Model 124 charge rate limit fraction (InWRte / 100).", "storage")
	c.storDischargeRateLimit = reg("storage_discharge_rate_limit_ratio", "[modbus] SunSpec Model 124 discharge rate limit fraction (OutWRte / 100).", "storage")
	c.storControlMode = reg("storage_control_mode_bitmask", "[modbus] SunSpec Model 124 storage control mode bitmask (bit 0=charge limit, bit 1=discharge limit).", "storage")
	c.storGridChargingEna = reg("storage_grid_charging_enabled", "[modbus] SunSpec Model 124 grid charging setting (0=PV only, 1=grid charging allowed).", "storage")
	c.storVoltageDC = reg("storage_voltage_dc_volts", "[solar_api; fallback: modbus] Battery DC bus voltage in Volts.", "storage")
	c.storCurrentDC = reg("storage_current_dc_amperes", "[solar_api] Battery DC current in Amperes.", "storage")
	c.storCellTemp = reg("storage_cell_temperature_celsius", "[solar_api] Battery cell temperature reported by BMS in degrees Celsius.", "storage")
	c.storCellTempMin = reg("storage_cell_temperature_min_celsius", "[internal_api] Minimum battery cell temperature in degrees Celsius.", "storage")
	c.storCellTempMax = reg("storage_cell_temperature_max_celsius", "[internal_api] Maximum battery cell temperature in degrees Celsius.", "storage")
	c.storAmbientTemp = reg("storage_ambient_temperature_celsius", "[internal_api] Battery ambient temperature in degrees Celsius.", "storage")
	c.storCapacityMax = reg("storage_capacity_maximum_watthours", "[solar_api] Current maximum usable battery capacity reported by BMS in Watt-hours.", "storage")
	c.storEnergyRemaining = reg("storage_energy_remaining_watthours", "[internal_api] Estimated energy currently stored in the battery in Watt-hours.", "storage")
	c.storCapacityDesigned = reg("storage_capacity_designed_watthours", "[solar_api] Nominal nameplate battery capacity in Watt-hours.", "storage")
	c.storCellStatus = reg("storage_cell_status", "[solar_api] Battery cell status code.", "storage")
	c.storEnabled = reg("storage_enabled", "[solar_api] Whether the battery storage device is enabled (1=enabled, 0=disabled).", "storage")
	c.storSoHRatio = reg("storage_soh_ratio", "[internal_api] Battery state of health ratio (0 to 1).", "storage")
	c.storEnergyCharged = reg("storage_energy_charged_watthours_total", "[internal_api] Battery BMS lifetime charged energy in Watt-hours.", "storage")
	c.storEnergyDischarged = reg("storage_energy_discharged_watthours_total", "[internal_api] Battery BMS lifetime discharged energy in Watt-hours.", "storage")
	c.storChargePowerLimit = reg("storage_power_charge_limit_watts", "[internal_api] Dynamic BMS maximum charge power limit in Watts.", "storage")
	c.storDischargePowerLim = reg("storage_power_discharge_limit_watts", "[internal_api] Dynamic BMS maximum discharge power limit in Watts.", "storage")
	c.storStatusBitmask = reg("storage_status_bitmask", "[internal_api] Battery/BMS internal status bitmask.", "storage", "subsystem")
	c.storWarningCode = reg("storage_warning_code", "[internal_api] Battery BMS warning code.", "storage")
	c.storMaxSoCLimitRatio = reg("storage_max_soc_limit_ratio", "[internal_api] Configured maximum battery charge state-of-charge limit ratio (0 to 1, BAT_M0_SOC_MAX).", "storage")
	c.storMinSoCLimitRatio = reg("storage_min_soc_limit_ratio", "[internal_api] Configured minimum battery state-of-charge limit ratio (0 to 1, BAT_M0_SOC_MIN).", "storage")
	c.storBackupReserveRatio = reg("storage_backup_reserve_ratio", "[internal_api] Configured emergency backup power reserved state-of-charge ratio (0 to 1, HYB_BACKUP_RESERVED).", "storage")
	c.storBackupCritSoCRatio = reg("storage_backup_critical_soc_ratio", "[internal_api] Configured critical state-of-charge floor during backup operation (0 to 1, HYB_BACKUP_CRITICALSOC).", "storage")
	c.storSoCModeInfo = reg("storage_soc_mode_info", "[internal_api] Configured battery SoC limit mode metadata (manual or auto, BAT_M0_SOC_MODE).", "storage", "mode")
	c.storCalibrationEnabled = reg("storage_calibration_enabled", "[internal_api] Whether battery calibration mode is enabled (1=enabled, 0=disabled, BAT_CALIBRATION).", "storage")
	c.storServiceModeEnabled = reg("storage_service_mode_enabled", "[internal_api] Whether battery service mode is enabled (1=enabled, 0=disabled, BAT_SERVICE_ON).", "storage")
	c.storCfgGridChargingEna = reg("storage_config_grid_charging_enabled", "[internal_api] WebUI configured allow-charging-from-public-grid toggle (1=enabled, 0=disabled, HYB_EVU_CHARGEFROMGRID).", "storage")
	c.storCfgACChargingEna = reg("storage_config_ac_charging_enabled", "[internal_api] WebUI configured allow-charging-from-AC-generators toggle (1=enabled, 0=disabled, HYB_BM_CHARGEFROMAC).", "storage")
	c.storSupportSoCActive = reg("storage_support_soc_active", "[internal_api] Whether Fronius Support-SoC feature is active (1=active, 0=inactive, supportSocActive).", "storage")
	c.storSupportSoCRatio = reg("storage_support_soc_ratio", "[internal_api] Configured Fronius Support-SoC target ratio (0 to 1, supportSoc).", "storage")
	c.storNightPreservationRatio = reg("storage_night_preservation_soc_ratio", "[internal_api] Configured battery night preservation minimum state-of-charge ratio (0 to 1, GetNightPreservationLimit).", "storage")

	// Smart Meter
	c.meterInfo = reg("meter_info", "[modbus; fallback: solar_api] Smart Meter hardware metadata.", "meter", "manufacturer", "model", "version", "serial")
	c.meterLocation = reg("meter_location", "[solar_api] Smart Meter installation location code (0=grid feed-in point, 1=consumption path).", "meter")
	c.meterPowerActiveTotal = reg("meter_power_active_total_watts", "[modbus; fallback: solar_api] Smart Meter total real active power in Watts (positive = grid import, negative = grid export).", "meter")
	c.meterPowerActivePhase = reg("meter_power_active_watts", "[modbus; fallback: solar_api] Smart Meter per-phase real active power in Watts.", "meter", "phase")
	c.meterPowerApparentTotal = reg("meter_power_apparent_total_volt_amperes", "[modbus; fallback: solar_api] Smart Meter total apparent power in VA.", "meter")
	c.meterPowerApparentPhase = reg("meter_power_apparent_volt_amperes", "[modbus; fallback: solar_api] Smart Meter per-phase apparent power in VA.", "meter", "phase")
	c.meterPowerReactiveTotal = reg("meter_power_reactive_total_volt_amperes_reactive", "[modbus; fallback: solar_api] Smart Meter total reactive power in VAr.", "meter")
	c.meterPowerReactivePhase = reg("meter_power_reactive_volt_amperes_reactive", "[modbus; fallback: solar_api] Smart Meter per-phase reactive power in VAr.", "meter", "phase")
	c.meterPowerFactorTotal = reg("meter_power_factor", "[modbus; fallback: solar_api] Smart Meter total power factor normalized to [-1, 1].", "meter")
	c.meterPowerFactorPhase = reg("meter_phase_power_factor", "[modbus; fallback: solar_api] Smart Meter per-phase power factor normalized to [-1, 1].", "meter", "phase")
	c.meterCurrentACTotal = reg("meter_current_ac_total_amperes", "[modbus; fallback: solar_api] Smart Meter total AC current in Amperes.", "meter")
	c.meterCurrentACPhase = reg("meter_current_ac_amperes", "[modbus; fallback: solar_api] Smart Meter per-phase AC current in Amperes.", "meter", "phase")
	c.meterVoltageLNAvg = reg("meter_voltage_ac_average_volts", "[modbus] Smart Meter average phase-to-neutral AC voltage in Volts.", "meter")
	c.meterVoltageLNPhase = reg("meter_voltage_ac_volts", "[modbus; fallback: solar_api] Smart Meter phase-to-neutral AC voltage in Volts.", "meter", "phase")
	c.meterVoltageLLAvg = reg("meter_voltage_ac_phase_to_phase_average_volts", "[modbus] Smart Meter average phase-to-phase AC voltage in Volts.", "meter")
	c.meterVoltageLLPhase = reg("meter_voltage_ac_phase_to_phase_volts", "[modbus; fallback: solar_api] Smart Meter phase-to-phase AC voltage in Volts.", "meter", "phases")
	c.meterFrequency = reg("meter_frequency_hertz", "[modbus; fallback: solar_api] Smart Meter AC grid frequency in Hertz.", "meter")
	c.meterEnergyImportTotal = reg("meter_energy_import_watthours_total", "[modbus; fallback: solar_api] Smart Meter lifetime total active energy imported from grid in Watt-hours.", "meter")
	c.meterEnergyImportPhase = reg("meter_phase_energy_import_watthours_total", "[modbus] Smart Meter per-phase active energy imported from grid in Watt-hours.", "meter", "phase")
	c.meterEnergyExportTotal = reg("meter_energy_export_watthours_total", "[modbus; fallback: solar_api] Smart Meter lifetime total active energy exported to grid in Watt-hours.", "meter")
	c.meterEnergyExportPhase = reg("meter_phase_energy_export_watthours_total", "[modbus] Smart Meter per-phase active energy exported to grid in Watt-hours.", "meter", "phase")
	c.meterEnergyImportApparent = reg("meter_energy_import_apparent_voltamperehours_total", "[modbus] Smart Meter lifetime apparent energy imported in VAh.", "meter")
	c.meterEnergyExportApparent = reg("meter_energy_export_apparent_voltamperehours_total", "[modbus] Smart Meter lifetime apparent energy exported in VAh.", "meter")
	c.meterEnergyReactive = reg("meter_energy_reactive_varhours_total", "[modbus; fallback: solar_api] Smart Meter lifetime reactive energy in VArh.", "meter", "quadrant")
	c.meterEvents = reg("meter_events_bitmask", "[modbus] SunSpec Smart Meter event bitmask.", "meter")

	// Ohmpilot
	c.ohmpilotInfo = reg("ohmpilot_info", "[solar_api] Fronius Ohmpilot hardware metadata.", "ohmpilot", "manufacturer", "model", "serial", "hardware", "software")
	c.ohmpilotPowerActive = reg("ohmpilot_power_active_watts", "[solar_api] Fronius Ohmpilot active heating power in Watts.", "ohmpilot")
	c.ohmpilotEnergyConsumed = reg("ohmpilot_energy_consumed_watthours_total", "[solar_api] Fronius Ohmpilot lifetime energy consumed in Watt-hours.", "ohmpilot")
	c.ohmpilotTemperature = reg("ohmpilot_temperature_celsius", "[solar_api] Fronius Ohmpilot temperature sensor reading in degrees Celsius.", "ohmpilot", "channel")
	c.ohmpilotStateCode = reg("ohmpilot_state_code", "[solar_api] Fronius Ohmpilot operating state code.", "ohmpilot")
	c.ohmpilotErrorCode = reg("ohmpilot_error_code", "[solar_api] Fronius Ohmpilot error code.", "ohmpilot")

	// GEN24 service events / simultaneous error conditions (/api/status/events)
	c.eventActive = reg("event_active", "[internal_api] Whether a GEN24 service event / error condition is currently active (1=active, 0=inactive/resolved).", "code", "event_id", "label", "source_id", "severity")
	c.eventOccurrences = reg("event_occurrences_total", "[internal_api] Monotonic count of distinct service event occurrences observed from GEN24 /api/status/events (catches transient glitches between scrapes).", "code", "event_id", "label", "source_id", "severity")
	c.eventLastTS = reg("event_last_timestamp_seconds", "[internal_api] Unix timestamp of the most recent occurrence of a GEN24 service event.", "code", "event_id", "label", "source_id", "severity")
	c.eventsActiveCnt = reg("events_active_count", "[internal_api] Total number of currently active GEN24 service event conditions.")

	// GEN24 system/status/cloud internal API metrics
	c.deviceStatus = reg("device_status", "[internal_api] Operational status code reported by GEN24 /api/status/devices for each subsystem.", "type", "id")
	c.deviceStatusInfo = reg("device_status_info", "[internal_api] Operational status message metadata reported by GEN24 /api/status/devices.", "type", "id", "status_message")
	c.firmwareInfo = reg("firmware_info", "[internal_api] GEN24 subsystem firmware version metadata from /api/status/version.", "component", "version")
	c.networkIfaceConnected = reg("network_interface_connected", "[internal_api] Whether a GEN24 network interface is connected (1=connected, 0=disconnected).", "interface", "mode")
	c.firmwareUpdateRunning = reg("firmware_update_running", "[internal_api] Whether a GEN24 firmware update is currently in progress (1=running, 0=idle).")
	c.cloudMQTTConnected = reg("cloud_mqtt_connected", "[internal_api] Whether GEN24 Solar.web cloud MQTT connection is active (1=connected, 0=disconnected).")

	return c
}

// Describe sends all metric descriptors to Prometheus.
func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range c.descs {
		ch <- d
	}
}

// Collect scrapes the configured Fronius sources concurrently and emits deduplicated metrics.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	totalStart := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), c.scrapeTimeout)
	defer cancel()

	var (
		modbusSnap   *modbusclient.Snapshot
		modbusDur    time.Duration
		solarSnap    *solarapi.Snapshot
		solarDur     time.Duration
		internalSnap *solarapi.InternalSnapshot
		internalDur  time.Duration
		wg           sync.WaitGroup
	)

	if c.modbus != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t0 := time.Now()
			modbusSnap = c.modbus.Scrape(ctx)
			modbusDur = time.Since(t0)
		}()
	}

	if c.solarAPI != nil && c.enableSolarAPI {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t0 := time.Now()
			solarSnap = c.solarAPI.Scrape(ctx, solarapi.ScrapeOptions{
				IncludeInverter3P: c.modbus == nil,
			})
			solarDur = time.Since(t0)
		}()
	}

	if c.solarAPI != nil && c.enableInternal {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t0 := time.Now()
			internalSnap = c.solarAPI.ScrapeInternal(ctx)
			internalDur = time.Since(t0)
		}()
	}

	wg.Wait()

	// Track which metric families have already been emitted by Modbus to avoid duplicates.
	state := &scrapeState{
		invEnergyEmitted:      make(map[string]bool),
		invInfoEmitted:        make(map[string]bool),
		invIsoEmitted:         make(map[string]bool),
		invCabinetTempEmitted: make(map[string]bool),
		storSoCEmitted:        make(map[string]bool),
		storMinReserveEmitted: make(map[string]bool),
		storVoltEmitted:       make(map[string]bool),
		modbusMeterIDs:        make(map[string]bool),
		modbusInverterIDs:     make(map[string]bool),
	}

	// Emit Modbus TCP metrics (primary source for electrical, MPPT, storage control, meter).
	if c.modbus != nil && modbusSnap != nil {
		ch <- prometheus.MustNewConstMetric(c.scrapeDuration, prometheus.GaugeValue, modbusDur.Seconds(), "modbus")
		if modbusSnap.InverterErr != nil {
			c.incError("modbus", "inverter")
			ch <- prometheus.MustNewConstMetric(c.up, prometheus.GaugeValue, 0, "modbus")
		} else {
			ch <- prometheus.MustNewConstMetric(c.up, prometheus.GaugeValue, 1, "modbus")
			c.emitModbusInverter(ch, modbusSnap.Inverter, solarSnap, state)
		}
		for unitID := range modbusSnap.MeterErrors {
			c.incError("modbus", fmt.Sprintf("meter_%d", unitID))
		}
		for i := range modbusSnap.Meters {
			c.emitModbusMeter(ch, &modbusSnap.Meters[i], state)
		}
	}

	// Emit Solar API v1 metrics (site powerflow, BYD BMS telemetry, status/error, Ohmpilot, and fallbacks).
	if c.solarAPI != nil && c.enableSolarAPI && solarSnap != nil {
		ch <- prometheus.MustNewConstMetric(c.scrapeDuration, prometheus.GaugeValue, solarDur.Seconds(), "solar_api")
		if solarSnap.AnySuccess() {
			ch <- prometheus.MustNewConstMetric(c.up, prometheus.GaugeValue, 1, "solar_api")
		} else {
			ch <- prometheus.MustNewConstMetric(c.up, prometheus.GaugeValue, 0, "solar_api")
		}
		for endpoint := range solarSnap.Errors {
			c.incError("solar_api", endpoint)
		}
		c.emitSolarAPI(ch, solarSnap, state)
	}

	// Emit optional opt-in GEN24 internal API metrics (BYD SOH, min/max cell temp, fan speed, uptime).
	if c.solarAPI != nil && c.enableInternal && internalSnap != nil {
		ch <- prometheus.MustNewConstMetric(c.scrapeDuration, prometheus.GaugeValue, internalDur.Seconds(), "internal_api")
		if internalSnap.AnySuccess() {
			ch <- prometheus.MustNewConstMetric(c.up, prometheus.GaugeValue, 1, "internal_api")
		} else {
			ch <- prometheus.MustNewConstMetric(c.up, prometheus.GaugeValue, 0, "internal_api")
		}
		for endpoint := range internalSnap.Errors {
			c.incError("internal_api", endpoint)
		}
		c.emitInternalAPI(ch, internalSnap, state)
	}

	c.emitSiteLoadPerPhase(ch, modbusSnap, solarSnap, internalSnap)

	ch <- prometheus.MustNewConstMetric(c.scrapeDuration, prometheus.GaugeValue, time.Since(totalStart).Seconds(), "total")
	c.emitErrorCounters(ch)
}

type scrapeState struct {
	modbusInverterIDs     map[string]bool
	invEnergyEmitted      map[string]bool
	invInfoEmitted        map[string]bool
	invIsoEmitted         map[string]bool
	invCabinetTempEmitted map[string]bool
	storSoCEmitted        map[string]bool
	storMinReserveEmitted map[string]bool
	storVoltEmitted       map[string]bool
	modbusMeterIDs        map[string]bool
}

func (c *Collector) emitModbusInverter(ch chan<- prometheus.Metric, inv *modbusclient.InverterData, solarSnap *solarapi.Snapshot, state *scrapeState) {
	if inv == nil {
		return
	}
	invID := strconv.Itoa(int(inv.UnitID))
	state.modbusInverterIDs[invID] = true

	if cm := inv.Common; cm != nil {
		ch <- prometheus.MustNewConstMetric(c.invInfo, prometheus.GaugeValue, 1,
			invID, cm.Manufacturer, cm.Model, cm.Options, cm.Version, cm.SerialNumber)
		state.invInfoEmitted[invID] = true
	}

	// Prefer 64-bit Model 122 ActWh > Solar API float64 TOTAL_ENERGY > Model 113 float32 WH.
	if ext := inv.ExtendedStatus; ext != nil {
		if ext.ActiveEnergyWh != nil && *ext.ActiveEnergyWh >= 0 {
			emitCounter(ch, c.invEnergyTotal, ext.ActiveEnergyWh, invID)
			state.invEnergyEmitted[invID] = true
		}
		emitUint16(ch, c.invConnectionStatus, ext.PVConn, invID, "pv")
		emitUint16(ch, c.invConnectionStatus, ext.StorConn, invID, "storage")
		emitUint16(ch, c.invConnectionStatus, ext.ECPConn, invID, "grid")
		emitUint32(ch, c.invActiveControl, ext.ActiveControlFlags, invID)
		if ext.InsulationResistance != nil {
			emitGauge(ch, c.invInsulationResistance, ext.InsulationResistance, invID)
			state.invIsoEmitted[invID] = true
		}
	}

	if m := inv.Inverter; m != nil {
		emitGauge(ch, c.invPowerActive, m.PowerActive, invID)
		emitGauge(ch, c.invPowerApparent, m.PowerApparent, invID)
		emitGauge(ch, c.invPowerReactive, m.PowerReactive, invID)
		emitGauge(ch, c.invPowerFactor, m.PowerFactor, invID)
		emitGauge(ch, c.invFrequency, m.Frequency, invID)
		emitGauge(ch, c.invCurrentACTotal, m.CurrentTotal, invID)
		emitGauge(ch, c.invCurrentACPhase, m.CurrentL1, invID, "L1")
		emitGauge(ch, c.invCurrentACPhase, m.CurrentL2, invID, "L2")
		emitGauge(ch, c.invCurrentACPhase, m.CurrentL3, invID, "L3")
		emitGauge(ch, c.invVoltageACPhase, m.VoltageL1N, invID, "L1")
		emitGauge(ch, c.invVoltageACPhase, m.VoltageL2N, invID, "L2")
		emitGauge(ch, c.invVoltageACPhase, m.VoltageL3N, invID, "L3")
		emitGauge(ch, c.invVoltageACPhase2Phase, m.VoltageL1L2, invID, "L1-L2")
		emitGauge(ch, c.invVoltageACPhase2Phase, m.VoltageL2L3, invID, "L2-L3")
		emitGauge(ch, c.invVoltageACPhase2Phase, m.VoltageL3L1, invID, "L3-L1")

		if !state.invEnergyEmitted[invID] {
			// Check if Solar API already gave us higher-precision float64 TOTAL_ENERGY for this inverter.
			var solarTotal *float64
			if solarSnap != nil {
				if common, ok := solarSnap.InverterCommon[invID]; ok && common.TotalEnergy.Value != nil {
					solarTotal = common.TotalEnergy.Value
				}
			}
			if solarTotal != nil && *solarTotal >= 0 {
				emitCounter(ch, c.invEnergyTotal, solarTotal, invID)
				state.invEnergyEmitted[invID] = true
			} else if m.EnergyTotalWh != nil && *m.EnergyTotalWh >= 0 {
				emitCounter(ch, c.invEnergyTotal, m.EnergyTotalWh, invID)
				state.invEnergyEmitted[invID] = true
			}
		}

		emitGauge(ch, c.invDCCurrent, m.DCCurrent, invID)
		emitGauge(ch, c.invDCVoltage, m.DCVoltage, invID)
		emitGauge(ch, c.invDCPower, m.DCPower, invID)

		if m.TempCabinet != nil {
			emitGauge(ch, c.invTemperature, m.TempCabinet, invID, "cabinet")
			state.invCabinetTempEmitted[invID] = true
		}
		emitGauge(ch, c.invTemperature, m.TempHeatsink, invID, "heatsink")
		emitGauge(ch, c.invTemperature, m.TempTransformer, invID, "transformer")
		emitGauge(ch, c.invTemperature, m.TempOther, invID, "other")

		emitUint16(ch, c.invOperatingState, m.State, invID)
		emitUint16(ch, c.invVendorState, m.VendorState, invID)
		emitUint32(ch, c.invEvents, m.Event1, invID, "evt1")
		emitUint32(ch, c.invEvents, m.Event2, invID, "evt2")
		emitUint32(ch, c.invEvents, m.VendorEvt1, invID, "vendor1")
		emitUint32(ch, c.invEvents, m.VendorEvt2, invID, "vendor2")
		emitUint32(ch, c.invEvents, m.VendorEvt3, invID, "vendor3")
		emitUint32(ch, c.invEvents, m.VendorEvt4, invID, "vendor4")
	}

	if np := inv.Nameplate; np != nil {
		emitGauge(ch, c.invRatedPowerActive, np.MaxActiveW, invID)
		emitGauge(ch, c.invRatedPowerApparent, np.MaxApparentVA, invID)
		emitGauge(ch, c.invRatedCurrent, np.MaxCurrentA, invID)
	}

	if ctrl := inv.Controls; ctrl != nil {
		emitGauge(ch, c.invActivePowerLimit, ctrl.ActivePowerLimPct, invID)
		emitUint16(ch, c.invActivePowerLimitEna, ctrl.ActivePowerLimEna, invID)
	}

	// Model 160: Multiple MPPT + Battery Charge/Discharge DC channels.
	if mppt := inv.MPPT; mppt != nil {
		for _, mod := range mppt.Modules {
			modNum := strconv.Itoa(mod.Index)
			modName := mod.IDStr
			if modName == "" {
				modName = fmt.Sprintf("module_%d", mod.Index)
			}
			emitGauge(ch, c.mpptVoltage, mod.VoltageV, invID, modNum, modName)
			emitGauge(ch, c.mpptCurrent, mod.CurrentA, invID, modNum, modName)
			emitGauge(ch, c.mpptPower, mod.PowerW, invID, modNum, modName)
			emitCounter(ch, c.mpptEnergyTotal, mod.EnergyWh, invID, modNum, modName)
			emitUint16(ch, c.mpptState, mod.State, invID, modNum, modName)
			emitGauge(ch, c.mpptTemperature, mod.Temperature, invID, modNum, modName)
			emitUint32(ch, c.mpptEvents, mod.Events, invID, modNum, modName)
		}
	}

	// Model 124: Basic Storage Control (aligned with Solar API primary storage ID "0").
	if st := inv.Storage; st != nil {
		storID := "0"
		if st.StateOfChargeRatio != nil {
			emitGauge(ch, c.storSoCRatio, st.StateOfChargeRatio, storID)
			state.storSoCEmitted[storID] = true
		}
		emitUint16(ch, c.storChargeStatus, st.ChargeStatus, storID)
		if st.MinReserveRatio != nil {
			emitGauge(ch, c.storMinReserveRatio, st.MinReserveRatio, storID)
			state.storMinReserveEmitted[storID] = true
		}
		emitGauge(ch, c.storMaxChargePower, st.MaxChargePowerW, storID)
		emitGauge(ch, c.storChargeRateLimit, st.ChargeRateRatio, storID)
		emitGauge(ch, c.storDischargeRateLimit, st.DischargeRateRatio, storID)
		emitUint16(ch, c.storControlMode, st.ControlMode, storID)
		emitUint16(ch, c.storGridChargingEna, st.GridChargingEnabled, storID)

		// Prefer Solar API Storage Controller DC voltage if available; otherwise use Model 124 InBatV.
		hasSolarVolt := false
		if solarSnap != nil {
			if sd, ok := solarSnap.Storage[storID]; ok && sd.Controller.VoltageDC != nil {
				hasSolarVolt = true
			}
		}
		if !hasSolarVolt && st.InternalVoltageV != nil {
			emitGauge(ch, c.storVoltageDC, st.InternalVoltageV, storID)
			state.storVoltEmitted[storID] = true
		}
	}
}

func (c *Collector) emitModbusMeter(ch chan<- prometheus.Metric, md *modbusclient.MeterData, state *scrapeState) {
	if md == nil || md.Meter == nil {
		return
	}
	meterID := normalizeMeterUnitID(md.UnitID)
	state.modbusMeterIDs[meterID] = true

	if cm := md.Common; cm != nil {
		ch <- prometheus.MustNewConstMetric(c.meterInfo, prometheus.GaugeValue, 1,
			meterID, cm.Manufacturer, cm.Model, cm.Version, cm.SerialNumber)
	}

	m := md.Meter
	emitGauge(ch, c.meterPowerActiveTotal, m.PowerActiveTotal, meterID)
	emitGauge(ch, c.meterPowerActivePhase, m.PowerActiveL1, meterID, "L1")
	emitGauge(ch, c.meterPowerActivePhase, m.PowerActiveL2, meterID, "L2")
	emitGauge(ch, c.meterPowerActivePhase, m.PowerActiveL3, meterID, "L3")

	emitGauge(ch, c.meterPowerApparentTotal, m.PowerApparentTotal, meterID)
	emitGauge(ch, c.meterPowerApparentPhase, m.PowerApparentL1, meterID, "L1")
	emitGauge(ch, c.meterPowerApparentPhase, m.PowerApparentL2, meterID, "L2")
	emitGauge(ch, c.meterPowerApparentPhase, m.PowerApparentL3, meterID, "L3")

	emitGauge(ch, c.meterPowerReactiveTotal, m.PowerReactiveTotal, meterID)
	emitGauge(ch, c.meterPowerReactivePhase, m.PowerReactiveL1, meterID, "L1")
	emitGauge(ch, c.meterPowerReactivePhase, m.PowerReactiveL2, meterID, "L2")
	emitGauge(ch, c.meterPowerReactivePhase, m.PowerReactiveL3, meterID, "L3")

	emitGauge(ch, c.meterPowerFactorTotal, m.PowerFactorTotal, meterID)
	emitGauge(ch, c.meterPowerFactorPhase, m.PowerFactorL1, meterID, "L1")
	emitGauge(ch, c.meterPowerFactorPhase, m.PowerFactorL2, meterID, "L2")
	emitGauge(ch, c.meterPowerFactorPhase, m.PowerFactorL3, meterID, "L3")

	emitGauge(ch, c.meterCurrentACTotal, m.CurrentTotal, meterID)
	emitGauge(ch, c.meterCurrentACPhase, m.CurrentL1, meterID, "L1")
	emitGauge(ch, c.meterCurrentACPhase, m.CurrentL2, meterID, "L2")
	emitGauge(ch, c.meterCurrentACPhase, m.CurrentL3, meterID, "L3")

	emitGauge(ch, c.meterVoltageLNAvg, m.VoltageLNAvg, meterID)
	emitGauge(ch, c.meterVoltageLNPhase, m.VoltageL1N, meterID, "L1")
	emitGauge(ch, c.meterVoltageLNPhase, m.VoltageL2N, meterID, "L2")
	emitGauge(ch, c.meterVoltageLNPhase, m.VoltageL3N, meterID, "L3")

	emitGauge(ch, c.meterVoltageLLAvg, m.VoltageLLAvg, meterID)
	emitGauge(ch, c.meterVoltageLLPhase, m.VoltageL1L2, meterID, "L1-L2")
	emitGauge(ch, c.meterVoltageLLPhase, m.VoltageL2L3, meterID, "L2-L3")
	emitGauge(ch, c.meterVoltageLLPhase, m.VoltageL3L1, meterID, "L3-L1")

	emitGauge(ch, c.meterFrequency, m.Frequency, meterID)

	emitCounter(ch, c.meterEnergyImportTotal, m.EnergyImportWh, meterID)
	emitCounter(ch, c.meterEnergyImportPhase, m.EnergyImportWhL1, meterID, "L1")
	emitCounter(ch, c.meterEnergyImportPhase, m.EnergyImportWhL2, meterID, "L2")
	emitCounter(ch, c.meterEnergyImportPhase, m.EnergyImportWhL3, meterID, "L3")

	emitCounter(ch, c.meterEnergyExportTotal, m.EnergyExportWh, meterID)
	emitCounter(ch, c.meterEnergyExportPhase, m.EnergyExportWhL1, meterID, "L1")
	emitCounter(ch, c.meterEnergyExportPhase, m.EnergyExportWhL2, meterID, "L2")
	emitCounter(ch, c.meterEnergyExportPhase, m.EnergyExportWhL3, meterID, "L3")

	emitCounter(ch, c.meterEnergyImportApparent, m.EnergyImportVAh, meterID)
	emitCounter(ch, c.meterEnergyExportApparent, m.EnergyExportVAh, meterID)

	emitCounter(ch, c.meterEnergyReactive, m.EnergyReactiveImpQ1, meterID, "import_q1")
	emitCounter(ch, c.meterEnergyReactive, m.EnergyReactiveImpQ2, meterID, "import_q2")
	emitCounter(ch, c.meterEnergyReactive, m.EnergyReactiveExpQ3, meterID, "export_q3")
	emitCounter(ch, c.meterEnergyReactive, m.EnergyReactiveExpQ4, meterID, "export_q4")

	emitUint32(ch, c.meterEvents, m.Events, meterID)
}

func (c *Collector) emitSolarAPI(ch chan<- prometheus.Metric, snap *solarapi.Snapshot, state *scrapeState) {
	// 1. Site power flow (unique to Solar API).
	if pf := snap.PowerFlow; pf != nil {
		s := pf.Site
		ch <- prometheus.MustNewConstMetric(c.siteInfo, prometheus.GaugeValue, 1, s.Mode, s.MeterLocation)
		emitGauge(ch, c.sitePowerPV, s.PowerPV)
		emitGauge(ch, c.sitePowerGrid, s.PowerGrid)
		emitGauge(ch, c.sitePowerBattery, s.PowerAkku)
		emitGauge(ch, c.sitePowerLoad, s.PowerLoad)
		c.emitSitePowerFlows(ch, s)
		emitRatioPercent(ch, c.siteAutonomyRatio, s.RelAutonomy)
		emitRatioPercent(ch, c.siteSelfConsumpRatio, s.RelSelfConsumption)
		emitBool(ch, c.siteBackupMode, s.BackupMode)
		emitBool(ch, c.siteBatteryStandby, s.BatteryStandby)
		emitCounter(ch, c.siteEnergyTotal, s.EnergyTotal)
		emitGauge(ch, c.siteEnergyDay, s.EnergyDay)
		emitGauge(ch, c.siteEnergyYear, s.EnergyYear)

		for _, invID := range sortedStringKeys(pf.Inverters) {
			inv := pf.Inverters[invID]
			if inv.BatteryMode != "" {
				ch <- prometheus.MustNewConstMetric(c.invBatteryModeInfo, prometheus.GaugeValue, 1, invID, inv.BatteryMode)
			}
		}
	}

	// 2. Storage BMS telemetry (unique BYD cell temp, capacity, DC V/A, Details, plus SoC fallback).
	for _, storID := range sortedStringKeys(snap.Storage) {
		ctrl := snap.Storage[storID].Controller
		ch <- prometheus.MustNewConstMetric(c.storInfo, prometheus.GaugeValue, 1,
			storID, ctrl.Details.Manufacturer, ctrl.Details.Model, ctrl.Details.Serial)
		if !state.storSoCEmitted[storID] {
			emitRatioPercent(ch, c.storSoCRatio, ctrl.StateOfChargeRelative, storID)
			if ctrl.StateOfChargeRelative != nil {
				state.storSoCEmitted[storID] = true
			}
		}
		if !state.storVoltEmitted[storID] {
			emitGauge(ch, c.storVoltageDC, ctrl.VoltageDC, storID)
			if ctrl.VoltageDC != nil {
				state.storVoltEmitted[storID] = true
			}
		}
		emitGauge(ch, c.storCurrentDC, ctrl.CurrentDC, storID)
		emitGauge(ch, c.storCellTemp, ctrl.TemperatureCell, storID)
		emitGauge(ch, c.storCapacityMax, ctrl.CapacityMaximum, storID)
		emitGauge(ch, c.storCapacityDesigned, ctrl.DesignedCapacity, storID)
		emitGauge(ch, c.storCellStatus, ctrl.StatusBatteryCell, storID)
		emitGauge(ch, c.storEnabled, ctrl.Enable, storID)
	}

	// 3. Inverter status/error codes (always unique to Solar API) + fallback electrical telemetry if Modbus did not provide this inverter.
	for _, invID := range sortedStringKeys(snap.InverterCommon) {
		d := snap.InverterCommon[invID]
		ch <- prometheus.MustNewConstMetric(c.invStatusCode, prometheus.GaugeValue, float64(d.DeviceStatus.StatusCode),
			invID, d.DeviceStatus.InverterState)
		ch <- prometheus.MustNewConstMetric(c.invErrorCode, prometheus.GaugeValue, float64(d.DeviceStatus.ErrorCode),
			invID)

		if !state.modbusInverterIDs[invID] {
			emitGauge(ch, c.invPowerActive, d.PAC.Value, invID)
			emitGauge(ch, c.invPowerApparent, d.SAC.Value, invID)
			emitGauge(ch, c.invFrequency, d.FAC.Value, invID)
			emitGauge(ch, c.invCurrentACTotal, d.IAC.Value, invID)
			if !state.invEnergyEmitted[invID] {
				emitCounter(ch, c.invEnergyTotal, d.TotalEnergy.Value, invID)
				state.invEnergyEmitted[invID] = true
			}

			// Fallback MPPT DC strings 1..4 from Solar API when Modbus Model 160 is unavailable.
			emitSolarMPPTFallback(ch, c.mpptVoltage, c.mpptCurrent, invID, "1", "MPPT 1", d.UDC.Value, d.IDC.Value)
			emitSolarMPPTFallback(ch, c.mpptVoltage, c.mpptCurrent, invID, "2", "MPPT 2", d.UDC2.Value, d.IDC2.Value)
			emitSolarMPPTFallback(ch, c.mpptVoltage, c.mpptCurrent, invID, "3", "MPPT 3", d.UDC3.Value, d.IDC3.Value)
			emitSolarMPPTFallback(ch, c.mpptVoltage, c.mpptCurrent, invID, "4", "MPPT 4", d.UDC4.Value, d.IDC4.Value)

			if p3, ok := snap.Inverter3P[invID]; ok {
				emitGauge(ch, c.invCurrentACPhase, p3.IACL1.Value, invID, "L1")
				emitGauge(ch, c.invCurrentACPhase, p3.IACL2.Value, invID, "L2")
				emitGauge(ch, c.invCurrentACPhase, p3.IACL3.Value, invID, "L3")
				emitGauge(ch, c.invVoltageACPhase, p3.UACL1.Value, invID, "L1")
				emitGauge(ch, c.invVoltageACPhase, p3.UACL2.Value, invID, "L2")
				emitGauge(ch, c.invVoltageACPhase, p3.UACL3.Value, invID, "L3")
			}
		}
	}

	// 4. Meter metadata (Meter_Location_Current is unique to Solar API) + full fallback if Modbus did not cover this meter.
	for _, meterID := range sortedStringKeys(snap.Meters) {
		m := snap.Meters[meterID]
		emitGauge(ch, c.meterLocation, m.MeterLocationCurrent, meterID)

		if state.modbusMeterIDs[meterID] {
			continue
		}
		ch <- prometheus.MustNewConstMetric(c.meterInfo, prometheus.GaugeValue, 1,
			meterID, m.Details.Manufacturer, m.Details.Model, "", m.Details.Serial)
		emitGauge(ch, c.meterPowerActiveTotal, m.PowerRealPSum, meterID)
		emitGauge(ch, c.meterPowerActivePhase, m.PowerRealPPhase1, meterID, "L1")
		emitGauge(ch, c.meterPowerActivePhase, m.PowerRealPPhase2, meterID, "L2")
		emitGauge(ch, c.meterPowerActivePhase, m.PowerRealPPhase3, meterID, "L3")
		emitGauge(ch, c.meterPowerApparentTotal, m.PowerApparentSSum, meterID)
		emitGauge(ch, c.meterPowerApparentPhase, m.PowerApparentSPhase1, meterID, "L1")
		emitGauge(ch, c.meterPowerApparentPhase, m.PowerApparentSPhase2, meterID, "L2")
		emitGauge(ch, c.meterPowerApparentPhase, m.PowerApparentSPhase3, meterID, "L3")
		emitGauge(ch, c.meterPowerReactiveTotal, m.PowerReactiveQSum, meterID)
		emitGauge(ch, c.meterPowerReactivePhase, m.PowerReactiveQPhase1, meterID, "L1")
		emitGauge(ch, c.meterPowerReactivePhase, m.PowerReactiveQPhase2, meterID, "L2")
		emitGauge(ch, c.meterPowerReactivePhase, m.PowerReactiveQPhase3, meterID, "L3")
		emitGauge(ch, c.meterPowerFactorTotal, m.PowerFactorSum, meterID)
		emitGauge(ch, c.meterPowerFactorPhase, m.PowerFactorPhase1, meterID, "L1")
		emitGauge(ch, c.meterPowerFactorPhase, m.PowerFactorPhase2, meterID, "L2")
		emitGauge(ch, c.meterPowerFactorPhase, m.PowerFactorPhase3, meterID, "L3")
		emitGauge(ch, c.meterCurrentACTotal, m.CurrentACSum, meterID)
		emitGauge(ch, c.meterCurrentACPhase, m.CurrentACPhase1, meterID, "L1")
		emitGauge(ch, c.meterCurrentACPhase, m.CurrentACPhase2, meterID, "L2")
		emitGauge(ch, c.meterCurrentACPhase, m.CurrentACPhase3, meterID, "L3")
		emitGauge(ch, c.meterVoltageLNPhase, m.VoltageACPhase1, meterID, "L1")
		emitGauge(ch, c.meterVoltageLNPhase, m.VoltageACPhase2, meterID, "L2")
		emitGauge(ch, c.meterVoltageLNPhase, m.VoltageACPhase3, meterID, "L3")
		emitGauge(ch, c.meterVoltageLLPhase, m.VoltageACPhaseToPhase12, meterID, "L1-L2")
		emitGauge(ch, c.meterVoltageLLPhase, m.VoltageACPhaseToPhase23, meterID, "L2-L3")
		emitGauge(ch, c.meterVoltageLLPhase, m.VoltageACPhaseToPhase31, meterID, "L3-L1")
		emitGauge(ch, c.meterFrequency, m.FrequencyPhaseAverage, meterID)
		emitCounter(ch, c.meterEnergyImportTotal, m.EnergyRealWACSumConsumed, meterID)
		emitCounter(ch, c.meterEnergyExportTotal, m.EnergyRealWACSumProduced, meterID)
		emitCounter(ch, c.meterEnergyReactive, m.EnergyReactiveVArACSumConsumed, meterID, "consumed")
		emitCounter(ch, c.meterEnergyReactive, m.EnergyReactiveVArACSumProduced, meterID, "produced")
	}

	// 5. Ohmpilot (auto-discovered via Solar API).
	for _, opID := range sortedStringKeys(snap.OhmPilots) {
		op := snap.OhmPilots[opID]
		ch <- prometheus.MustNewConstMetric(c.ohmpilotInfo, prometheus.GaugeValue, 1,
			opID, op.Details.Manufacturer, op.Details.Model, op.Details.Serial, op.Details.Hardware, op.Details.Software)
		emitGauge(ch, c.ohmpilotPowerActive, op.PowerRealPACSum, opID)
		emitCounter(ch, c.ohmpilotEnergyConsumed, op.EnergyRealWACSumConsumed, opID)
		emitGauge(ch, c.ohmpilotTemperature, op.TemperatureChannel1, opID, "1")
		emitGauge(ch, c.ohmpilotTemperature, op.TemperatureChannel2, opID, "2")
		emitGauge(ch, c.ohmpilotStateCode, op.CodeOfState, opID)
		emitGauge(ch, c.ohmpilotErrorCode, op.CodeOfError, opID)
	}
}

func (c *Collector) emitInternalAPI(ch chan<- prometheus.Metric, snap *solarapi.InternalSnapshot, state *scrapeState) {
	for idx, bms := range snap.BMS {
		storID := strconv.Itoa(idx)
		emitGauge(ch, c.storSoHRatio, bms.StateOfHealthRatio, storID)
		emitGauge(ch, c.storCellTempMin, bms.CellTempMinC, storID)
		emitGauge(ch, c.storCellTempMax, bms.CellTempMaxC, storID)
		emitGauge(ch, c.storAmbientTemp, bms.AmbientTempC, storID)
		emitGauge(ch, c.storEnergyRemaining, bms.RemainingEnergyWh, storID)
		emitCounter(ch, c.storEnergyCharged, bms.LifetimeChargedWh, storID)
		emitCounter(ch, c.storEnergyDischarged, bms.LifetimeDischargedWh, storID)
		emitGauge(ch, c.storChargePowerLimit, bms.ChargePowerLimitW, storID)
		emitGauge(ch, c.storDischargePowerLim, bms.DischargePowerLimitW, storID)
		emitGauge(ch, c.storStatusBitmask, bms.BatteryStatusMask, storID, "battery")
		emitGauge(ch, c.storStatusBitmask, bms.BMSStatusMask, storID, "bms")
		emitGauge(ch, c.storWarningCode, bms.WarningCode, storID)
	}

	for idx, cd := range snap.Cache {
		invID := c.invLabelID
		if idx > 0 {
			invID = strconv.Itoa(idx + 1)
		}
		if !state.invCabinetTempEmitted[invID] && cd.AmbientTempC != nil {
			emitGauge(ch, c.invTemperature, cd.AmbientTempC, invID, "cabinet")
			state.invCabinetTempEmitted[invID] = true
		}
		for _, k := range sortedStringKeys(cd.ModuleTempsC) {
			v := cd.ModuleTempsC[k]
			emitGauge(ch, c.invTemperature, &v, invID, "module_"+k)
		}
		for _, k := range sortedStringKeys(cd.FanSpeedRatios) {
			v := cd.FanSpeedRatios[k]
			emitGauge(ch, c.invFanSpeedRatio, &v, invID, k)
		}
		emitCounter(ch, c.invUptimeSeconds, cd.UptimeSeconds, invID)
		emitCounter(ch, c.invBackupUptimeSeconds, cd.BackupUptimeSeconds, invID)
		emitGauge(ch, c.invDCLinkVoltage, cd.DCLinkVoltageV, invID)
		emitCounter(ch, c.invBatEnergyCharged, cd.BatteryChargedWh, invID)
		emitCounter(ch, c.invBatEnergyDischarged, cd.BatteryDischargedWh, invID)
		emitGauge(ch, c.invSurplusPowerAvail, cd.SurplusPowerAvailable, invID)
		if !state.invIsoEmitted[invID] && cd.IsolationResistanceOhms != nil {
			emitGauge(ch, c.invInsulationResistance, cd.IsolationResistanceOhms, invID)
			state.invIsoEmitted[invID] = true
		}
	}

	if snap.EventsOK {
		c.emitInternalEvents(ch, snap.Events)
	}

	if cfg := snap.BatteryConfig; cfg != nil {
		storID := "0"
		emitGauge(ch, c.storMaxSoCLimitRatio, cfg.SoCMaxRatio, storID)
		emitGauge(ch, c.storMinSoCLimitRatio, cfg.SoCMinRatio, storID)
		if !state.storMinReserveEmitted[storID] && cfg.SoCMinRatio != nil {
			emitGauge(ch, c.storMinReserveRatio, cfg.SoCMinRatio, storID)
			state.storMinReserveEmitted[storID] = true
		}
		emitGauge(ch, c.storBackupReserveRatio, cfg.BackupReservedRatio, storID)
		emitGauge(ch, c.storBackupCritSoCRatio, cfg.BackupCriticalSoCRatio, storID)
		if cfg.SoCMode != "" {
			ch <- prometheus.MustNewConstMetric(c.storSoCModeInfo, prometheus.GaugeValue, 1, storID, cfg.SoCMode)
		}
		emitBool(ch, c.storCalibrationEnabled, cfg.CalibrationEnabled, storID)
		emitBool(ch, c.storServiceModeEnabled, cfg.ServiceModeEnabled, storID)
		emitBool(ch, c.storCfgGridChargingEna, cfg.ChargeFromGridEnabled, storID)
		emitBool(ch, c.storCfgACChargingEna, cfg.ChargeFromACEnabled, storID)
		emitBool(ch, c.storSupportSoCActive, cfg.SupportSoCActive, storID)
		emitGauge(ch, c.storSupportSoCRatio, cfg.SupportSoCRatio, storID)
	}

	for _, dev := range snap.Devices {
		devID := dev.ID
		if devID == "" {
			if dev.Type == "inverter" {
				devID = c.invLabelID
			} else {
				devID = "0"
			}
		}
		v := dev.Status
		emitGauge(ch, c.deviceStatus, &v, dev.Type, devID)
		if dev.StatusMessage != "" {
			ch <- prometheus.MustNewConstMetric(c.deviceStatusInfo, prometheus.GaugeValue, 1, dev.Type, devID, dev.StatusMessage)
		}
	}

	for _, comp := range sortedStringKeys(snap.FirmwareVersions) {
		ch <- prometheus.MustNewConstMetric(c.firmwareInfo, prometheus.GaugeValue, 1, comp, snap.FirmwareVersions[comp])
	}

	for _, iface := range snap.NetworkIfs {
		conn := iface.Connected
		emitBool(ch, c.networkIfaceConnected, &conn, iface.Name, iface.Mode)
	}

	emitBool(ch, c.firmwareUpdateRunning, snap.UpdateRunning)

	if pu := snap.PowerUnitConfig; pu != nil {
		invID := c.invLabelID
		for _, m := range pu.MPPTs {
			emitGauge(ch, c.mpptConnectedPeakPower, m.ConnectedPeakPowerW, invID, m.Module)
			emitGauge(ch, c.mpptDynamicPeakMode, m.DynamicPeakMode, invID, m.Module)
		}
		emitGauge(ch, c.invBackupModeType, pu.BackupModeType, invID)
		emitGauge(ch, c.invIsoWarnThreshold, pu.InsulationWarningThreshold, invID)
		emitBool(ch, c.invIsoWarnEnabled, pu.InsulationWarningEnabled, invID)
	}

	if cmd := snap.CommandStatus; cmd != nil {
		emitBool(ch, c.cloudMQTTConnected, cmd.CloudMQTTConnected)
		emitGauge(ch, c.storNightPreservationRatio, cmd.NightPreservationSoC, "0")
		emitBool(ch, c.invStandby, cmd.InverterStandby, c.invLabelID)
	}
}

func (c *Collector) emitInternalEvents(ch chan<- prometheus.Metric, events []solarapi.InternalEvent) {
	c.eventMu.Lock()
	defer c.eventMu.Unlock()

	activeByKey := make(map[eventKey]bool)
	currentUUIDs := make(map[string]struct{}, len(events))

	for _, ev := range events {
		k := eventKey{
			code:     ev.Code,
			eventID:  strconv.FormatUint(ev.EventID, 10),
			label:    ev.Label,
			sourceID: strconv.FormatUint(ev.SourceID, 10),
			severity: strconv.Itoa(ev.Severity),
		}
		c.knownEvents[k] = struct{}{}

		uid := ev.UUID
		if uid == "" {
			uid = fmt.Sprintf("%s|%s|%d", k.code, k.sourceID, ev.Timestamp)
		}
		currentUUIDs[uid] = struct{}{}
		if _, seen := c.seenEventUUIDs[uid]; !seen {
			c.seenEventUUIDs[uid] = struct{}{}
			c.eventOccurrencesMap[k]++
		}
		if ev.Timestamp > c.eventLastTSMap[k] {
			c.eventLastTSMap[k] = ev.Timestamp
		}
		if ev.IsActive() {
			activeByKey[k] = true
		}
	}

	// Keep seenEventUUIDs bounded over long uptimes once old ring-buffer entries roll off.
	if len(c.seenEventUUIDs) > 2000 {
		c.seenEventUUIDs = currentUUIDs
	}

	activeCount := 0.0
	for k := range c.knownEvents {
		activeVal := 0.0
		if activeByKey[k] {
			activeVal = 1.0
			activeCount++
		}
		ch <- prometheus.MustNewConstMetric(c.eventActive, prometheus.GaugeValue, activeVal, k.code, k.eventID, k.label, k.sourceID, k.severity)
		ch <- prometheus.MustNewConstMetric(c.eventOccurrences, prometheus.CounterValue, c.eventOccurrencesMap[k], k.code, k.eventID, k.label, k.sourceID, k.severity)
		if ts := c.eventLastTSMap[k]; ts > 0 {
			ch <- prometheus.MustNewConstMetric(c.eventLastTS, prometheus.GaugeValue, float64(ts), k.code, k.eventID, k.label, k.sourceID, k.severity)
		}
	}
	ch <- prometheus.MustNewConstMetric(c.eventsActiveCnt, prometheus.GaugeValue, activeCount)
}

// emitSiteLoadPerPhase computes and emits fronius_site_power_load_phase_watts{phase="L1|L2|L3"}
// (positive = household consuming active power on that phase).
//
// Preference order:
//  1. Time-aligned GEN24 internal API (/components/readable): exact per-phase inverter AC active
//     power (ACBRIDGE_POWERACTIVE_MEAN_01..03) + Smart Meter per-phase active power
//     (SMARTMETER_POWERACTIVE_MEAN_01..03) from the same snapshot.
//  2. Fallback: Modbus (or Solar API) Smart Meter per-phase active power + exact internal API
//     inverter phase power (if present) or symmetric 1/3 split of inverter AC active power.
//
// If the Smart Meter is installed in the consumption path (meter_location == 1), the meter
// directly measures household load per phase.
func (c *Collector) emitSiteLoadPerPhase(ch chan<- prometheus.Metric, modbusSnap *modbusclient.Snapshot, solarSnap *solarapi.Snapshot, internalSnap *solarapi.InternalSnapshot) {
	phases := []string{"L1", "L2", "L3"}

	// Determine whether the primary Smart Meter is at the consumption path (location 1) vs feed-in point (0).
	consumptionPath := false
	if internalSnap != nil && len(internalSnap.Meters) > 0 && internalSnap.Meters[0].MeterLocation == "1" {
		consumptionPath = true
	} else if solarSnap != nil {
		if m, ok := solarSnap.Meters["0"]; ok && m.MeterLocationCurrent != nil && *m.MeterLocationCurrent == 1 {
			consumptionPath = true
		}
	}

	// 1. Prefer time-aligned internal API inverter + smart meter per-phase active power.
	if internalSnap != nil && len(internalSnap.Meters) > 0 {
		mPhase := internalSnap.Meters[0].PowerActivePhaseW
		if consumptionPath && len(mPhase) > 0 {
			for _, p := range phases {
				if mv, ok := mPhase[p]; ok {
					emitGauge(ch, c.sitePowerLoadPhase, &mv, p)
				}
			}
			return
		}
		if len(internalSnap.Cache) > 0 {
			invPhase := internalSnap.Cache[0].PowerActivePhaseW
			if hasAllPhases(mPhase, phases) && hasAllPhases(invPhase, phases) {
				for _, p := range phases {
					load := invPhase[p] + mPhase[p]
					emitGauge(ch, c.sitePowerLoadPhase, &load, p)
				}
				return
			}
		}
	}

	// 2. Fallback: collect Smart Meter per-phase active power (Modbus > Solar API > Internal API).
	meterPhase := make(map[string]float64, 3)
	if modbusSnap != nil {
		for i := range modbusSnap.Meters {
			md := &modbusSnap.Meters[i]
			if normalizeMeterUnitID(md.UnitID) == "0" && md.Meter != nil {
				if md.Meter.PowerActiveL1 != nil {
					meterPhase["L1"] = *md.Meter.PowerActiveL1
				}
				if md.Meter.PowerActiveL2 != nil {
					meterPhase["L2"] = *md.Meter.PowerActiveL2
				}
				if md.Meter.PowerActiveL3 != nil {
					meterPhase["L3"] = *md.Meter.PowerActiveL3
				}
				break
			}
		}
	}
	if len(meterPhase) == 0 && solarSnap != nil {
		if m, ok := solarSnap.Meters["0"]; ok {
			if m.PowerRealPPhase1 != nil {
				meterPhase["L1"] = *m.PowerRealPPhase1
			}
			if m.PowerRealPPhase2 != nil {
				meterPhase["L2"] = *m.PowerRealPPhase2
			}
			if m.PowerRealPPhase3 != nil {
				meterPhase["L3"] = *m.PowerRealPPhase3
			}
		}
	}
	if len(meterPhase) == 0 && internalSnap != nil && len(internalSnap.Meters) > 0 {
		for p, v := range internalSnap.Meters[0].PowerActivePhaseW {
			meterPhase[p] = v
		}
	}
	if len(meterPhase) == 0 {
		return
	}

	if consumptionPath {
		for _, p := range phases {
			if mv, ok := meterPhase[p]; ok {
				emitGauge(ch, c.sitePowerLoadPhase, &mv, p)
			}
		}
		return
	}

	// Collect inverter per-phase active power (Internal API exact > Modbus total/3 > Solar API total/3).
	invPhase := make(map[string]float64, 3)
	if internalSnap != nil && len(internalSnap.Cache) > 0 && hasAllPhases(internalSnap.Cache[0].PowerActivePhaseW, phases) {
		for _, p := range phases {
			invPhase[p] = internalSnap.Cache[0].PowerActivePhaseW[p]
		}
	} else {
		var invTotal *float64
		if modbusSnap != nil && modbusSnap.Inverter != nil && modbusSnap.Inverter.Inverter != nil {
			invTotal = modbusSnap.Inverter.Inverter.PowerActive
		}
		if invTotal == nil && solarSnap != nil {
			if common, ok := solarSnap.InverterCommon[c.invLabelID]; ok {
				invTotal = common.PAC.Value
			}
		}
		if invTotal != nil && !math.IsNaN(*invTotal) && !math.IsInf(*invTotal, 0) {
			perPhase := *invTotal / 3.0
			for _, p := range phases {
				invPhase[p] = perPhase
			}
		}
	}

	for _, p := range phases {
		mv, mok := meterPhase[p]
		iv, iok := invPhase[p]
		if mok && iok {
			load := iv + mv
			emitGauge(ch, c.sitePowerLoadPhase, &load, p)
		}
	}
}

func hasAllPhases(m map[string]float64, phases []string) bool {
	for _, p := range phases {
		if _, ok := m[p]; !ok {
			return false
		}
	}
	return true
}

// emitSitePowerFlows emits non-negative, AC-congruent site power flow breakdown series
// (pv, load, consumed, from_battery, to_battery, to_grid, from_grid) so stacked energy-balance
// charts in Grafana and the TV screensaver can query clean single-metric selectors without complex PromQL.
func (c *Collector) emitSitePowerFlows(ch chan<- prometheus.Metric, s solarapi.PowerFlowSite) {
	if s.PowerPV == nil && s.PowerGrid == nil && s.PowerAkku == nil && s.PowerLoad == nil {
		return
	}
	finite := func(p *float64) float64 {
		if p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) {
			return 0
		}
		return *p
	}

	pv := math.Max(0, finite(s.PowerPV))
	load := math.Max(0, -finite(s.PowerLoad))
	grid := finite(s.PowerGrid)
	gridImport := math.Max(0, grid)
	gridExport := math.Max(0, -grid)
	akku := finite(s.PowerAkku)
	batDischargeDC := math.Max(0, akku)
	batCharge := math.Max(0, -akku)

	consumed := 0.0
	if pv > 0 {
		consumed = math.Min(pv, math.Max(0, load-gridImport-batDischargeDC))
	}
	fromBattery := 0.0
	if batDischargeDC > 0 {
		fromBattery = math.Min(batDischargeDC, math.Max(0, load-gridImport-consumed))
	}

	emitGauge(ch, c.sitePowerFlow, &pv, "pv")
	emitGauge(ch, c.sitePowerFlow, &load, "load")
	emitGauge(ch, c.sitePowerFlow, &consumed, "consumed")
	emitGauge(ch, c.sitePowerFlow, &fromBattery, "from_battery")
	emitGauge(ch, c.sitePowerFlow, &batCharge, "to_battery")
	emitGauge(ch, c.sitePowerFlow, &gridExport, "to_grid")
	emitGauge(ch, c.sitePowerFlow, &gridImport, "from_grid")
}

func (c *Collector) incError(source, component string) {
	c.errMu.Lock()
	c.errCounters[errKey{source: source, component: component}]++
	c.errMu.Unlock()
}

func (c *Collector) emitErrorCounters(ch chan<- prometheus.Metric) {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	for k, v := range c.errCounters {
		ch <- prometheus.MustNewConstMetric(c.scrapeErrors, prometheus.CounterValue, v, k.source, k.component)
	}
}

func emitSolarMPPTFallback(ch chan<- prometheus.Metric, voltDesc, currDesc *prometheus.Desc, invID, modNum, name string, u, i *float64) {
	if u == nil && i == nil {
		return
	}
	emitGauge(ch, voltDesc, u, invID, modNum, name)
	emitGauge(ch, currDesc, i, invID, modNum, name)
}

func emitGauge(ch chan<- prometheus.Metric, desc *prometheus.Desc, val *float64, labels ...string) {
	if val == nil || math.IsNaN(*val) || math.IsInf(*val, 0) {
		return
	}
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, *val, labels...)
}

func emitCounter(ch chan<- prometheus.Metric, desc *prometheus.Desc, val *float64, labels ...string) {
	if val == nil || math.IsNaN(*val) || math.IsInf(*val, 0) || *val < 0 {
		return
	}
	ch <- prometheus.MustNewConstMetric(desc, prometheus.CounterValue, *val, labels...)
}

func emitRatioPercent(ch chan<- prometheus.Metric, desc *prometheus.Desc, pct *float64, labels ...string) {
	if pct == nil || math.IsNaN(*pct) || math.IsInf(*pct, 0) {
		return
	}
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, *pct/100.0, labels...)
}

func emitBool(ch chan<- prometheus.Metric, desc *prometheus.Desc, b *bool, labels ...string) {
	if b == nil {
		return
	}
	v := 0.0
	if *b {
		v = 1.0
	}
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, v, labels...)
}

func emitUint16(ch chan<- prometheus.Metric, desc *prometheus.Desc, val *uint16, labels ...string) {
	if val == nil {
		return
	}
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, float64(*val), labels...)
}

func emitUint32(ch chan<- prometheus.Metric, desc *prometheus.Desc, val *uint32, labels ...string) {
	if val == nil {
		return
	}
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, float64(*val), labels...)
}

// normalizeMeterUnitID aligns Fronius Modbus meter unit IDs with Solar API device IDs:
// GEN24 uses 200+N (200->"0", 201->"1"), legacy Datamanager uses 240+N (240->"0").
func normalizeMeterUnitID(unitID uint8) string {
	switch {
	case unitID >= 200 && unitID < 240:
		return strconv.Itoa(int(unitID - 200))
	case unitID >= 240:
		return strconv.Itoa(int(unitID - 240))
	default:
		return strconv.Itoa(int(unitID))
	}
}

func sortedStringKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
