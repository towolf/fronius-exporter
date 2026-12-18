package config

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// Setting describes one resolved exporter setting and whether it differs from DefaultConfig().
type Setting struct {
	Name    string
	Value   string
	Default string
	Custom  bool
}

// Settings returns all resolved configuration settings in flag order, comparing each
// against DefaultConfig(). Sensitive values (passwords, header values) are redacted.
func (c Config) Settings() []Setting {
	def := DefaultConfig()

	var out []Setting
	add := func(name, val, defVal string) {
		out = append(out, Setting{
			Name:    name,
			Value:   val,
			Default: defVal,
			Custom:  val != defVal,
		})
	}
	fmtStr := func(s string) string {
		if s == "" {
			return `""`
		}
		return s
	}
	fmtFloat := func(f float64) string {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	fmtUnitIDs := func(ids []uint8) string {
		if len(ids) == 0 {
			return "(disabled)"
		}
		parts := make([]string, len(ids))
		for i, id := range ids {
			parts[i] = strconv.Itoa(int(id))
		}
		return strings.Join(parts, ",")
	}
	fmtSecret := func(s string) string {
		if s == "" {
			return "(empty)"
		}
		return "(set)"
	}
	fmtHeaders := func(h http.Header) string {
		if len(h) == 0 {
			return "(none)"
		}
		keys := make([]string, 0, len(h))
		for k := range h {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return strings.Join(keys, ",") + " (values redacted)"
	}

	// Core
	add("listen-addr", fmtStr(c.ListenAddr), fmtStr(def.ListenAddr))
	add("metrics-path", fmtStr(c.MetricsPath), fmtStr(def.MetricsPath))
	add("log.level", fmtStr(c.LogLevel), fmtStr(def.LogLevel))
	add("log.format", fmtStr(c.LogFormat), fmtStr(def.LogFormat))
	add("scrape.timeout", c.ScrapeTimeout.String(), def.ScrapeTimeout.String())
	add("host", fmtStr(c.Host), fmtStr(def.Host))

	// Modbus
	add("modbus.enabled", strconv.FormatBool(c.Modbus.Enabled), strconv.FormatBool(def.Modbus.Enabled))
	add("modbus.addr", fmtStr(c.Modbus.Addr), fmtStr(def.Modbus.Addr))
	add("modbus.port", strconv.Itoa(c.Modbus.Port), strconv.Itoa(def.Modbus.Port))
	add("modbus.timeout", c.Modbus.Timeout.String(), def.Modbus.Timeout.String())
	add("modbus.base-address", strconv.Itoa(int(c.Modbus.BaseAddress)), strconv.Itoa(int(def.Modbus.BaseAddress)))
	add("modbus.inverter-unit-id", strconv.Itoa(int(c.Modbus.InverterUnitID)), strconv.Itoa(int(def.Modbus.InverterUnitID)))
	add("modbus.meter-unit-ids", fmtUnitIDs(c.Modbus.MeterUnitIDs), fmtUnitIDs(def.Modbus.MeterUnitIDs))

	// Solar API
	add("solar-api.enabled", strconv.FormatBool(c.SolarAPI.Enabled), strconv.FormatBool(def.SolarAPI.Enabled))
	add("solar-api.url", fmtStr(c.SolarAPI.BaseURL), fmtStr(def.SolarAPI.BaseURL))
	add("solar-api.timeout", c.SolarAPI.Timeout.String(), def.SolarAPI.Timeout.String())
	add("solar-api.inverter-id", fmtStr(c.SolarAPI.InverterID), fmtStr(def.SolarAPI.InverterID))
	add("solar-api.headers", fmtHeaders(c.SolarAPI.Headers), fmtHeaders(def.SolarAPI.Headers))

	// Internal API
	add("internal-api.enabled", strconv.FormatBool(c.InternalAPI.Enabled), strconv.FormatBool(def.InternalAPI.Enabled))
	add("internal-api.auth-user", fmtStr(c.InternalAPI.AuthUser), fmtStr(def.InternalAPI.AuthUser))
	add("internal-api.auth-password", fmtSecret(c.InternalAPI.AuthPassword), fmtSecret(def.InternalAPI.AuthPassword))
	add("internal-api.config-cache-ttl", c.InternalAPI.ConfigCacheTTL.String(), def.InternalAPI.ConfigCacheTTL.String())

	// Surplus
	add("surplus.path", fmtStr(c.Surplus.Path), fmtStr(def.Surplus.Path))
	add("surplus.on-watts", fmtFloat(c.Surplus.OnWatts), fmtFloat(def.Surplus.OnWatts))
	add("surplus.off-watts", fmtFloat(c.Surplus.OffWatts), fmtFloat(def.Surplus.OffWatts))
	add("surplus.off-import-watts", fmtFloat(c.Surplus.OffImportWatts), fmtFloat(def.Surplus.OffImportWatts))
	add("surplus.on-soc", fmtFloat(c.Surplus.OnSoCPercent), fmtFloat(def.Surplus.OnSoCPercent))
	add("surplus.off-soc", fmtFloat(c.Surplus.OffSoCPercent), fmtFloat(def.Surplus.OffSoCPercent))
	add("surplus.min-on", c.Surplus.MinOn.String(), def.Surplus.MinOn.String())
	add("surplus.min-off", c.Surplus.MinOff.String(), def.Surplus.MinOff.String())
	add("surplus.on-delay", c.Surplus.OnDelay.String(), def.Surplus.OnDelay.String())
	add("surplus.off-delay", c.Surplus.OffDelay.String(), def.Surplus.OffDelay.String())
	add("surplus.max-age", c.Surplus.MaxAge.String(), def.Surplus.MaxAge.String())

	return out
}

// FormatSettings renders all resolved settings as an aligned human-readable summary,
// marking values that differ from DefaultConfig() with '*' and showing their default.
func (c Config) FormatSettings() string {
	settings := c.Settings()
	maxName := 0
	for _, s := range settings {
		if len(s.Name) > maxName {
			maxName = len(s.Name)
		}
	}

	var b strings.Builder
	b.WriteString("Configuration (* = differs from default):\n")
	for _, s := range settings {
		marker := " "
		if s.Custom {
			marker = "*"
		}
		fmt.Fprintf(&b, "  %s %-*s = %s", marker, maxName, s.Name, s.Value)
		if s.Custom {
			fmt.Fprintf(&b, "  (default: %s)", s.Default)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
