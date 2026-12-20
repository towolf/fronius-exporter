package collector

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"

	"github.com/towolf/fronius-exporter/internal/modbusclient"
	"github.com/towolf/fronius-exporter/internal/solarapi"
	"github.com/towolf/fronius-exporter/internal/surplus"
)

func ptrF(v float64) *float64 { return &v }
func ptrU16(v uint16) *uint16 { return &v }
func ptrU32(v uint32) *uint32 { return &v }
func ptrI64(v int64) *int64   { return &v }
func ptrB(v bool) *bool       { return &v }

type fakeModbus struct {
	snap  *modbusclient.Snapshot
	calls int
}

func (f *fakeModbus) Scrape(_ context.Context) *modbusclient.Snapshot {
	f.calls++
	return f.snap
}

type fakeSolar struct {
	snap     *solarapi.Snapshot
	internal *solarapi.InternalSnapshot
	lastOpts solarapi.ScrapeOptions
	calls    int
}

func (f *fakeSolar) Scrape(_ context.Context, opts solarapi.ScrapeOptions) *solarapi.Snapshot {
	f.calls++
	f.lastOpts = opts
	return f.snap
}

func (f *fakeSolar) ScrapeInternal(_ context.Context) *solarapi.InternalSnapshot {
	return f.internal
}

func sampleModbusSnapshot() *modbusclient.Snapshot {
	return &modbusclient.Snapshot{
		Inverter: &modbusclient.InverterData{
			UnitID: 1,
			Common: &modbusclient.CommonModel{
				Manufacturer: "Fronius",
				Model:        "Symo GEN24 10.0 Plus",
				Options:      "3.2",
				Version:      "1.35.4-1",
				SerialNumber: "34123456",
			},
			Inverter: &modbusclient.InverterModel{
				ModelID:       113,
				PowerActive:   ptrF(4285.5),
				PowerApparent: ptrF(4290.0),
				PowerReactive: ptrF(-12.5),
				PowerFactor:   ptrF(0.999),
				Frequency:     ptrF(50.01),
				CurrentTotal:  ptrF(18.6),
				CurrentL1:     ptrF(6.2),
				CurrentL2:     ptrF(6.1),
				CurrentL3:     ptrF(6.3),
				VoltageL1N:    ptrF(231.1),
				VoltageL2N:    ptrF(231.5),
				VoltageL3N:    ptrF(230.9),
				VoltageL1L2:   ptrF(400.2),
				VoltageL2L3:   ptrF(401.1),
				VoltageL3L1:   ptrF(399.8),
				EnergyTotalWh: ptrF(1234567.0), // Lower precision float32; Model 122 ActWh should win!
				TempHeatsink:  ptrF(44.5),
				State:         ptrU16(4),
				VendorState:   ptrU16(0),
				Event1:        ptrU32(0),
			},
			Nameplate: &modbusclient.NameplateModel{
				DERType:         ptrU16(82),
				MaxActiveW:      ptrF(10000),
				MaxApparentVA:   ptrF(10000),
				MaxCurrentA:     ptrF(16.0),
				StorageEnergyWh: ptrF(10225),
				MaxChargeW:      ptrF(10225),
				MaxDischargeW:   ptrF(10225),
			},
			ExtendedStatus: &modbusclient.ExtendedStatusModel{
				PVConn:               ptrU16(7),
				StorConn:             ptrU16(7),
				ECPConn:              ptrU16(1),
				ActiveEnergyWh:       ptrF(12345678), // Exact 64-bit Wh
				ActiveControlFlags:   ptrU32(0),
				TimeSource:           "RTC",
				TimestampUnix:        ptrI64(1797590427),
				InsulationResistance: ptrF(12500000),
			},
			Controls: &modbusclient.ControlsModel{
				GridConnected:       ptrU16(1),
				ActivePowerLimPct:   ptrF(1.0),
				ActivePowerLimEna:   ptrU16(0),
				OutPFSet:            ptrF(1.0),
				OutPFSetEna:         ptrU16(0),
				ReactivePowerLimPct: ptrF(1.0),
				ReactivePowerLimEna: ptrU16(0),
			},
			Storage: &modbusclient.StorageModel{
				MaxChargePowerW:     ptrF(10240),
				MinReserveRatio:     ptrF(0.07),
				StateOfChargeRatio:  ptrF(0.684),
				ChargeStatus:        ptrU16(4),
				ChargeRateRatio:     ptrF(1.0),
				DischargeRateRatio:  ptrF(1.0),
				RateRevertSec:       ptrU16(0),
				ControlMode:         ptrU16(0),
				GridChargingEnabled: ptrU16(0),
			},
			MPPT: &modbusclient.MPPTModel{
				Modules: []modbusclient.MPPTModule{
					{Index: 1, ID: 1, IDStr: "MPPT 1", VoltageV: ptrF(580.5), CurrentA: ptrF(7.25), PowerW: ptrF(4208), EnergyWh: ptrF(6500100), State: ptrU16(4)},
					{Index: 2, ID: 2, IDStr: "MPPT 2", VoltageV: ptrF(512.0), CurrentA: ptrF(4.10), PowerW: ptrF(2099), EnergyWh: ptrF(5100200), State: ptrU16(4)},
					{Index: 3, ID: 3, IDStr: "StCha 3", VoltageV: ptrF(365.0), CurrentA: ptrF(5.20), PowerW: ptrF(1898), EnergyWh: ptrF(2200000), State: ptrU16(4)},
					{Index: 4, ID: 4, IDStr: "StDisCha 4", VoltageV: ptrF(365.0), CurrentA: ptrF(0), PowerW: ptrF(0), EnergyWh: ptrF(1950000), State: ptrU16(2)},
				},
			},
		},
		Meters: []modbusclient.MeterData{
			{
				UnitID: 200,
				Common: &modbusclient.CommonModel{
					Manufacturer: "Fronius",
					Model:        "Smart Meter TS 65A-3",
					Version:      "1.4",
					SerialNumber: "24998877",
				},
				Meter: &modbusclient.MeterModel{
					ModelID:          213,
					PowerActiveTotal: ptrF(-1250.5),
					PowerActiveL1:    ptrF(-410.0),
					PowerActiveL2:    ptrF(-420.5),
					PowerActiveL3:    ptrF(-420.0),
					PowerFactorTotal: ptrF(0.992),
					Frequency:        ptrF(50.01),
					EnergyExportWh:   ptrF(8450000),
					EnergyImportWh:   ptrF(1320000),
					Events:           ptrU32(0),
				},
			},
		},
	}
}

