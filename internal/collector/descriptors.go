package collector

import (
	"io"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// New creates a configured Fronius Prometheus Collector and registers all metric descriptors.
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
		surplus:             opts.Surplus,
		logger:              opts.Logger,
		errCounters:         make(map[errKey]float64),
		lastCounters:        make(map[counterKey]float64),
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
	c.surplusAvailable = reg("surplus_available", "[exporter] Whether computed PV surplus energy is currently available for controllable loads (1=available, 0=unavailable).")
	c.surplusPowerWatts = reg("surplus_power_watts", "[exporter] Computed net PV surplus power available after household load in Watts (positive = surplus to grid/battery, negative = deficit).")

	// Site power flow
	c.siteInfo = reg("site_info", "[solar_api] Site operating mode and meter location metadata.", "mode", "meter_location")
	c.sitePowerPV = reg("site_power_pv_watts", "[solar_api] Total site photovoltaic generation power in Watts.")
	c.sitePowerGrid = reg("site_power_grid_watts", "[solar_api] Site grid power in Watts (positive = importing from grid, negative = exporting to grid).")
	c.sitePowerBattery = reg("site_power_battery_watts", "[solar_api] Site battery power in Watts (positive = discharging, negative = charging).")
	c.sitePowerLoad = reg("site_power_load_watts", "[solar_api] Calculated site household load power in Watts (Fronius sign convention: negative = consuming).")
	c.sitePowerLoadPhase = reg("site_power_load_phase_watts", "[internal_api; fallback: modbus/solar_api] Calculated site household active load power per phase in Watts (positive = consuming).", "phase")
	c.sitePowerFlow = reg("site_power_flow_watts", "[solar_api] Non-negative AC-congruent site power flow breakdown in Watts by flow direction (pv, load, consumed, from_battery, to_battery, grid_to_battery, to_grid, from_grid).", "flow")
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
	c.invEventFlagActive = reg("inverter_event_flag_active", "[modbus] Active decoded SunSpec/Fronius inverter event flags (only emitted when set, value=1).", "inverter", "register", "flag")
	c.invDERType = reg("inverter_der_type", "[modbus] SunSpec Model 120 DER device type enum (4=PV, 82=PV+Storage).", "inverter")
	c.invRatedPowerActive = reg("inverter_rated_power_active_watts", "[modbus] Inverter nameplate continuous active power rating in Watts (SunSpec Model 120).", "inverter")
	c.invRatedPowerApparent = reg("inverter_rated_power_apparent_volt_amperes", "[modbus] Inverter nameplate continuous apparent power rating in VA (SunSpec Model 120).", "inverter")
	c.invRatedCurrent = reg("inverter_rated_current_amperes", "[modbus] Inverter nameplate continuous AC current rating in Amperes (SunSpec Model 120).", "inverter")
	c.invInsulationResistance = reg("inverter_insulation_resistance_ohms", "[modbus; fallback: internal_api] PV DC insulation resistance to ground in Ohms.", "inverter")
	c.invRTCTimestamp = reg("inverter_rtc_timestamp_seconds", "[modbus] Inverter internal RTC timestamp as Unix epoch seconds (SunSpec Model 122 Tms).", "inverter")
	c.invConnectionStatus = reg("inverter_connection_status_bitmask", "[modbus] SunSpec Model 122 subsystem connection status bitmask.", "inverter", "subsystem")
	c.invActiveControl = reg("inverter_active_control_bitmask", "[modbus] SunSpec Model 122 active inverter control modes bitmask.", "inverter")
	c.invGridConnectControl = reg("inverter_grid_connect_control", "[modbus] SunSpec Model 123 grid connection control state (Conn: 1=connected/feeding, 0=standby/disconnected).", "inverter")
	c.invActivePowerLimit = reg("inverter_active_power_limit_ratio", "[modbus] SunSpec Model 123 active power limit setpoint ratio (0 to 1).", "inverter")
	c.invActivePowerLimitEna = reg("inverter_active_power_limit_enabled", "[modbus] Whether SunSpec Model 123 active power limit is enabled (1=enabled, 0=disabled).", "inverter")
	c.invPowerFactorSet = reg("inverter_power_factor_setpoint", "[modbus] SunSpec Model 123 constant power factor setpoint (OutPFSet, cos phi).", "inverter")
	c.invPowerFactorSetEna = reg("inverter_power_factor_setpoint_enabled", "[modbus] Whether SunSpec Model 123 constant power factor control is enabled (1=enabled, 0=disabled).", "inverter")
	c.invReactivePowerLimit = reg("inverter_reactive_power_limit_ratio", "[modbus] SunSpec Model 123 constant relative reactive power setpoint ratio (VArMaxPct / 100).", "inverter")
	c.invReactivePowerLimEna = reg("inverter_reactive_power_limit_enabled", "[modbus] Whether SunSpec Model 123 constant reactive power control is enabled (1=enabled, 0=disabled).", "inverter")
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
	c.storRatedEnergy = reg("storage_rated_energy_watthours", "[modbus] Storage nameplate nominal energy rating (WHRtg) in Watt-hours (SunSpec Model 120).", "storage")
	c.storRatedChargePower = reg("storage_rated_charge_power_watts", "[modbus] Storage nameplate maximum charge power rating (MaxChaRte) in Watts (SunSpec Model 120).", "storage")
	c.storRatedDischargePower = reg("storage_rated_discharge_power_watts", "[modbus] Storage nameplate maximum discharge power rating (MaxDisChaRte) in Watts (SunSpec Model 120).", "storage")
	c.storChargeRateLimit = reg("storage_charge_rate_limit_ratio", "[modbus] SunSpec Model 124 charge rate limit fraction (InWRte / 100).", "storage")
	c.storDischargeRateLimit = reg("storage_discharge_rate_limit_ratio", "[modbus] SunSpec Model 124 discharge rate limit fraction (OutWRte / 100).", "storage")
	c.storRateRevertSec = reg("storage_rate_revert_seconds", "[modbus] SunSpec Model 124 fallback reversion timer for charge/discharge rate limits in seconds (InOutWRte_RvrtTms, 0=no timeout).", "storage")
	c.storControlMode = reg("storage_control_mode_bitmask", "[modbus] SunSpec Model 124 storage control mode bitmask (bit 0=charge limit, bit 1=discharge limit).", "storage")
	c.storGridChargingEna = reg("storage_grid_charging_enabled", "[modbus] SunSpec Model 124 grid charging setting (0=PV only, 1=grid charging allowed).", "storage")
	c.storVoltageDC = reg("storage_voltage_dc_volts", "[internal_api; fallback: solar_api/modbus] Battery DC bus voltage in Volts.", "storage")
	c.storCurrentDC = reg("storage_current_dc_amperes", "[internal_api; fallback: solar_api] Battery DC current in Amperes.", "storage")
	c.storCellTemp = reg("storage_cell_temperature_celsius", "[internal_api; fallback: solar_api] Battery cell temperature reported by BMS in degrees Celsius.", "storage")
	c.storCellTempMin = reg("storage_cell_temperature_min_celsius", "[internal_api] Minimum battery cell temperature in degrees Celsius.", "storage")
	c.storCellTempMax = reg("storage_cell_temperature_max_celsius", "[internal_api] Maximum battery cell temperature in degrees Celsius.", "storage")
	c.storAmbientTemp = reg("storage_ambient_temperature_celsius", "[internal_api] Battery ambient temperature in degrees Celsius.", "storage")
	c.storCapacityMax = reg("storage_capacity_maximum_watthours", "[internal_api; fallback: solar_api] Current maximum usable battery capacity reported by BMS in Watt-hours.", "storage")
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
	c.meterEventFlagActive = reg("meter_event_flag_active", "[modbus] Active decoded SunSpec Smart Meter event flags (only emitted when set, value=1).", "meter", "flag")

	// Ohmpilot
	c.ohmpilotInfo = reg("ohmpilot_info", "[solar_api] Fronius Ohmpilot hardware metadata.", "ohmpilot", "manufacturer", "model", "serial", "hardware", "software")
	c.ohmpilotPowerActive = reg("ohmpilot_power_active_watts", "[solar_api] Fronius Ohmpilot active heating power in Watts.", "ohmpilot")
	c.ohmpilotEnergyConsumed = reg("ohmpilot_energy_consumed_watthours_total", "[solar_api] Fronius Ohmpilot lifetime energy consumed in Watt-hours.", "ohmpilot")
	c.ohmpilotTemperature = reg("ohmpilot_temperature_celsius", "[solar_api] Fronius Ohmpilot temperature sensor reading in degrees Celsius.", "ohmpilot", "channel")
	c.ohmpilotStateCode = reg("ohmpilot_state_code", "[solar_api] Fronius Ohmpilot operating state code.", "ohmpilot")
	c.ohmpilotErrorCode = reg("ohmpilot_error_code", "[solar_api] Fronius Ohmpilot error code.", "ohmpilot")

	// GEN24 service events (/api/status/events)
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
