package config

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func mapLookup(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
}

func TestParseHostDerivesBothTargets(t *testing.T) {
	cfg, err := Parse([]string{"--host", "192.168.178.42"}, mapLookup(nil), &bytes.Buffer{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Modbus.Addr != "192.168.178.42:502" {
		t.Errorf("modbus addr = %q, want 192.168.178.42:502", cfg.Modbus.Addr)
	}
	if cfg.SolarAPI.BaseURL != "http://192.168.178.42" {
		t.Errorf("solar api url = %q, want http://192.168.178.42", cfg.SolarAPI.BaseURL)
	}
	if len(cfg.Modbus.MeterUnitIDs) != 1 || cfg.Modbus.MeterUnitIDs[0] != 200 {
		t.Errorf("meter unit IDs = %v, want [200]", cfg.Modbus.MeterUnitIDs)
	}
}

func TestParseEnvAndCLIOverride(t *testing.T) {
	env := map[string]string{
		"FRONIUS_HOST":                 "10.0.0.10",
		"FRONIUS_MODBUS_PORT":          "1502",
		"FRONIUS_MODBUS_METER_UNIT_IDS": "",
		"FRONIUS_LOG_LEVEL":            "debug",
		"FRONIUS_SCRAPE_TIMEOUT":       "15s",
		"FRONIUS_INTERNAL_API_ENABLED":          "true",
		"FRONIUS_AUTH_USER":                     "technician",
		"FRONIUS_AUTH_PASSWORD":                 "secret-pw",
		"FRONIUS_INTERNAL_API_CONFIG_CACHE_TTL": "2m",
		"FRONIUS_SOLAR_API_HEADERS":             "X-Custom=foo, Authorization=Basic abc",
		"FRONIUS_SURPLUS_PATH":                  "/api/surplus",
		"FRONIUS_SURPLUS_ON_WATTS":              "500",
		"FRONIUS_SURPLUS_OFF_WATTS":             "-150",
		"FRONIUS_SURPLUS_OFF_IMPORT_WATTS":      "120",
		"FRONIUS_SURPLUS_ON_SOC":                "95",
		"FRONIUS_SURPLUS_OFF_SOC":               "85",
		"FRONIUS_SURPLUS_MIN_ON":                "15m",
		"FRONIUS_SURPLUS_MIN_OFF":               "3m",
		"FRONIUS_SURPLUS_ON_DELAY":              "4m",
		"FRONIUS_SURPLUS_OFF_DELAY":             "45s",
		"FRONIUS_SURPLUS_MAX_AGE":               "45s",
	}
	cfg, err := Parse([]string{"--log.level", "warn"}, mapLookup(env), &bytes.Buffer{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Modbus.Addr != "10.0.0.10:1502" {
		t.Errorf("modbus addr = %q, want 10.0.0.10:1502", cfg.Modbus.Addr)
	}
	if len(cfg.Modbus.MeterUnitIDs) != 0 {
		t.Errorf("expected empty meter unit IDs when env var is empty, got %v", cfg.Modbus.MeterUnitIDs)
	}
	if cfg.LogLevel != "warn" {
		t.Errorf("CLI flag should override env: log level = %q, want warn", cfg.LogLevel)
	}
	if cfg.ScrapeTimeout != 15*time.Second {
		t.Errorf("scrape timeout = %v, want 15s", cfg.ScrapeTimeout)
	}
	if !cfg.InternalAPI.Enabled {
		t.Error("expected InternalAPI.Enabled = true")
	}
	if cfg.InternalAPI.AuthUser != "technician" {
		t.Errorf("AuthUser = %q, want technician", cfg.InternalAPI.AuthUser)
	}
	if cfg.InternalAPI.AuthPassword != "secret-pw" {
		t.Errorf("AuthPassword = %q, want secret-pw", cfg.InternalAPI.AuthPassword)
	}
	if cfg.InternalAPI.ConfigCacheTTL != 2*time.Minute {
		t.Errorf("ConfigCacheTTL = %v, want 2m", cfg.InternalAPI.ConfigCacheTTL)
	}
	if got := cfg.SolarAPI.Headers.Get("X-Custom"); got != "foo" {
		t.Errorf("header X-Custom = %q, want foo", got)
	}
	if got := cfg.SolarAPI.Headers.Get("Authorization"); got != "Basic abc" {
		t.Errorf("header Authorization = %q, want Basic abc", got)
	}
	if cfg.Surplus.Path != "/api/surplus" {
		t.Errorf("Surplus.Path = %q, want /api/surplus", cfg.Surplus.Path)
	}
	if cfg.Surplus.OnWatts != 500 || cfg.Surplus.OffWatts != -150 || cfg.Surplus.OffImportWatts != 120 {
		t.Errorf("Surplus watts = (%v, %v, %v), want (500, -150, 120)", cfg.Surplus.OnWatts, cfg.Surplus.OffWatts, cfg.Surplus.OffImportWatts)
	}
	if cfg.Surplus.OnSoCPercent != 95 || cfg.Surplus.OffSoCPercent != 85 {
		t.Errorf("Surplus SoC = (%v, %v), want (95, 85)", cfg.Surplus.OnSoCPercent, cfg.Surplus.OffSoCPercent)
	}
	if cfg.Surplus.MinOn != 15*time.Minute || cfg.Surplus.MinOff != 3*time.Minute || cfg.Surplus.MaxAge != 45*time.Second {
		t.Errorf("Surplus durations = (%v, %v, %v), want (15m, 3m, 45s)", cfg.Surplus.MinOn, cfg.Surplus.MinOff, cfg.Surplus.MaxAge)
	}
	if cfg.Surplus.OnDelay != 4*time.Minute || cfg.Surplus.OffDelay != 45*time.Second {
		t.Errorf("Surplus delays = (%v, %v), want (4m, 45s)", cfg.Surplus.OnDelay, cfg.Surplus.OffDelay)
	}
}

func TestParseValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{
			name: "missing host",
			args: nil,
		},
		{
			name: "all sources disabled",
			args: []string{"--host", "192.168.1.5", "--modbus.enabled=false", "--solar-api.enabled=false"},
		},
		{
			name: "invalid unit id",
			args: []string{"--host", "192.168.1.5", "--modbus.inverter-unit-id", "300"},
		},
		{
			name: "invalid meter unit id",
			args: []string{"--host", "192.168.1.5", "--modbus.meter-unit-ids", "200,999"},
		},
		{
			name: "invalid log level",
			args: []string{"--host", "192.168.1.5", "--log.level", "trace"},
		},
		{
			name: "surplus path missing slash",
			args: []string{"--host", "192.168.1.5", "--surplus.path", "surplus"},
		},
		{
			name: "surplus path conflicts with metrics",
			args: []string{"--host", "192.168.1.5", "--surplus.path", "/metrics"},
		},
		{
			name: "surplus off watts exceeds on watts",
			args: []string{"--host", "192.168.1.5", "--surplus.on-watts", "300", "--surplus.off-watts", "400"},
		},
		{
			name: "surplus off soc exceeds on soc",
			args: []string{"--host", "192.168.1.5", "--surplus.on-soc", "80", "--surplus.off-soc", "90"},
		},
		{
			name: "surplus negative on-delay",
			args: []string{"--host", "192.168.1.5", "--surplus.on-delay", "-10s"},
		},
		{
			name: "surplus negative off-delay",
			args: []string{"--host", "192.168.1.5", "--surplus.off-delay", "-5s"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(tc.args, mapLookup(nil), &bytes.Buffer{}); err == nil {
				t.Fatalf("expected error for case %q, got nil", tc.name)
			}
		})
	}
}

func TestSettingsDiffAndRedaction(t *testing.T) {
	env := map[string]string{
		"FRONIUS_HOST":                 "192.168.188.66",
		"FRONIUS_INTERNAL_API_ENABLED": "true",
		"FRONIUS_AUTH_PASSWORD":        "super-secret-password",
		"FRONIUS_SOLAR_API_HEADERS":    "Authorization=Bearer secret-token",
		"FRONIUS_SURPLUS_ON_WATTS":     "300",
		"FRONIUS_SURPLUS_OFF_WATTS":    "0",
		"FRONIUS_SURPLUS_ON_SOC":       "0",
		"FRONIUS_SURPLUS_OFF_SOC":      "0",
	}
	cfg, err := Parse(nil, mapLookup(env), &bytes.Buffer{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	byName := make(map[string]Setting)
	for _, s := range cfg.Settings() {
		byName[s.Name] = s
	}

	if s := byName["surplus.on-watts"]; !s.Custom || s.Value != "300" || s.Default != "400" {
		t.Errorf("surplus.on-watts = %+v, want Custom=true Value=300 Default=400", s)
	}
	if s := byName["surplus.min-on"]; s.Custom || s.Value != "10m0s" {
		t.Errorf("surplus.min-on = %+v, want Custom=false Value=10m0s", s)
	}
	if s := byName["internal-api.auth-password"]; !s.Custom || s.Value != "(set)" {
		t.Errorf("internal-api.auth-password = %+v, want Custom=true Value=(set)", s)
	}

	formatted := cfg.FormatSettings()
	if strings.Contains(formatted, "super-secret-password") || strings.Contains(formatted, "secret-token") {
		t.Fatalf("FormatSettings leaked secrets:\n%s", formatted)
	}
	if !strings.Contains(formatted, "* surplus.on-watts") || !strings.Contains(formatted, "(default: 400)") {
		t.Errorf("expected custom marker and default for surplus.on-watts in:\n%s", formatted)
	}
	if strings.Contains(formatted, "* surplus.min-on") {
		t.Errorf("did not expect custom marker for default surplus.min-on in:\n%s", formatted)
	}
}
