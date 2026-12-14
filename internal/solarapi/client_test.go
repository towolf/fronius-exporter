package solarapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSolarAPIScrapeGen24Full(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/solar_api/v1/GetActiveDeviceInfo.cgi", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"Head": {"Status": {"Code": 0, "Reason": "", "UserMessage": ""}},
			"Body": {"Data": {
				"Inverter": {"1": {"DT": 242, "Serial": "34123456"}},
				"Storage": {"0": {"DT": -1, "Serial": "BYDHVS123"}},
				"Meter": {"0": {"DT": -1, "Serial": "24998877"}},
				"Ohmpilot": {"0": {"DT": -1, "Serial": "28136344"}}
			}}
		}`))
	})
	mux.HandleFunc("/solar_api/v1/GetPowerFlowRealtimeData.fcgi", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"Head": {"Status": {"Code": 0}},
			"Body": {"Data": {
				"Site": {
					"Mode": "bidirectional",
					"Meter_Location": "grid",
					"BackupMode": false,
					"BatteryStandby": false,
					"P_Grid": -1250.5,
					"P_Load": -1137.0,
					"P_Akku": -1898.0,
					"P_PV": 6307.0,
					"rel_Autonomy": 100.0,
					"rel_SelfConsumption": 80.17,
					"E_Day": null,
					"E_Year": null,
					"E_Total": 12345678.5
				},
				"Inverters": {
					"1": {"DT": 242, "P": 4285.5, "SOC": 68.4, "Battery_Mode": "normal", "E_Day": null, "E_Year": null, "E_Total": 12345678.5}
				},
				"Version": "12"
			}}
		}`))
	})
	mux.HandleFunc("/solar_api/v1/GetStorageRealtimeData.cgi", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"Head": {"Status": {"Code": 0}},
			"Body": {"Data": {
				"0": {
					"Controller": {
						"Capacity_Maximum": 10240.0,
						"DesignedCapacity": 10240.0,
						"StateOfCharge_Relative": 68.4,
						"Voltage_DC": 365.2,
						"Current_DC": 5.2,
						"Temperature_Cell": 26.5,
						"Status_BatteryCell": 3.0,
						"Enable": 1,
						"Details": {
							"Manufacturer": "BYD",
							"Model": "BYD Battery-Box Premium HVS+",
							"Serial": "BYDHVS123"
						}
					},
					"Modules": []
				}
			}}
		}`))
	})
	mux.HandleFunc("/solar_api/v1/GetInverterRealtimeData.cgi", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("DataCollection") == "3PInverterData" {
			_, _ = w.Write([]byte(`{
				"Head": {"Status": {"Code": 0}},
				"Body": {"Data": {
					"IAC_L1": {"Unit": "A", "Value": 6.2},
					"IAC_L2": {"Unit": "A", "Value": 6.1},
					"IAC_L3": {"Unit": "A", "Value": 6.3},
					"UAC_L1": {"Unit": "V", "Value": 231.1},
					"UAC_L2": {"Unit": "V", "Value": 231.5},
					"UAC_L3": {"Unit": "V", "Value": 230.9}
				}}
			}`))
			return
		}
		_, _ = w.Write([]byte(`{
			"Head": {"Status": {"Code": 0}},
			"Body": {"Data": {
				"DeviceStatus": {"ErrorCode": 0, "StatusCode": 7, "InverterState": "Running"},
				"PAC": {"Unit": "W", "Value": 4285.5},
				"SAC": {"Unit": "VA", "Value": 4290.0},
				"FAC": {"Unit": "Hz", "Value": 50.01},
				"IAC": {"Unit": "A", "Value": 18.6},
				"UDC": {"Unit": "V", "Value": 580.5},
				"IDC": {"Unit": "A", "Value": 7.25},
				"UDC_2": {"Unit": "V", "Value": 512.0},
				"IDC_2": {"Unit": "A", "Value": 4.10},
				"UDC_3": {"Unit": "V", "Value": null},
				"IDC_3": {"Unit": "A", "Value": null},
				"DAY_ENERGY": {"Unit": "Wh", "Value": null},
				"TOTAL_ENERGY": {"Unit": "Wh", "Value": 12345678.5}
			}}
		}`))
	})
	mux.HandleFunc("/solar_api/v1/GetMeterRealtimeData.cgi", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"Head": {"Status": {"Code": 0}},
			"Body": {"Data": {
				"0": {
					"Details": {"Manufacturer": "Fronius", "Model": "Smart Meter TS 65A-3", "Serial": "24998877"},
					"Enable": 1,
					"Visible": 1,
					"Meter_Location_Current": 0,
					"PowerReal_P_Sum": -1250.5,
					"EnergyReal_WAC_Sum_Consumed": 1320000,
					"EnergyReal_WAC_Sum_Produced": 8450000
				}
			}}
		}`))
	})
	mux.HandleFunc("/solar_api/v1/GetOhmPilotRealtimeData.cgi", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"Head": {"Status": {"Code": 0}},
			"Body": {"Data": {
				"0": {
					"Details": {"Manufacturer": "Fronius", "Model": "Ohmpilot", "Serial": "28136344", "Hardware": "3", "Software": "1.0.28-1"},
					"CodeOfState": 0,
					"CodeOfError": 0,
					"PowerReal_PAC_Sum": 1500.0,
					"EnergyReal_WAC_Sum_Consumed": 450120,
					"Temperature_Channel_1": 54.2
				}
			}}
		}`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := New(Options{BaseURL: srv.URL, HTTPClient: srv.Client()})
	snap := client.Scrape(context.Background(), ScrapeOptions{IncludeInverter3P: true})

	if len(snap.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", snap.Errors)
	}
	if snap.PowerFlow == nil || snap.PowerFlow.Site.PowerPV == nil || *snap.PowerFlow.Site.PowerPV != 6307.0 {
		t.Fatalf("unexpected PowerFlow: %+v", snap.PowerFlow)
	}
	if snap.PowerFlow.Site.EnergyDay != nil {
		t.Errorf("expected nil E_Day on GEN24, got %v", *snap.PowerFlow.Site.EnergyDay)
	}
	if snap.PowerFlow.Site.BackupMode == nil || *snap.PowerFlow.Site.BackupMode {
		t.Errorf("expected BackupMode=false")
	}
	if st := snap.Storage["0"].Controller; st.TemperatureCell == nil || *st.TemperatureCell != 26.5 {
		t.Errorf("unexpected BYD cell temp: %+v", st)
	}
	if inv := snap.InverterCommon["1"]; inv.DeviceStatus.StatusCode != 7 || inv.DeviceStatus.InverterState != "Running" {
		t.Errorf("unexpected inverter status: %+v", inv.DeviceStatus)
	}
	if p3 := snap.Inverter3P["1"]; p3.UACL1.Value == nil || *p3.UACL1.Value != 231.1 {
		t.Errorf("unexpected 3P data: %+v", p3)
	}
	if op := snap.OhmPilots["0"]; op.TemperatureChannel1 == nil || *op.TemperatureChannel1 != 54.2 {
		t.Errorf("unexpected ohmpilot data: %+v", op)
	}
}

func TestInternalAPIAndUnauthorizedHandling(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/components/readable", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"Head": {"Status": {"Code": 0}},
			"Body": {"Data": {
				"BYD_Storage_0123456789ab": {
					"attributes": {"manufacturer": "BYD", "model": "HVS+", "serial": "BYD-TEST-001"},
					"channels": {
						"BAT_VALUE_STATE_OF_HEALTH_RELATIVE_U16": 99.0,
						"BAT_TEMPERATURE_CELL_MIN_F64": 16.4,
						"BAT_TEMPERATURE_CELL_MAX_F64": 19.8,
						"DEVICE_TEMPERATURE_AMBIENTEMEAN_F32": 35.4,
						"BAT_ENERGYACTIVE_MAX_CAPACITY_F64": 36810000.0,
						"BAT_ENERGYACTIVE_ESTIMATION_MAX_CAPACITY_F64": 36810000.0,
						"BAT_ENERGYACTIVE_LIFETIME_CHARGED_F64": 7200000000.0,
						"BAT_ENERGYACTIVE_LIFETIME_DISCHARGED_F64": 6480000000.0,
						"DCLINK_POWERACTIVE_MAX_F32": 10225.0,
						"DCLINK_POWERACTIVE_LIMIT_DISCHARGE_F64": 10225.0,
						"BAT_MODE_STATUS_BATTERY_U32": 0.0,
						"BAT_MODE_STATUS_BMS_U32": 0.0
					}
				},
				"Fronius_Inverter_fedcba987654": {
					"channels": {
						"ACBRIDGE_POWERACTIVE_MEAN_01_F32": 125.0,
						"ACBRIDGE_POWERACTIVE_MEAN_02_F32": 126.0,
						"ACBRIDGE_POWERACTIVE_MEAN_03_F32": 127.0,
						"ACBRIDGE_POWERACTIVE_SUM_MEAN_F32": -501.0,
						"DEVICE_TEMPERATURE_AMBIENTMEAN_01_F32": 45.5,
						"MODULE_TEMPERATURE_MEAN_01_F32": 41.0,
						"MODULE_TEMPERATURE_MEAN_03_F32": 36.2,
						"MODULE_TEMPERATURE_MEAN_04_F32": 38.0,
						"FANCONTROL_PERCENT_01_F32": 35.0,
						"FANCONTROL_PERCENT_02_F32": 0.0,
						"DEVICE_TIME_UPTIME_SUM_F32": 86400.0,
						"ACBRIDGE_TIME_BACKUPMODE_UPTIME_SUM_F32": 120.0,
						"DCLINK_VOLTAGE_MEAN_F32": 414.5,
						"ISO_RESISTANCE_MEAN_F32": 321740000.0,
						"BAT_ENERGYACTIVE_ACTIVECHARGE_SUM_01_U64": 895173.0,
						"BAT_ENERGYACTIVE_ACTIVEDISCHARGE_SUM_01_U64": 6480000.0,
						"POWERMANAGER_VALUE_SURPLUS_POWER_AVAILABLE_U8": 0.0
					}
				},
				"Fronius_SmartMeter_112233445566": {
					"attributes": {"meter-location": "0"},
					"channels": {
						"SMARTMETER_POWERACTIVE_MEAN_01_F64": -120.0,
						"SMARTMETER_POWERACTIVE_MEAN_02_F64": -121.0,
						"SMARTMETER_POWERACTIVE_MEAN_03_F64": 250.0,
						"SMARTMETER_POWERACTIVE_MEAN_SUM_F64": 904.5
					}
				}
			}}
		}`))
	})
	mux.HandleFunc("/api/status/events", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"uuid":"u-1","prefix":"GEN24","eventID":1245,"label":"SmartMeterCommunicationError","sourceID":65537,"severity":2,"type":0,"viewer":1,"timestamp":1796619788,"activeUntil":null},
			{"uuid":"u-2","prefix":"GEN24","eventID":1240,"label":"NoBatteryDetected","sourceID":65536,"severity":2,"type":0,"viewer":1,"timestamp":1796637808,"activeUntil":1796638287},
			{"uuid":"u-tech","prefix":"GEN24","eventID":1197,"label":"IsolationMeasurementTriggered","sourceID":3,"severity":3,"type":0,"viewer":2,"timestamp":1796638200,"activeUntil":1796638250},
			{"uuid":"u-internal","prefix":"GEN24","eventID":1379,"label":"AllInetIfaceDown","sourceID":65554,"severity":2,"type":0,"viewer":3,"timestamp":1796638280,"activeUntil":null},
			{"uuid":"u-skip","prefix":"BYD3","eventID":4294967295,"label":"","sourceID":253,"severity":3,"type":1,"viewer":3,"timestamp":1796638286,"activeUntil":1796638286}
		]`))
	})
	mux.HandleFunc("/api/status/activeEvents", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"uuid":"u-1","prefix":"GEN24","eventID":1245,"label":"SmartMeterCommunicationError","sourceID":65537,"severity":2,"type":0,"viewer":1,"timestamp":1796619788},
			{"uuid":"u-internal","prefix":"GEN24","eventID":1379,"label":"AllInetIfaceDown","sourceID":65554,"severity":2,"type":0,"viewer":3,"timestamp":1796638280}
		]`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := New(Options{BaseURL: srv.URL, HTTPClient: srv.Client()})
	snap := client.ScrapeInternal(context.Background())
	if len(snap.Errors) != 0 {
		t.Fatalf("unexpected internal errors: %v", snap.Errors)
	}
	if len(snap.BMS) != 1 {
		t.Fatalf("expected 1 BMS entry, got %d", len(snap.BMS))
	}
	bms := snap.BMS[0]
	if math.Abs(*bms.StateOfHealthRatio-0.99) > 1e-6 {
		t.Errorf("SOH = %v, want 0.99", *bms.StateOfHealthRatio)
	}
	// 7,200,000,000 Ws / 3600 = 2,000,000 Wh
	if math.Abs(*bms.LifetimeChargedWh-2000000.0) > 1e-3 {
		t.Errorf("LifetimeChargedWh = %v, want 2000000", *bms.LifetimeChargedWh)
	}
	if bms.DischargePowerLimitW == nil || *bms.DischargePowerLimitW != 10225.0 {
		t.Errorf("DischargePowerLimitW = %v, want 10225", bms.DischargePowerLimitW)
	}
	if len(snap.Cache) != 1 {
		t.Fatalf("expected 1 inverter entry (smart meter ignored), got %d", len(snap.Cache))
	}
	inv := snap.Cache[0]
	if inv.AmbientTempC == nil || *inv.AmbientTempC != 45.5 {
		t.Errorf("AmbientTempC = %v, want 45.5", inv.AmbientTempC)
	}
	if math.Abs(inv.FanSpeedRatios["01"]-0.35) > 1e-6 {
		t.Errorf("Fan 01 ratio = %v, want 0.35", inv.FanSpeedRatios["01"])
	}
	if inv.BatteryDischargedWh == nil || math.Abs(*inv.BatteryDischargedWh-1800.0) > 1e-3 {
		t.Errorf("BatteryDischargedWh = %v, want 1800", inv.BatteryDischargedWh)
	}
	if inv.PowerActivePhaseW["L1"] != 125.0 || inv.PowerActivePhaseW["L2"] != 126.0 || inv.PowerActivePhaseW["L3"] != 127.0 {
		t.Errorf("unexpected inverter per-phase active power: %v", inv.PowerActivePhaseW)
	}
	if len(snap.Meters) != 1 {
		t.Fatalf("expected 1 smart meter entry, got %d", len(snap.Meters))
	}
	if snap.Meters[0].MeterLocation != "0" || snap.Meters[0].PowerActivePhaseW["L3"] != 250.0 {
		t.Errorf("unexpected internal smart meter data: %+v", snap.Meters[0])
	}
	if !snap.EventsOK || len(snap.Events) != 3 {
		t.Fatalf("expected 3 filtered events (viewer=3 and sentinel skipped), got ok=%v len=%d (%+v)", snap.EventsOK, len(snap.Events), snap.Events)
	}
	if snap.Events[0].Code != "GEN24-1245" || !snap.Events[0].IsActive() {
		t.Errorf("expected GEN24-1245 active, got %+v", snap.Events[0])
	}
	if snap.Events[1].Code != "GEN24-1240" || snap.Events[1].IsActive() {
		t.Errorf("expected GEN24-1240 inactive, got %+v", snap.Events[1])
	}
	if snap.Events[2].Code != "GEN24-1197" || snap.Events[2].Viewer != 2 {
		t.Errorf("expected viewer=2 GEN24-1197 retained, got %+v", snap.Events[2])
	}
	if !snap.ActiveEventsOK || len(snap.ActiveEvents) != 1 || snap.ActiveEvents[0].Code != "GEN24-1245" {
		t.Fatalf("expected 1 active event (GEN24-1245, viewer=3 filtered), got ok=%v len=%d (%+v)", snap.ActiveEventsOK, len(snap.ActiveEvents), snap.ActiveEvents)
	}

	// Verify HTTP 401 maps to ErrInternalAPIUnauthorized cleanly.
	unauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer unauthSrv.Close()

	unauthClient := New(Options{BaseURL: unauthSrv.URL, HTTPClient: unauthSrv.Client()})
	unauthSnap := unauthClient.ScrapeInternal(context.Background())
	if unauthSnap.AnySuccess() {
		t.Error("expected AnySuccess=false on 401")
	}
	if !errors.Is(unauthSnap.Errors["internal_readable"], ErrInternalAPIUnauthorized) {
		t.Errorf("expected ErrInternalAPIUnauthorized, got %v", unauthSnap.Errors["internal_readable"])
	}
}