func sampleSolarSnapshot() *solarapi.Snapshot {
	return &solarapi.Snapshot{
		PowerFlow: &solarapi.PowerFlowData{
			Site: solarapi.PowerFlowSite{
				Mode:               "bidirectional",
				MeterLocation:      "grid",
				BackupMode:         ptrB(false),
				BatteryStandby:     ptrB(false),
				PowerGrid:          ptrF(-1250.5),
				PowerLoad:          ptrF(-1137.0),
				PowerAkku:          ptrF(-1898.0),
				PowerPV:            ptrF(6307.0),
				RelAutonomy:        ptrF(100.0),
				RelSelfConsumption: ptrF(80.17),
				EnergyTotal:        ptrF(12345678.5),
			},
			Inverters: map[string]solarapi.PowerFlowInverter{
				"1": {DT: 242, Power: ptrF(4285.5), SOC: ptrF(68.4), BatteryMode: "normal"},
			},
		},
		Storage: map[string]solarapi.StorageDevice{
			"0": {
				Controller: solarapi.StorageController{
					CapacityMaximum:       ptrF(10240),
					DesignedCapacity:      ptrF(10240),
					StateOfChargeRelative: ptrF(68.4),
					VoltageDC:             ptrF(365.2),
					CurrentDC:             ptrF(5.2),
					TemperatureCell:       ptrF(26.5),
					StatusBatteryCell:     ptrF(3),
					Enable:                ptrF(1),
					Details:               solarapi.DeviceDetails{Manufacturer: "BYD", Model: "BYD HVS+", Serial: "BYD123"},
				},
			},
		},
		InverterCommon: map[string]solarapi.InverterCommonData{
			"1": {
				DeviceStatus: solarapi.InverterDeviceStatus{StatusCode: 7, ErrorCode: 0, InverterState: "Running"},
				PAC:          solarapi.Measurement{Value: ptrF(4285.5)},
				FAC:          solarapi.Measurement{Value: ptrF(50.01)},
				UDC:          solarapi.Measurement{Value: ptrF(580.5)},
				IDC:          solarapi.Measurement{Value: ptrF(7.25)},
				TotalEnergy:  solarapi.Measurement{Value: ptrF(12345678.5)},
			},
		},
		Inverter3P: map[string]solarapi.Inverter3PData{
			"1": {
				IACL1: solarapi.Measurement{Value: ptrF(6.2)},
				UACL1: solarapi.Measurement{Value: ptrF(231.1)},
			},
		},
		Meters: map[string]solarapi.MeterDevice{
			"0": {
				Details:                  solarapi.DeviceDetails{Manufacturer: "Fronius", Model: "Smart Meter TS 65A-3", Serial: "24998877"},
				MeterLocationCurrent:     ptrF(0),
				PowerRealPSum:            ptrF(-1250.5),
				EnergyRealWACSumConsumed: ptrF(1320000),
				EnergyRealWACSumProduced: ptrF(8450000),
			},
		},
		OhmPilots: map[string]solarapi.OhmPilotDevice{
			"0": {
				Details:                  solarapi.DeviceDetails{Manufacturer: "Fronius", Model: "Ohmpilot", Serial: "28136344", Hardware: "3", Software: "1.0.28-1"},
				CodeOfState:              ptrF(0),
				CodeOfError:              ptrF(0),
				PowerRealPACSum:          ptrF(1500),
				EnergyRealWACSumConsumed: ptrF(450120),
				TemperatureChannel1:      ptrF(54.2),
			},
		},
	}
}

func sampleInternalSnapshot() *solarapi.InternalSnapshot {
	return &solarapi.InternalSnapshot{
		BMS: []solarapi.InternalBMSData{
			{
				ComponentID:          "BYD_Storage_0123456789ab",
				StateOfHealthRatio:   ptrF(0.99),
				CellTempMinC:         ptrF(25.0),
				CellTempMaxC:         ptrF(28.0),
				AmbientTempC:         ptrF(22.0),
				RemainingEnergyWh:    ptrF(920),
				LifetimeChargedWh:    ptrF(2200000),
				LifetimeDischargedWh: ptrF(1950000),
				ChargePowerLimitW:    ptrF(10225),
				DischargePowerLimitW: ptrF(10225),
				BatteryStatusMask:    ptrF(0),
				BMSStatusMask:        ptrF(0),
				WarningCode:          ptrF(0),
			},
		},
		Cache: []solarapi.InternalCacheData{
			{
				ComponentID:             "Fronius_Inverter_fedcba987654",
				AmbientTempC:            ptrF(45.5),
				ModuleTempsC:            map[string]float64{"01": 41.0, "03": 36.2},
				FanSpeedRatios:          map[string]float64{"01": 0.35, "02": 0.0},
				UptimeSeconds:           ptrF(86400),
				BackupUptimeSeconds:     ptrF(120),
				DCLinkVoltageV:          ptrF(370.5),
				IsolationResistanceOhms: ptrF(12700000), // Should be deduplicated against Modbus Model 122 Ris!
				BatteryChargedWh:        ptrF(248.66),
				BatteryDischargedWh:     ptrF(1800.0),
				SurplusPowerAvailable:   ptrF(0),
			},
		},
		BatteryConfig: &solarapi.InternalBatteryConfig{
			SoCMaxRatio:            ptrF(0.97),
			SoCMinRatio:            ptrF(0.25),
			SoCMode:                "manual",
			BackupReservedRatio:    ptrF(0.07),
			BackupCriticalSoCRatio: ptrF(0.07),
			CalibrationEnabled:     ptrB(false),
			ServiceModeEnabled:     ptrB(false),
			ChargeFromGridEnabled:  ptrB(false),
			ChargeFromACEnabled:    ptrB(false),
			SupportSoCActive:       ptrB(false),
			SupportSoCRatio:        ptrF(0.70),
			SupportSoCMode:         "auto",
		},
		Devices: []solarapi.InternalDeviceStatus{
			{Type: "inverter", Status: 1, StatusMessage: "STATE_RUNNING"},
			{ID: "Fronius_SmartMeter_a2842b39d20a", Type: "powermeter", Status: 1, StatusMessage: "STATE_RUNNING"},
			{ID: "BYD_Storage_b55e3f62a110", Type: "battery", Status: 1, StatusMessage: "STATE_3"},
		},
		FirmwareVersions: map[string]string{
			"GEN24":    "1.42.9-1",
			"KronosV3": "3.10.8-37567",
		},
		NetworkIfs: []solarapi.InternalNetworkInterface{
			{Name: "eth0", Mode: "lan", Connected: false},
			{Name: "wlan0", Mode: "station", Connected: true},
		},
		UpdateRunning: ptrB(false),
		PowerUnitConfig: &solarapi.InternalPowerUnitConfig{
			MPPTs: []solarapi.InternalMPPTConfig{
				{Module: "1", ConnectedPeakPowerW: ptrF(5915), DynamicPeakMode: ptrF(1)},
				{Module: "2", ConnectedPeakPowerW: ptrF(5005), DynamicPeakMode: ptrF(1)},
			},
			BackupModeType:             ptrF(1),
			InsulationWarningThreshold: ptrF(100000),
			InsulationWarningEnabled:   ptrB(false),
		},
		CommandStatus: &solarapi.InternalCommandStatus{
			CloudMQTTConnected:   ptrB(true),
			NightPreservationSoC: ptrF(0.09),
			InverterStandby:      ptrB(false),
		},
	}
}

func findMetricValue(t *testing.T, families []*dto.MetricFamily, name string, labels map[string]string) (float64, bool) {
	t.Helper()
	for _, mf := range families {
		if mf.GetName() != name {
			continue
		}
		for _, m := range mf.GetMetric() {
			if matchLabels(m.GetLabel(), labels) {
				if m.Gauge != nil {
					return m.Gauge.GetValue(), true
				}
				if m.Counter != nil {
					return m.Counter.GetValue(), true
				}
			}
		}
	}
	return 0, false
}

func matchLabels(got []*dto.LabelPair, want map[string]string) bool {
	if len(want) == 0 {
		return true
	}
	m := make(map[string]string, len(got))
	for _, lp := range got {
		m[lp.GetName()] = lp.GetValue()
	}
	for k, v := range want {
		if m[k] != v {
			return false
		}
	}
	return true
}