func TestInternalBatteryConfigDigestAuthAndCache(t *testing.T) {
	const (
		wantUser  = "customer"
		wantPass  = "s3cr3t!"
		wantRealm = "Webinterface area"
		wantNonce = "5451636252647463"
	)

	sha256Hex := func(s string) string {
		sum := sha256.Sum256([]byte(s))
		return hex.EncodeToString(sum[:])
	}

	var configHits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/components/readable", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"Head":{"Status":{"Code":0}},"Body":{"Data":{}}}`))
	})
	mux.HandleFunc("/api/status/events", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/api/config/batteries", func(w http.ResponseWriter, r *http.Request) {
		configHits.Add(1)
		auth := r.Header.Get("Authorization")
		if auth == "" {
			w.Header().Set("X-WWW-Authenticate", `Digest algorithm="SHA256", qop="auth", realm="`+wantRealm+`", nonce="`+wantNonce+`"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// Match real Fronius GEN24 nginx: quoted algorithm="SHA256" causes 400 Bad Request.
		if strings.Contains(auth, `algorithm="SHA256"`) || !strings.Contains(auth, `algorithm=SHA256`) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		ch, err := parseDigestChallenge(auth)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// Extract nc, cnonce, response from Authorization header.
		params := map[string]string{}
		for _, part := range strings.Split(strings.TrimPrefix(auth, "Digest "), ",") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			if ok {
				params[strings.ToLower(strings.TrimSpace(k))] = strings.Trim(strings.TrimSpace(v), `"`)
			}
		}
		ha1 := sha256Hex(wantUser + ":" + wantRealm + ":" + wantPass)
		ha2 := sha256Hex(r.Method + ":" + r.URL.RequestURI())
		wantResp := sha256Hex(ha1 + ":" + wantNonce + ":" + params["nc"] + ":" + params["cnonce"] + ":auth:" + ha2)
		if ch.realm != wantRealm || ch.nonce != wantNonce || params["username"] != wantUser || params["response"] != wantResp {
			w.Header().Set("X-WWW-Authenticate", `Digest algorithm="SHA256", qop="auth", realm="`+wantRealm+`", nonce="`+wantNonce+`"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{
			"BAT_CALIBRATION": false,
			"BAT_ENABLED": true,
			"BAT_M0_SOC_MAX": 97,
			"BAT_M0_SOC_MIN": 25,
			"BAT_M0_SOC_MODE": "manual",
			"BAT_SERVICE_ON": false,
			"HYB_BACKUP_CRITICALSOC": 7,
			"HYB_BACKUP_RESERVED": 7,
			"HYB_BM_CHARGEFROMAC": false,
			"HYB_EVU_CHARGEFROMGRID": false,
			"supportSoc": 70,
			"supportSocActive": false,
			"supportSocMode": "auto"
		}`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := New(Options{
		BaseURL:        srv.URL,
		AuthUser:       wantUser,
		AuthPassword:   wantPass,
		ConfigCacheTTL: time.Minute,
		HTTPClient:     srv.Client(),
	})

	snap := client.ScrapeInternal(context.Background())
	if len(snap.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", snap.Errors)
	}
	if snap.BatteryConfig == nil {
		t.Fatal("expected BatteryConfig to be populated")
	}
	bc := snap.BatteryConfig
	if bc.SoCMaxRatio == nil || math.Abs(*bc.SoCMaxRatio-0.97) > 1e-6 {
		t.Errorf("SoCMaxRatio = %v, want 0.97", bc.SoCMaxRatio)
	}
	if bc.SoCMinRatio == nil || math.Abs(*bc.SoCMinRatio-0.25) > 1e-6 {
		t.Errorf("SoCMinRatio = %v, want 0.25", bc.SoCMinRatio)
	}
	if bc.SoCMode != "manual" {
		t.Errorf("SoCMode = %q, want manual", bc.SoCMode)
	}
	if bc.BackupReservedRatio == nil || math.Abs(*bc.BackupReservedRatio-0.07) > 1e-6 {
		t.Errorf("BackupReservedRatio = %v, want 0.07", bc.BackupReservedRatio)
	}
	if bc.BackupCriticalSoCRatio == nil || math.Abs(*bc.BackupCriticalSoCRatio-0.07) > 1e-6 {
		t.Errorf("BackupCriticalSoCRatio = %v, want 0.07", bc.BackupCriticalSoCRatio)
	}
	if bc.ChargeFromGridEnabled == nil || *bc.ChargeFromGridEnabled {
		t.Errorf("ChargeFromGridEnabled = %v, want false", bc.ChargeFromGridEnabled)
	}
	if bc.SupportSoCRatio == nil || math.Abs(*bc.SupportSoCRatio-0.70) > 1e-6 {
		t.Errorf("SupportSoCRatio = %v, want 0.70", bc.SupportSoCRatio)
	}
	// First scrape should hit /api/config/batteries twice (401 challenge + 200 digest).
	if got := configHits.Load(); got != 2 {
		t.Errorf("initial configHits = %d, want 2 (401 + 200)", got)
	}

	// Second scrape within TTL should hit cache (0 additional HTTP calls).
	snap2 := client.ScrapeInternal(context.Background())
	if snap2.BatteryConfig == nil || math.Abs(*snap2.BatteryConfig.SoCMaxRatio-0.97) > 1e-6 {
		t.Fatalf("expected cached BatteryConfig, got %+v", snap2.BatteryConfig)
	}
	if got := configHits.Load(); got != 2 {
		t.Errorf("after cached scrape configHits = %d, want 2", got)
	}

	// Wrong password should fail with ErrInternalAPIUnauthorized.
	badClient := New(Options{
		BaseURL:        srv.URL,
		AuthUser:       wantUser,
		AuthPassword:   "wrong-pw",
		ConfigCacheTTL: time.Minute,
		HTTPClient:     srv.Client(),
	})
	badSnap := badClient.ScrapeInternal(context.Background())
	if !errors.Is(badSnap.Errors["internal_battery_config"], ErrInternalAPIUnauthorized) {
		t.Errorf("expected ErrInternalAPIUnauthorized for wrong password, got %v", badSnap.Errors["internal_battery_config"])
	}
}

func TestInternalExtendedStatusPowerUnitAndCommands(t *testing.T) {
	const (
		wantUser  = "customer"
		wantPass  = "pw123"
		wantRealm = "Webinterface area"
		wantNonce = "deadbeefcafebabe"
	)

	sha256Hex := func(s string) string {
		sum := sha256.Sum256([]byte(s))
		return hex.EncodeToString(sum[:])
	}

	requireDigest := func(w http.ResponseWriter, r *http.Request) bool {
		auth := r.Header.Get("Authorization")
		if auth == "" {
			w.Header().Set("X-WWW-Authenticate", `Digest algorithm="SHA256", qop="auth", realm="`+wantRealm+`", nonce="`+wantNonce+`"`)
			w.WriteHeader(http.StatusUnauthorized)
			return false
		}
		if strings.Contains(auth, `algorithm="SHA256"`) || !strings.Contains(auth, `algorithm=SHA256`) {
			w.WriteHeader(http.StatusBadRequest)
			return false
		}
		params := map[string]string{}
		for _, part := range strings.Split(strings.TrimPrefix(auth, "Digest "), ",") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			if ok {
				params[strings.ToLower(strings.TrimSpace(k))] = strings.Trim(strings.TrimSpace(v), `"`)
			}
		}
		ha1 := sha256Hex(wantUser + ":" + wantRealm + ":" + wantPass)
		ha2 := sha256Hex(r.Method + ":" + r.URL.RequestURI())
		wantResp := sha256Hex(ha1 + ":" + wantNonce + ":" + params["nc"] + ":" + params["cnonce"] + ":auth:" + ha2)
		if params["username"] != wantUser || params["response"] != wantResp {
			w.Header().Set("X-WWW-Authenticate", `Digest algorithm="SHA256", qop="auth", realm="`+wantRealm+`", nonce="`+wantNonce+`"`)
			w.WriteHeader(http.StatusUnauthorized)
			return false
		}
		return true
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/components/readable", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"Head":{"Status":{"Code":0}},"Body":{"Data":{}}}`))
	})
	mux.HandleFunc("/api/status/events", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/api/status/devices", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[
			{"status":1,"statusMessage":"STATE_RUNNING","type":"inverter"},
			{"id":"Fronius_SmartMeter_1","status":1,"statusMessage":"STATE_RUNNING","type":"powermeter"},
			{"id":"BYD_Storage_1","status":1,"statusMessage":"STATE_3","type":"battery"}
		]`))
	})
	mux.HandleFunc("/api/status/version", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"swrevisions":{"GEN24":"1.42.9-1","KronosV3":"3.10.8-37567"}}`))
	})
	mux.HandleFunc("/api/status/network", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"eth0":{"network":{"interface_mode":"lan","status":"disconnected"}},
			"wlan0":{"network":{"interface_mode":"station","status":"connected"}}
		}`))
	})
	mux.HandleFunc("/api/status/common", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"updateRunning":false}`))
	})
	mux.HandleFunc("/api/config/batteries", func(w http.ResponseWriter, r *http.Request) {
		if !requireDigest(w, r) {
			return
		}
		_, _ = w.Write([]byte(`{"BAT_M0_SOC_MAX":97,"BAT_M0_SOC_MIN":25}`))
	})
	mux.HandleFunc("/api/config/powerunit", func(w http.ResponseWriter, r *http.Request) {
		if !requireDigest(w, r) {
			return
		}
		_, _ = w.Write([]byte(`{
			"backuppower":{"DEVICE_MODE_BACKUPMODE_TYPE_U16":1},
			"isowarning":{"ISO_MODE_WARNING_U16":0,"ISO_RESISTANCE_WARNINGTHRESHOLD_F32":100000.0},
			"mppt":{
				"PV_MODE_COMBINE_U16":0,
				"mppt1":{"PV_MODE_DYNAMICPEAK_01_U16":1,"PV_POWERACTIVE_CONNECTED_PEAK_MAX_01_U32":5915},
				"mppt2":{"PV_MODE_DYNAMICPEAK_02_U16":1,"PV_POWERACTIVE_CONNECTED_PEAK_MAX_02_U32":5005},
				"mppt3":{},
				"mppt4":{}
			}
		}`))
	})
	mux.HandleFunc("/api/commands/GetCloudConnectionStatus", func(w http.ResponseWriter, r *http.Request) {
		if !requireDigest(w, r) {
			return
		}
		_, _ = w.Write([]byte(`{"resultData":{"lastCloudTestStatus":"success","mqttConnected":true},"success":true}`))
	})
	mux.HandleFunc("/api/commands/GetNightPreservationLimit", func(w http.ResponseWriter, r *http.Request) {
		if !requireDigest(w, r) {
			return
		}
		_, _ = w.Write([]byte(`{"resultData":{"socMinValue":9.0},"success":true}`))
	})
	// Simulate 403 Forbidden for a technician-only command under customer role (must be skipped cleanly).
	mux.HandleFunc("/api/commands/StandbyState", func(w http.ResponseWriter, r *http.Request) {
		if !requireDigest(w, r) {
			return
		}
		w.WriteHeader(http.StatusForbidden)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := New(Options{
		BaseURL:        srv.URL,
		AuthUser:       wantUser,
		AuthPassword:   wantPass,
		ConfigCacheTTL: time.Minute,
		HTTPClient:     srv.Client(),
	})

	snap := client.ScrapeInternal(context.Background())
	if len(snap.Errors) != 0 {
		t.Fatalf("unexpected errors (403 on optional command should be skipped cleanly): %v", snap.Errors)
	}
	if len(snap.Devices) != 3 {
		t.Fatalf("expected 3 devices, got %d", len(snap.Devices))
	}
	if snap.FirmwareVersions["GEN24"] != "1.42.9-1" {
		t.Errorf("GEN24 firmware = %q, want 1.42.9-1", snap.FirmwareVersions["GEN24"])
	}
	if len(snap.NetworkIfs) != 2 || !snap.NetworkIfs[1].Connected || snap.NetworkIfs[1].Name != "wlan0" {
		t.Errorf("unexpected network interfaces: %+v", snap.NetworkIfs)
	}
	if snap.UpdateRunning == nil || *snap.UpdateRunning {
		t.Errorf("UpdateRunning = %v, want false", snap.UpdateRunning)
	}
	if snap.PowerUnitConfig == nil || len(snap.PowerUnitConfig.MPPTs) != 2 {
		t.Fatalf("unexpected PowerUnitConfig: %+v", snap.PowerUnitConfig)
	}
	if *snap.PowerUnitConfig.MPPTs[0].ConnectedPeakPowerW != 5915 || *snap.PowerUnitConfig.MPPTs[1].ConnectedPeakPowerW != 5005 {
		t.Errorf("unexpected MPPT peak powers: %+v", snap.PowerUnitConfig.MPPTs)
	}
	if snap.CommandStatus == nil || snap.CommandStatus.CloudMQTTConnected == nil || !*snap.CommandStatus.CloudMQTTConnected {
		t.Errorf("expected CloudMQTTConnected=true, got %+v", snap.CommandStatus)
	}
	if snap.CommandStatus.NightPreservationSoC == nil || math.Abs(*snap.CommandStatus.NightPreservationSoC-0.09) > 1e-6 {
		t.Errorf("NightPreservationSoC = %v, want 0.09", snap.CommandStatus.NightPreservationSoC)
	}
	if snap.CommandStatus.InverterStandby != nil {
		t.Errorf("expected InverterStandby=nil on 403, got %v", *snap.CommandStatus.InverterStandby)
	}
}

func TestScrapeAndInternalRequestsSerialized(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	var totalReqs atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		totalReqs.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		inFlight.Add(-1)

		switch {
		case strings.HasPrefix(r.URL.Path, "/solar_api/"):
			_, _ = w.Write([]byte(`{"Head":{"Status":{"Code":0}},"Body":{"Data":{}}}`))
		case r.URL.Path == "/components/readable":
			_, _ = w.Write([]byte(`{"Body":{"Data":{}}}`))
		case r.URL.Path == "/api/status/events", r.URL.Path == "/api/status/devices":
			_, _ = w.Write([]byte(`[]`))
		case r.URL.Path == "/api/status/version":
			_, _ = w.Write([]byte(`{"swrevisions":{"GEN24":"1.42.9-1"}}`))
		case r.URL.Path == "/api/status/network":
			_, _ = w.Write([]byte(`{"interfaces":[]}`))
		case r.URL.Path == "/api/status/common":
			_, _ = w.Write([]byte(`{"updateRunning":false}`))
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer srv.Close()

	client := New(Options{
		BaseURL:        srv.URL,
		AuthUser:       "customer",
		AuthPassword:   "secret",
		ConfigCacheTTL: time.Minute,
		HTTPClient:     srv.Client(),
	})

	_ = client.Scrape(context.Background(), ScrapeOptions{IncludeInverter3P: true})
	_ = client.ScrapeInternal(context.Background())

	if got := maxInFlight.Load(); got != 1 {
		t.Fatalf("max concurrent requests to inverter = %d, want 1", got)
	}
	if totalReqs.Load() < 10 {
		t.Fatalf("expected >= 10 serialized requests across Solar + Internal APIs, got %d", totalReqs.Load())
	}
}

func TestSolarAPICacheMetersStorageAndPermanent403Skip(t *testing.T) {
	var meterHits, storageHits, nightHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/solar_api/v1/GetActiveDeviceInfo.cgi":
			_, _ = w.Write([]byte(`{"Head":{"Status":{"Code":0}},"Body":{"Data":{"Inverter":{"1":{}},"Meter":{"0":{}},"Storage":{"0":{}}}}}`))
		case "/solar_api/v1/GetPowerFlowRealtimeData.fcgi":
			_, _ = w.Write([]byte(`{"Head":{"Status":{"Code":0}},"Body":{"Data":{"Site":{"Mode":"produce-only"}}}}`))
		case "/solar_api/v1/GetInverterRealtimeData.cgi":
			_, _ = w.Write([]byte(`{"Head":{"Status":{"Code":0}},"Body":{"Data":{"DeviceStatus":{"StatusCode":7}}}}`))
		case "/solar_api/v1/GetMeterRealtimeData.cgi":
			meterHits.Add(1)
			_, _ = w.Write([]byte(`{"Head":{"Status":{"Code":0}},"Body":{"Data":{"0":{"Meter_Location_Current":0}}}}`))
		case "/solar_api/v1/GetStorageRealtimeData.cgi":
			storageHits.Add(1)
			_, _ = w.Write([]byte(`{"Head":{"Status":{"Code":0}},"Body":{"Data":{"0":{"Controller":{"DesignedCapacity":10225}}}}}`))
		case "/api/commands/GetCloudConnectionStatus":
			_, _ = w.Write([]byte(`{"success":true,"resultData":{"mqttConnected":true}}`))
		case "/api/commands/GetNightPreservationLimit":
			nightHits.Add(1)
			w.WriteHeader(http.StatusForbidden)
		case "/api/commands/StandbyState":
			_, _ = w.Write([]byte(`{"success":true,"resultData":{"standby":false}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 1. Meter + Storage caching within ConfigCacheTTL.
	c1 := New(Options{
		BaseURL:        srv.URL,
		ConfigCacheTTL: time.Minute,
		HTTPClient:     srv.Client(),
	})
	opts := ScrapeOptions{CacheMeters: true, CacheStorage: true}
	_ = c1.Scrape(context.Background(), opts)
	_ = c1.Scrape(context.Background(), opts)
	if meterHits.Load() != 1 {
		t.Errorf("GetMeterRealtimeData hits = %d, want 1 (cached)", meterHits.Load())
	}
	if storageHits.Load() != 1 {
		t.Errorf("GetStorageRealtimeData hits = %d, want 1 (cached)", storageHits.Load())
	}

	// 2. Permanent 403 skip on optional internal command even across cache expiries.
	c2 := New(Options{
		BaseURL:        srv.URL,
		AuthUser:       "customer",
		AuthPassword:   "secret",
		ConfigCacheTTL: 5 * time.Millisecond,
		HTTPClient:     srv.Client(),
	})
	_, _ = c2.getInternalCommands(context.Background())
	time.Sleep(15 * time.Millisecond)
	_, _ = c2.getInternalCommands(context.Background())
	if nightHits.Load() != 1 {
		t.Errorf("GetNightPreservationLimit hits = %d, want 1 (permanently skipped after 403)", nightHits.Load())
	}
}