func TestHybridCollectorAndPromlint(t *testing.T) {
	solar := &fakeSolar{snap: sampleSolarSnapshot(), internal: sampleInternalSnapshot()}
	col := New(Options{
		Modbus:         &fakeModbus{snap: sampleModbusSnapshot()},
		SolarAPI:       solar,
		EnableSolarAPI: true,
		EnableInternal: true,
		Surplus:        surplus.NewEvaluator(surplus.DefaultConfig()),
	})

	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	// Verify official Prometheus linter passes with ZERO problems and ZERO duplicate series!
	problems, err := testutil.GatherAndLint(reg)
	if err != nil {
		t.Fatalf("GatherAndLint failed: %v", err)
	}
	if len(problems) > 0 {
		for _, p := range problems {
			t.Errorf("promlint problem on %s: %s", p.Metric, p.Text)
		}
	}

	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}

	// Verify every emitted metric carries a [source] provenance tag in its HELP string.
	for _, mf := range families {
		h := mf.GetHelp()
		if !strings.HasPrefix(h, "[") || !strings.Contains(h, "] ") {
			t.Errorf("metric %s missing [source] prefix in HELP: %q", mf.GetName(), h)
		}
	}

	// Verify Modbus + Solar API + Internal API all up.
	for _, src := range []string{"modbus", "solar_api", "internal_api"} {
		v, ok := findMetricValue(t, families, "fronius_up", map[string]string{"source": src})
		if !ok || v != 1 {
			t.Errorf("fronius_up{source=%q} = %v (ok=%v), want 1", src, v, ok)
		}
	}

	// Model 122 exact 64-bit ActWh should be preferred over Model 113 float32 WH.
	if v, ok := findMetricValue(t, families, "fronius_inverter_energy_watthours_total", map[string]string{"inverter": "1"}); !ok || v != 12345678 {
		t.Errorf("inverter energy = %v (ok=%v), want 12345678", v, ok)
	}
	// Combined BYD storage: SoC from Modbus Model 124, cell temp from Solar API, SOH from Internal API, all on storage="0"!
	if v, ok := findMetricValue(t, families, "fronius_storage_soc_ratio", map[string]string{"storage": "0"}); !ok || v != 0.684 {
		t.Errorf("storage soc = %v (ok=%v), want 0.684", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_storage_cell_temperature_celsius", map[string]string{"storage": "0"}); !ok || v != 26.5 {
		t.Errorf("storage cell temp = %v (ok=%v), want 26.5", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_storage_soh_ratio", map[string]string{"storage": "0"}); !ok || v != 0.99 {
		t.Errorf("storage soh = %v (ok=%v), want 0.99", v, ok)
	}
	// Model 160 battery charge lifetime Wh.
	if v, ok := findMetricValue(t, families, "fronius_mppt_energy_watthours_total", map[string]string{"inverter": "1", "module": "3", "name": "StCha 3"}); !ok || v != 2200000 {
		t.Errorf("MPPT StCha 3 energy = %v (ok=%v), want 2200000", v, ok)
	}
	// Combined Smart Meter: power from Modbus Unit 200 (normalized to meter="0") + location from Solar API meter="0".
	if v, ok := findMetricValue(t, families, "fronius_meter_power_active_total_watts", map[string]string{"meter": "0"}); !ok || v != -1250.5 {
		t.Errorf("meter power = %v (ok=%v), want -1250.5", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_meter_location", map[string]string{"meter": "0"}); !ok || v != 0 {
		t.Errorf("meter location = %v (ok=%v), want 0", v, ok)
	}
	// Site PowerFlow & Ohmpilot.
	if v, ok := findMetricValue(t, families, "fronius_site_power_load_watts", nil); !ok || v != -1137.0 {
		t.Errorf("site load = %v (ok=%v), want -1137.0", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_ohmpilot_temperature_celsius", map[string]string{"ohmpilot": "0", "channel": "1"}); !ok || v != 54.2 {
		t.Errorf("ohmpilot temp = %v (ok=%v), want 54.2", v, ok)
	}
	// Deduplicated insulation resistance: Modbus Model 122 (12.5M) wins over Internal API (12.7M).
	if v, ok := findMetricValue(t, families, "fronius_inverter_insulation_resistance_ohms", map[string]string{"inverter": "1"}); !ok || v != 12500000 {
		t.Errorf("insulation resistance = %v (ok=%v), want 12500000", v, ok)
	}
	// Remaining stored energy from internal BMS channel.
	if v, ok := findMetricValue(t, families, "fronius_storage_energy_remaining_watthours", map[string]string{"storage": "0"}); !ok || v != 920 {
		t.Errorf("storage energy remaining = %v (ok=%v), want 920", v, ok)
	}
	// Cabinet temp fallback from internal API when Modbus TmpCab is nil (no duplicate "ambient" sensor).
	if v, ok := findMetricValue(t, families, "fronius_inverter_temperature_celsius", map[string]string{"inverter": "1", "sensor": "cabinet"}); !ok || v != 45.5 {
		t.Errorf("inverter cabinet temp fallback = %v (ok=%v), want 45.5", v, ok)
	}
}

func TestSolarAPIOnlyFallbackAndPartialFailure(t *testing.T) {
	// Case 1: Solar-API-only mode requests 3PInverterData and emits full inverter + meter + storage metrics.
	solar := &fakeSolar{snap: sampleSolarSnapshot()}
	col := New(Options{
		Modbus:         nil,
		SolarAPI:       solar,
		EnableSolarAPI: true,
	})
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}

	// Verify every emitted metric carries a [source] provenance tag in its HELP string.
	for _, mf := range families {
		h := mf.GetHelp()
		if !strings.HasPrefix(h, "[") || !strings.Contains(h, "] ") {
			t.Errorf("metric %s missing [source] prefix in HELP: %q", mf.GetName(), h)
		}
	}
	if !solar.lastOpts.IncludeInverter3P {
		t.Error("expected IncludeInverter3P=true when Modbus is disabled")
	}
	if v, ok := findMetricValue(t, families, "fronius_inverter_voltage_ac_volts", map[string]string{"inverter": "1", "phase": "L1"}); !ok || v != 231.1 {
		t.Errorf("fallback 3P voltage L1 = %v (ok=%v), want 231.1", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_meter_energy_export_watthours_total", map[string]string{"meter": "0"}); !ok || v != 8450000 {
		t.Errorf("fallback meter export = %v (ok=%v), want 8450000", v, ok)
	}

	// Case 2: Hybrid mode when Modbus transiently fails -> fronius_up{source="modbus"}=0, Solar API fallback activates!
	col2 := New(Options{
		Modbus: &fakeModbus{snap: &modbusclient.Snapshot{
			InverterErr: errors.New("connection refused"),
		}},
		SolarAPI:       solar,
		EnableSolarAPI: true,
	})
	reg2 := prometheus.NewRegistry()
	reg2.MustRegister(col2)

	f2, err := reg2.Gather()
	if err != nil {
		t.Fatalf("Gather partial failure failed: %v", err)
	}
	if v, ok := findMetricValue(t, f2, "fronius_up", map[string]string{"source": "modbus"}); !ok || v != 0 {
		t.Errorf("fronius_up{modbus} = %v (ok=%v), want 0", v, ok)
	}
	if v, ok := findMetricValue(t, f2, "fronius_up", map[string]string{"source": "solar_api"}); !ok || v != 1 {
		t.Errorf("fronius_up{solar_api} = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, f2, "fronius_inverter_power_active_watts", map[string]string{"inverter": "1"}); !ok || v != 4285.5 {
		t.Errorf("Solar API fallback inverter power = %v (ok=%v), want 4285.5", v, ok)
	}
	if v, ok := findMetricValue(t, f2, "fronius_scrape_errors_total", map[string]string{"source": "modbus", "component": "inverter"}); !ok || v != 1 {
		t.Errorf("scrape errors counter = %v (ok=%v), want 1", v, ok)
	}
}

func TestSitePowerLoadPerPhase(t *testing.T) {
	// Case 1: Time-aligned internal API inverter + smart meter per-phase active power.
	col := New(Options{
		Modbus: &fakeModbus{snap: sampleModbusSnapshot()},
		SolarAPI: &fakeSolar{
			snap: sampleSolarSnapshot(),
			internal: &solarapi.InternalSnapshot{
				Cache: []solarapi.InternalCacheData{
					{
						ComponentID: "Fronius_Inverter_test",
						PowerActivePhaseW: map[string]float64{
							"L1": 125.0,
							"L2": 126.0,
							"L3": 127.0,
						},
					},
				},
				Meters: []solarapi.InternalMeterData{
					{
						ComponentID:   "Fronius_SmartMeter_test",
						MeterLocation: "0",
						PowerActivePhaseW: map[string]float64{
							"L1": -120.0,
							"L2": -121.0,
							"L3": 250.0,
						},
					},
				},
			},
		},
		EnableSolarAPI: true,
		EnableInternal: true,
	})
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}
	wantExact := map[string]float64{"L1": 5.0, "L2": 5.0, "L3": 377.0}
	for phase, want := range wantExact {
		if v, ok := findMetricValue(t, families, "fronius_site_power_load_phase_watts", map[string]string{"phase": phase}); !ok || v != want {
			t.Errorf("internal exact load %s = %v (ok=%v), want %v", phase, v, ok, want)
		}
	}

	// Case 2: Fallback without internal API (Modbus meter + Modbus inverter/3).
	// sampleModbusSnapshot has PowerActive=4285.5 (1428.5/phase) and Meter L1=-410, L2=-420.5, L3=-420.
	col2 := New(Options{
		Modbus:         &fakeModbus{snap: sampleModbusSnapshot()},
		SolarAPI:       &fakeSolar{snap: sampleSolarSnapshot()},
		EnableSolarAPI: true,
		EnableInternal: false,
	})
	reg2 := prometheus.NewRegistry()
	reg2.MustRegister(col2)
	f2, err := reg2.Gather()
	if err != nil {
		t.Fatalf("Gather fallback failed: %v", err)
	}
	wantFallback := map[string]float64{"L1": 1018.5, "L2": 1008.0, "L3": 1008.5}
	for phase, want := range wantFallback {
		if v, ok := findMetricValue(t, f2, "fronius_site_power_load_phase_watts", map[string]string{"phase": phase}); !ok || v != want {
			t.Errorf("fallback load %s = %v (ok=%v), want %v", phase, v, ok, want)
		}
	}
}

func TestInternalEventsSimultaneousAndTransitions(t *testing.T) {
	end1 := int64(1796638287)
	end2 := int64(1796639100)
	endGlitch := int64(1796639201)

	fakeS := &fakeSolar{
		snap: sampleSolarSnapshot(),
		internal: &solarapi.InternalSnapshot{
			EventsOK: true,
			Events: []solarapi.InternalEvent{
				{UUID: "e1", Prefix: "GEN24", EventID: 1245, Code: "GEN24-1245", Label: "SmartMeterCommunicationError", SourceID: 65537, Severity: 2, Timestamp: 1796619788, ActiveUntil: nil},
				{UUID: "e2", Prefix: "GEN24", EventID: 1240, Code: "GEN24-1240", Label: "NoBatteryDetected", SourceID: 65536, Severity: 2, Timestamp: 1796637808, ActiveUntil: nil},
				{UUID: "e3", Prefix: "GEN24", EventID: 1175, Code: "GEN24-1175", Label: "PowerLow", SourceID: 5, Severity: 2, Timestamp: 1796637000, ActiveUntil: &end1},
			},
		},
	}

	col := New(Options{
		Modbus:         &fakeModbus{snap: sampleModbusSnapshot()},
		SolarAPI:       fakeS,
		EnableSolarAPI: true,
		EnableInternal: true,
	})
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	// Scrape 1: two simultaneous active conditions (1245 + 1240) and one historical inactive (1175).
	f1, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather 1 failed: %v", err)
	}
	l1245 := map[string]string{"code": "GEN24-1245", "event_id": "1245", "label": "SmartMeterCommunicationError", "source_id": "65537", "severity": "2"}
	l1240 := map[string]string{"code": "GEN24-1240", "event_id": "1240", "label": "NoBatteryDetected", "source_id": "65536", "severity": "2"}
	l1175 := map[string]string{"code": "GEN24-1175", "event_id": "1175", "label": "PowerLow", "source_id": "5", "severity": "2"}

	if v, ok := findMetricValue(t, f1, "fronius_events_active_count", nil); !ok || v != 2 {
		t.Errorf("scrape 1 active count = %v (ok=%v), want 2", v, ok)
	}
	if v, ok := findMetricValue(t, f1, "fronius_event_active", l1245); !ok || v != 1 {
		t.Errorf("scrape 1 1245 active = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, f1, "fronius_event_active", l1240); !ok || v != 1 {
		t.Errorf("scrape 1 1240 active = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, f1, "fronius_event_active", l1175); !ok || v != 0 {
		t.Errorf("scrape 1 1175 active = %v (ok=%v), want 0", v, ok)
	}
	if v, ok := findMetricValue(t, f1, "fronius_event_occurrences_total", l1240); !ok || v != 1 {
		t.Errorf("scrape 1 1240 occurrences = %v (ok=%v), want 1", v, ok)
	}

	// Scrape 2: 1240 resolves AND a brief 1s glitch (new UUID e4) occurs & clears between scrapes.
	fakeS.internal = &solarapi.InternalSnapshot{
		EventsOK: true,
		Events: []solarapi.InternalEvent{
			{UUID: "e1", Prefix: "GEN24", EventID: 1245, Code: "GEN24-1245", Label: "SmartMeterCommunicationError", SourceID: 65537, Severity: 2, Timestamp: 1796619788, ActiveUntil: nil},
			{UUID: "e2", Prefix: "GEN24", EventID: 1240, Code: "GEN24-1240", Label: "NoBatteryDetected", SourceID: 65536, Severity: 2, Timestamp: 1796637808, ActiveUntil: &end2},
			{UUID: "e4", Prefix: "GEN24", EventID: 1240, Code: "GEN24-1240", Label: "NoBatteryDetected", SourceID: 65536, Severity: 2, Timestamp: 1796639200, ActiveUntil: &endGlitch},
			{UUID: "e3", Prefix: "GEN24", EventID: 1175, Code: "GEN24-1175", Label: "PowerLow", SourceID: 5, Severity: 2, Timestamp: 1796637000, ActiveUntil: &end1},
		},
	}

	f2, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather 2 failed: %v", err)
	}
	if v, ok := findMetricValue(t, f2, "fronius_events_active_count", nil); !ok || v != 1 {
		t.Errorf("scrape 2 active count = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, f2, "fronius_event_active", l1240); !ok || v != 0 {
		t.Errorf("scrape 2 1240 active = %v (ok=%v), want 0", v, ok)
	}
	if v, ok := findMetricValue(t, f2, "fronius_event_occurrences_total", l1240); !ok || v != 2 {
		t.Errorf("scrape 2 1240 occurrences = %v (ok=%v), want 2 (caught transient glitch)", v, ok)
	}
	if v, ok := findMetricValue(t, f2, "fronius_event_last_timestamp_seconds", l1240); !ok || v != 1796639200 {
		t.Errorf("scrape 2 1240 last ts = %v (ok=%v), want 1796639200", v, ok)
	}
}

func TestInternalActiveEventsOverridesOrphanedHistory(t *testing.T) {
	// Reproduces real GEN24 behavior after power cycles/reboots: /api/status/events
	// retains orphaned activeUntil==nil entries (1119, 1240, 1245), whereas
	// /api/status/activeEvents reports only the truly active condition (1175).
	fakeS := &fakeSolar{
		snap: sampleSolarSnapshot(),
		internal: &solarapi.InternalSnapshot{
			EventsOK: true,
			Events: []solarapi.InternalEvent{
				{UUID: "orphan-1", Prefix: "GEN24", EventID: 1119, Code: "GEN24-1119", Label: "VacLow", SourceID: 6, Severity: 1, Viewer: 1, Timestamp: 1797251634, ActiveUntil: nil},
				{UUID: "orphan-2", Prefix: "GEN24", EventID: 1240, Code: "GEN24-1240", Label: "NoBatteryDetected", SourceID: 65536, Severity: 2, Viewer: 1, Timestamp: 1797251635, ActiveUntil: nil},
				{UUID: "orphan-3", Prefix: "GEN24", EventID: 1245, Code: "GEN24-1245", Label: "SmartMeterCommunicationError", SourceID: 65537, Severity: 2, Viewer: 1, Timestamp: 1797221586, ActiveUntil: nil},
				{UUID: "real-1", Prefix: "GEN24", EventID: 1175, Code: "GEN24-1175", Label: "PowerLow", SourceID: 5, Severity: 2, Viewer: 1, Timestamp: 1797259373, ActiveUntil: nil},
			},
			ActiveEventsOK: true,
			ActiveEvents: []solarapi.InternalEvent{
				{UUID: "real-1", Prefix: "GEN24", EventID: 1175, Code: "GEN24-1175", Label: "PowerLow", SourceID: 5, Severity: 2, Viewer: 1, Timestamp: 1797259373, ActiveUntil: nil},
			},
		},
	}

	col := New(Options{
		Modbus:         &fakeModbus{snap: sampleModbusSnapshot()},
		SolarAPI:       fakeS,
		EnableSolarAPI: true,
		EnableInternal: true,
	})
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	f, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}

	if v, ok := findMetricValue(t, f, "fronius_events_active_count", nil); !ok || v != 1 {
		t.Errorf("active count = %v (ok=%v), want 1", v, ok)
	}
	l1175 := map[string]string{"code": "GEN24-1175", "event_id": "1175", "label": "PowerLow", "source_id": "5", "severity": "2"}
	if v, ok := findMetricValue(t, f, "fronius_event_active", l1175); !ok || v != 1 {
		t.Errorf("GEN24-1175 active = %v (ok=%v), want 1", v, ok)
	}
	// Each orphaned history entry must report active=0 while still keeping occurrence count=1.
	for _, tc := range []map[string]string{
		{"code": "GEN24-1119", "event_id": "1119", "label": "VacLow", "source_id": "6", "severity": "1"},
		{"code": "GEN24-1240", "event_id": "1240", "label": "NoBatteryDetected", "source_id": "65536", "severity": "2"},
		{"code": "GEN24-1245", "event_id": "1245", "label": "SmartMeterCommunicationError", "source_id": "65537", "severity": "2"},
	} {
		if v, ok := findMetricValue(t, f, "fronius_event_active", tc); !ok || v != 0 {
			t.Errorf("%s active = %v (ok=%v), want 0 (orphaned history)", tc["code"], v, ok)
		}
		if v, ok := findMetricValue(t, f, "fronius_event_occurrences_total", tc); !ok || v != 1 {
			t.Errorf("%s occurrences = %v (ok=%v), want 1", tc["code"], v, ok)
		}
	}
}

func TestInternalBatteryConfigMetricsAndFallback(t *testing.T) {
	// 1. Hybrid mode: Modbus owns storage_min_reserve_ratio (0.07 in sampleModbusSnapshot),
	// while battery config emits storage_max_soc_limit_ratio (0.97), storage_min_soc_limit_ratio (0.25), etc.
	col := New(Options{
		Modbus:         &fakeModbus{snap: sampleModbusSnapshot()},
		SolarAPI:       &fakeSolar{snap: sampleSolarSnapshot(), internal: sampleInternalSnapshot()},
		EnableSolarAPI: true,
		EnableInternal: true,
	})
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}

	s0 := map[string]string{"storage": "0"}
	checks := map[string]float64{
		"fronius_storage_max_soc_limit_ratio":          0.97,
		"fronius_storage_min_soc_limit_ratio":          0.25,
		"fronius_storage_min_reserve_ratio":            0.07, // Modbus wins in hybrid mode
		"fronius_storage_backup_reserve_ratio":         0.07,
		"fronius_storage_backup_critical_soc_ratio":    0.07,
		"fronius_storage_calibration_enabled":          0,
		"fronius_storage_service_mode_enabled":         0,
		"fronius_storage_config_grid_charging_enabled": 0,
		"fronius_storage_config_ac_charging_enabled":   0,
		"fronius_storage_support_soc_active":           0,
		"fronius_storage_support_soc_ratio":            0.70,
	}
	for metric, want := range checks {
		if v, ok := findMetricValue(t, families, metric, s0); !ok || v != want {
			t.Errorf("%s = %v (ok=%v), want %v", metric, v, ok, want)
		}
	}
	if v, ok := findMetricValue(t, families, "fronius_storage_soc_mode_info", map[string]string{"storage": "0", "mode": "manual"}); !ok || v != 1 {
		t.Errorf("fronius_storage_soc_mode_info = %v (ok=%v), want 1", v, ok)
	}

	// 2. Without Modbus: storage_min_reserve_ratio falls back to battery config SoCMinRatio (0.25).
	colNoModbus := New(Options{
		SolarAPI:       &fakeSolar{snap: sampleSolarSnapshot(), internal: sampleInternalSnapshot()},
		EnableSolarAPI: true,
		EnableInternal: true,
	})
	reg2 := prometheus.NewRegistry()
	reg2.MustRegister(colNoModbus)
	f2, err := reg2.Gather()
	if err != nil {
		t.Fatalf("Gather no-modbus failed: %v", err)
	}
	if v, ok := findMetricValue(t, f2, "fronius_storage_min_reserve_ratio", s0); !ok || v != 0.25 {
		t.Errorf("no-modbus storage_min_reserve_ratio fallback = %v (ok=%v), want 0.25", v, ok)
	}

	// 3. Verify extended powerunit, status, and command metrics.
	if v, ok := findMetricValue(t, families, "fronius_mppt_connected_peak_power_watts", map[string]string{"inverter": "1", "module": "1"}); !ok || v != 5915 {
		t.Errorf("mppt 1 connected peak = %v (ok=%v), want 5915", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_mppt_connected_peak_power_watts", map[string]string{"inverter": "1", "module": "2"}); !ok || v != 5005 {
		t.Errorf("mppt 2 connected peak = %v (ok=%v), want 5005", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_mppt_dynamic_peak_mode", map[string]string{"inverter": "1", "module": "1"}); !ok || v != 1 {
		t.Errorf("mppt 1 dynamic peak mode = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_inverter_backup_mode_type", map[string]string{"inverter": "1"}); !ok || v != 1 {
		t.Errorf("backup mode type = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_inverter_insulation_warning_threshold_ohms", map[string]string{"inverter": "1"}); !ok || v != 100000 {
		t.Errorf("iso warning threshold = %v (ok=%v), want 100000", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_device_status", map[string]string{"type": "inverter", "id": "1"}); !ok || v != 1 {
		t.Errorf("device status inverter = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_firmware_info", map[string]string{"component": "GEN24", "version": "1.42.9-1"}); !ok || v != 1 {
		t.Errorf("firmware info GEN24 = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_network_interface_connected", map[string]string{"interface": "wlan0", "mode": "station"}); !ok || v != 1 {
		t.Errorf("wlan0 connected = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_firmware_update_running", nil); !ok || v != 0 {
		t.Errorf("update running = %v (ok=%v), want 0", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_cloud_mqtt_connected", nil); !ok || v != 1 {
		t.Errorf("cloud mqtt connected = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_storage_night_preservation_soc_ratio", s0); !ok || v != 0.09 {
		t.Errorf("night preservation soc = %v (ok=%v), want 0.09", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_inverter_standby", map[string]string{"inverter": "1"}); !ok || v != 0 {
		t.Errorf("inverter standby = %v (ok=%v), want 0", v, ok)
	}
}

func TestSitePowerFlowBreakdown(t *testing.T) {
	cases := []struct {
		name                                                                          string
		pv, grid, akku, load                                                          float64
		wantConsumed, wantFromBat, wantToBat, wantGridToBat, wantToGrid, wantFromGrid float64
	}{
		{
			name:          "sunny surplus with inverter DC-AC loss",
			pv:            5000,
			grid:          -1800, // exporting 1800 W
			akku:          -2000, // charging 2000 W
			load:          -1155, // AC load 1155 W (45 W inverter loss)
			wantConsumed:  1155,  // AC-congruent with load!
			wantFromBat:   0,
			wantToBat:     2000,
			wantGridToBat: 0,
			wantToGrid:    1800,
			wantFromGrid:  0,
		},
		{
			name:          "cloudy PV plus battery discharge",
			pv:            300,
			grid:          0,
			akku:          400,  // discharging 400 W DC
			load:          -655, // AC load 655 W (45 W loss)
			wantConsumed:  255,
			wantFromBat:   400, // consumed + from_battery == 655 == load
			wantToBat:     0,
			wantGridToBat: 0,
			wantToGrid:    0,
			wantFromGrid:  0,
		},
		{
			name:          "night battery only with DC-AC loss",
			pv:            0,
			grid:          0,
			akku:          500,  // discharging 500 W DC
			load:          -460, // AC load 460 W (40 W loss)
			wantConsumed:  0,
			wantFromBat:   460, // AC-congruent with load!
			wantToBat:     0,
			wantGridToBat: 0,
			wantToGrid:    0,
			wantFromGrid:  0,
		},
		{
			name:          "night heavy load battery plus grid import",
			pv:            0,
			grid:          1500,  // importing 1500 W
			akku:          5000,  // discharging 5000 W DC
			load:          -6400, // AC load 6400 W
			wantConsumed:  0,
			wantFromBat:   4900, // 4900 + 1500 == 6400 == load
			wantToBat:     0,
			wantGridToBat: 0,
			wantToGrid:    0,
			wantFromGrid:  1500,
		},
		{
			name:          "forced night grid-to-battery recharge with AC-DC loss",
			pv:            0,
			grid:          649.1,   // importing 649.1 W AC (147.6625 W house + 501.4375 W inverter AC input)
			akku:          -458.09, // charging 458.09 W DC (~43.35 W AC-DC conversion loss)
			load:          -147.6625,
			wantConsumed:  0,
			wantFromBat:   0,
			wantToBat:     0,        // no solar PV charging
			wantGridToBat: 501.4375, // from_grid + grid_to_battery == 649.1 == gridImport
			wantToGrid:    0,
			wantFromGrid:  147.6625, // AC-congruent with load!
		},
		{
			name:          "mixed low PV plus grid-to-battery recharge",
			pv:            300,
			grid:          440,  // 200 W house + 240 W inverter AC input
			akku:          -500, // 300 W PV + 200 W DC from grid (40 W AC-DC loss)
			load:          -200,
			wantConsumed:  0,
			wantFromBat:   0,
			wantToBat:     300, // PV -> battery
			wantGridToBat: 240, // Grid -> battery (AC side)
			wantToGrid:    0,
			wantFromGrid:  200, // Grid -> home == load
		},
		{
			name:          "PV charging plus partial grid import for house load",
			pv:            800,
			grid:          230,  // grid covers deficit of house load while inverter outputs +270 W AC
			akku:          -500, // battery charged purely from PV
			load:          -500,
			wantConsumed:  270, // 270 + 230 == 500 == load
			wantFromBat:   0,
			wantToBat:     500,
			wantGridToBat: 0,
			wantToGrid:    0,
			wantFromGrid:  230,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := &solarapi.Snapshot{
				PowerFlow: &solarapi.PowerFlowData{
					Site: solarapi.PowerFlowSite{
						Mode:          "bidirectional",
						MeterLocation: "grid",
						PowerPV:       ptrF(tc.pv),
						PowerGrid:     ptrF(tc.grid),
						PowerAkku:     ptrF(tc.akku),
						PowerLoad:     ptrF(tc.load),
					},
				},
			}
			col := New(Options{
				SolarAPI:       &fakeSolar{snap: snap},
				EnableSolarAPI: true,
			})
			reg := prometheus.NewRegistry()
			reg.MustRegister(col)
			families, err := reg.Gather()
			if err != nil {
				t.Fatalf("Gather failed: %v", err)
			}
			want := map[string]float64{
				"pv":              tc.pv,
				"load":            -tc.load,
				"consumed":        tc.wantConsumed,
				"from_battery":    tc.wantFromBat,
				"to_battery":      tc.wantToBat,
				"grid_to_battery": tc.wantGridToBat,
				"to_grid":         tc.wantToGrid,
				"from_grid":       tc.wantFromGrid,
			}
			for flow, w := range want {
				if v, ok := findMetricValue(t, families, "fronius_site_power_flow_watts", map[string]string{"flow": flow}); !ok || math.Abs(v-w) > 1e-9 {
					t.Errorf("flow=%s got %v (ok=%v), want %v", flow, v, ok, w)
				}
			}
		})
	}
}

func TestCounterMonotonicGuard(t *testing.T) {
	mb := &fakeModbus{snap: sampleModbusSnapshot()}
	// Set realistic starting counter values.
	mb.snap.Meters[0].Meter.EnergyImportWh = ptrF(83959)
	mb.snap.Meters[0].Meter.EnergyExportWh = ptrF(838)
	mb.snap.Inverter.ExtendedStatus.ActiveEnergyWh = ptrF(18993)

	col := New(Options{
		Modbus: mb,
	})
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	// Scrape 1: baseline values emitted.
	f1, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather 1 failed: %v", err)
	}
	if v, ok := findMetricValue(t, f1, "fronius_meter_energy_import_watthours_total", map[string]string{"meter": "0"}); !ok || v != 83959 {
		t.Fatalf("scrape 1 import = %v (ok=%v), want 83959", v, ok)
	}
	if v, ok := findMetricValue(t, f1, "fronius_meter_energy_export_watthours_total", map[string]string{"meter": "0"}); !ok || v != 838 {
		t.Fatalf("scrape 1 export = %v (ok=%v), want 838", v, ok)
	}
	if v, ok := findMetricValue(t, f1, "fronius_inverter_energy_watthours_total", map[string]string{"inverter": "1"}); !ok || v != 18993 {
		t.Fatalf("scrape 1 inv energy = %v (ok=%v), want 18993", v, ok)
	}

	// Scrape 2: simulate GEN24 meter zero-glitch, inverter minor backward dip, and MPPT 1 drop while MPPT 2 advances.
	mb.snap.Meters[0].Meter.PowerActiveTotal = ptrF(17.5)
	mb.snap.Meters[0].Meter.EnergyImportWh = ptrF(0)
	mb.snap.Meters[0].Meter.EnergyExportWh = ptrF(0)
	mb.snap.Inverter.ExtendedStatus.ActiveEnergyWh = ptrF(18980)
	mb.snap.Inverter.MPPT.Modules[0].EnergyWh = ptrF(0)       // MPPT 1 drops to 0 -> suppress
	mb.snap.Inverter.MPPT.Modules[1].EnergyWh = ptrF(5100300) // MPPT 2 increases -> emit

	f2, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather 2 failed: %v", err)
	}
	if v, ok := findMetricValue(t, f2, "fronius_meter_power_active_total_watts", map[string]string{"meter": "0"}); !ok || v != 17.5 {
		t.Errorf("scrape 2 meter power = %v (ok=%v), want 17.5", v, ok)
	}
	if v, ok := findMetricValue(t, f2, "fronius_meter_energy_import_watthours_total", map[string]string{"meter": "0"}); ok {
		t.Errorf("scrape 2 import drop to 0 should be omitted, got %v", v)
	}
	if v, ok := findMetricValue(t, f2, "fronius_meter_energy_export_watthours_total", map[string]string{"meter": "0"}); ok {
		t.Errorf("scrape 2 export drop to 0 should be omitted, got %v", v)
	}
	if v, ok := findMetricValue(t, f2, "fronius_inverter_energy_watthours_total", map[string]string{"inverter": "1"}); ok {
		t.Errorf("scrape 2 inverter minor dip should be omitted, got %v", v)
	}
	if v, ok := findMetricValue(t, f2, "fronius_mppt_energy_watthours_total", map[string]string{"inverter": "1", "module": "1", "name": "MPPT 1"}); ok {
		t.Errorf("scrape 2 MPPT 1 drop to 0 should be omitted, got %v", v)
	}
	if v, ok := findMetricValue(t, f2, "fronius_mppt_energy_watthours_total", map[string]string{"inverter": "1", "module": "2", "name": "MPPT 2"}); !ok || v != 5100300 {
		t.Errorf("scrape 2 MPPT 2 = %v (ok=%v), want 5100300", v, ok)
	}

	// Scrape 3: recovery to >= previous high-water mark emits cleanly.
	mb.snap.Meters[0].Meter.EnergyImportWh = ptrF(83959)
	mb.snap.Meters[0].Meter.EnergyExportWh = ptrF(839)
	mb.snap.Inverter.ExtendedStatus.ActiveEnergyWh = ptrF(18994)
	mb.snap.Inverter.MPPT.Modules[0].EnergyWh = ptrF(6500150)

	f3, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather 3 failed: %v", err)
	}
	if v, ok := findMetricValue(t, f3, "fronius_meter_energy_import_watthours_total", map[string]string{"meter": "0"}); !ok || v != 83959 {
		t.Errorf("scrape 3 import recovery = %v (ok=%v), want 83959", v, ok)
	}
	if v, ok := findMetricValue(t, f3, "fronius_meter_energy_export_watthours_total", map[string]string{"meter": "0"}); !ok || v != 839 {
		t.Errorf("scrape 3 export recovery = %v (ok=%v), want 839", v, ok)
	}
	if v, ok := findMetricValue(t, f3, "fronius_inverter_energy_watthours_total", map[string]string{"inverter": "1"}); !ok || v != 18994 {
		t.Errorf("scrape 3 inv energy recovery = %v (ok=%v), want 18994", v, ok)
	}
	if v, ok := findMetricValue(t, f3, "fronius_mppt_energy_watthours_total", map[string]string{"inverter": "1", "module": "1", "name": "MPPT 1"}); !ok || v != 6500150 {
		t.Errorf("scrape 3 MPPT 1 recovery = %v (ok=%v), want 6500150", v, ok)
	}
}

func TestSurplusStatusCachingFallbackAndModbusOnly(t *testing.T) {
	// 1. After a Prometheus scrape, SurplusStatus reuses cached snapshot with zero extra inverter calls.
	// With default OnDelay (3m), a single scrape holds OFF in on_delay until sustained.
	mb := &fakeModbus{snap: sampleModbusSnapshot()}
	sol := &fakeSolar{snap: sampleSolarSnapshot(), internal: sampleInternalSnapshot()}
	col := New(Options{
		Modbus:         mb,
		SolarAPI:       sol,
		EnableSolarAPI: true,
		EnableInternal: true,
		Surplus:        surplus.NewEvaluator(surplus.DefaultConfig()),
	})
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}
	if v, ok := findMetricValue(t, families, "fronius_surplus_available", nil); !ok || v != 0 {
		t.Errorf("fronius_surplus_available on first scrape = %v (ok=%v), want 0 (on_delay)", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_surplus_power_watts", nil); !ok || v != 3148.5 {
		t.Errorf("fronius_surplus_power_watts = %v (ok=%v), want 3148.5", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_surplus_hold_state", nil); !ok || v != surplus.HoldNone {
		t.Errorf("fronius_surplus_hold_state on first scrape = %v (ok=%v), want %d", v, ok, surplus.HoldNone)
	}
	if v, ok := findMetricValue(t, families, "fronius_surplus_delay_state", nil); !ok || v != surplus.DelayOn {
		t.Errorf("fronius_surplus_delay_state on first scrape = %v (ok=%v), want %d", v, ok, surplus.DelayOn)
	}
	if v, ok := findMetricValue(t, families, "fronius_surplus_hold_remaining_seconds", nil); !ok || v != 0 {
		t.Errorf("fronius_surplus_hold_remaining_seconds on first scrape = %v (ok=%v), want 0", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_surplus_delay_remaining_seconds", nil); !ok || v <= 0 {
		t.Errorf("fronius_surplus_delay_remaining_seconds on first scrape = %v (ok=%v), want >0", v, ok)
	}

	mbBefore, solBefore := mb.calls, sol.calls
	st := col.SurplusStatus(context.Background())
	if mb.calls != mbBefore || sol.calls != solBefore {
		t.Errorf("cached SurplusStatus triggered extra scrapes: modbus %d->%d, solar %d->%d",
			mbBefore, mb.calls, solBefore, sol.calls)
	}
	if st.Surplus || st.Stale || st.Reason != "on_delay" || st.DelayRemainingSeconds <= 0 {
		t.Errorf("cached SurplusStatus = %+v, want OFF/fresh/on_delay with delay>0", st)
	}
	if st.BatterySoCPercent == nil || *st.BatterySoCPercent != 68.4 {
		t.Errorf("BatterySoCPercent = %v, want 68.4", st.BatterySoCPercent)
	}
	if st.InverterSurplusAvailable == nil || *st.InverterSurplusAvailable {
		t.Errorf("InverterSurplusAvailable = %v, want false", st.InverterSurplusAvailable)
	}

	// 2. Cold cache triggers a single on-demand fallback scrape (Modbus-only mode also works).
	mbOnly := &fakeModbus{snap: sampleModbusSnapshot()}
	immediateCfg := surplus.DefaultConfig()
	immediateCfg.OnDelay = 0
	colModbusOnly := New(Options{
		Modbus:  mbOnly,
		Surplus: surplus.NewEvaluator(immediateCfg),
	})
	st2 := colModbusOnly.SurplusStatus(context.Background())
	if mbOnly.calls != 1 {
		t.Errorf("cold SurplusStatus modbus calls = %d, want 1", mbOnly.calls)
	}
	if !st2.Surplus || st2.Stale {
		t.Errorf("Modbus-only SurplusStatus = %+v, want ON/fresh", st2)
	}
	if st2.GridExportWatts == nil || *st2.GridExportWatts != 1250.5 {
		t.Errorf("Modbus-only GridExportWatts = %v, want 1250.5", st2.GridExportWatts)
	}
	if st2.PVPowerWatts == nil || *st2.PVPowerWatts != 6307.0 {
		t.Errorf("Modbus-only PVPowerWatts = %v, want 6307.0", st2.PVPowerWatts)
	}
	if st2.BatteryPowerWatts == nil || *st2.BatteryPowerWatts != -1898.0 {
		t.Errorf("Modbus-only BatteryPowerWatts = %v, want -1898.0", st2.BatteryPowerWatts)
	}
	if st2.BatterySoCPercent == nil || *st2.BatterySoCPercent != 68.4 {
		t.Errorf("Modbus-only BatterySoCPercent = %v, want 68.4", st2.BatterySoCPercent)
	}
	if st2.LoadPowerWatts == nil || *st2.LoadPowerWatts != 3035.0 {
		t.Errorf("Modbus-only LoadPowerWatts = %v, want 3035.0", st2.LoadPowerWatts)
	}

	// 3. After switching ON, a grid import deficit during min_on emits both HoldMinOn (1) and DelayOff (2).
	mbOnly.snap.Meters[0].Meter.PowerActiveTotal = ptrF(250.0)
	regModbus := prometheus.NewRegistry()
	regModbus.MustRegister(colModbusOnly)
	fModbus, err := regModbus.Gather()
	if err != nil {
		t.Fatalf("Gather modbus-only failed: %v", err)
	}
	if v, ok := findMetricValue(t, fModbus, "fronius_surplus_available", nil); !ok || v != 1 {
		t.Errorf("fronius_surplus_available during min_on = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, fModbus, "fronius_surplus_hold_state", nil); !ok || v != surplus.HoldMinOn {
		t.Errorf("fronius_surplus_hold_state during min_on = %v (ok=%v), want %d", v, ok, surplus.HoldMinOn)
	}
	if v, ok := findMetricValue(t, fModbus, "fronius_surplus_delay_state", nil); !ok || v != surplus.DelayOff {
		t.Errorf("fronius_surplus_delay_state during deficit = %v (ok=%v), want %d", v, ok, surplus.DelayOff)
	}
	if v, ok := findMetricValue(t, fModbus, "fronius_surplus_hold_remaining_seconds", nil); !ok || v <= 0 {
		t.Errorf("fronius_surplus_hold_remaining_seconds = %v (ok=%v), want >0", v, ok)
	}
	if v, ok := findMetricValue(t, fModbus, "fronius_surplus_delay_remaining_seconds", nil); !ok || v <= 0 {
		t.Errorf("fronius_surplus_delay_remaining_seconds = %v (ok=%v), want >0", v, ok)
	}
}

func TestModbusExtendedMetricsAndZeroActWhFallback(t *testing.T) {
	mb := &fakeModbus{snap: sampleModbusSnapshot()}
	// Simulate unimplemented Model 122 ActWh returning 0: must fall back to Solar API TOTAL_ENERGY!
	mb.snap.Inverter.ExtendedStatus.ActiveEnergyWh = ptrF(0)
	sol := &fakeSolar{snap: sampleSolarSnapshot()}

	col := New(Options{
		Modbus:         mb,
		SolarAPI:       sol,
		EnableSolarAPI: true,
	})
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}

	if v, ok := findMetricValue(t, families, "fronius_inverter_energy_watthours_total", map[string]string{"inverter": "1"}); !ok || v != 12345678.5 {
		t.Errorf("ActWh=0 fallback inverter_energy_watthours_total = %v (ok=%v), want 12345678.5", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_inverter_rtc_timestamp_seconds", map[string]string{"inverter": "1"}); !ok || v != 1797590427 {
		t.Errorf("fronius_inverter_rtc_timestamp_seconds = %v (ok=%v), want 1797590427", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_storage_rated_energy_watthours", map[string]string{"storage": "0"}); !ok || v != 10225 {
		t.Errorf("fronius_storage_rated_energy_watthours = %v (ok=%v), want 10225", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_inverter_grid_connect_control", map[string]string{"inverter": "1"}); !ok || v != 1 {
		t.Errorf("fronius_inverter_grid_connect_control = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_inverter_power_factor_setpoint", map[string]string{"inverter": "1"}); !ok || v != 1.0 {
		t.Errorf("fronius_inverter_power_factor_setpoint = %v (ok=%v), want 1.0", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_inverter_reactive_power_limit_ratio", map[string]string{"inverter": "1"}); !ok || v != 1.0 {
		t.Errorf("fronius_inverter_reactive_power_limit_ratio = %v (ok=%v), want 1.0", v, ok)
	}
	if v, ok := findMetricValue(t, families, "fronius_storage_rate_revert_seconds", map[string]string{"storage": "0"}); !ok || v != 0 {
		t.Errorf("fronius_storage_rate_revert_seconds = %v (ok=%v), want 0", v, ok)
	}
	// Normal operation (bitmasks=0) must emit zero decoded flag series.
	if _, ok := findMetricValue(t, families, "fronius_inverter_event_flag_active", nil); ok {
		t.Error("expected no fronius_inverter_event_flag_active series when bitmasks are 0")
	}

	// Active bits in inverter & meter bitmasks must emit human-readable decoded flags.
	mb.snap.Inverter.Inverter.Event1 = ptrU32((1 << 0) | (1 << 10))
	mb.snap.Inverter.Inverter.VendorEvt2 = ptrU32(1 << 12)
	mb.snap.Meters[0].Meter.Events = ptrU32(1 << 6)
	families2, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather 2 failed: %v", err)
	}
	if v, ok := findMetricValue(t, families2, "fronius_inverter_event_flag_active", map[string]string{"inverter": "1", "register": "evt1", "flag": "GROUND_FAULT"}); !ok || v != 1 {
		t.Errorf("GROUND_FAULT flag = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, families2, "fronius_inverter_event_flag_active", map[string]string{"inverter": "1", "register": "evt1", "flag": "AC_OVER_VOLT"}); !ok || v != 1 {
		t.Errorf("AC_OVER_VOLT flag = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, families2, "fronius_inverter_event_flag_active", map[string]string{"inverter": "1", "register": "vendor2", "flag": "ARC_DETECTED"}); !ok || v != 1 {
		t.Errorf("ARC_DETECTED flag = %v (ok=%v), want 1", v, ok)
	}
	if v, ok := findMetricValue(t, families2, "fronius_meter_event_flag_active", map[string]string{"meter": "0", "flag": "OVER_VOLTAGE"}); !ok || v != 1 {
		t.Errorf("meter OVER_VOLTAGE flag = %v (ok=%v), want 1", v, ok)
	}
}
