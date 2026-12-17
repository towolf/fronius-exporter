package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds the complete exporter runtime configuration.
type Config struct {
	ListenAddr    string
	MetricsPath   string
	LogLevel      string
	LogFormat     string
	ScrapeTimeout time.Duration
	Host          string

	Modbus      ModbusConfig
	SolarAPI    SolarAPIConfig
	InternalAPI InternalAPIConfig
	Surplus     SurplusConfig
}

// SurplusConfig configures the /surplus HTTP endpoint for PV surplus load control
// (e.g. ESPHome smart plugs driving a dehumidifier).
type SurplusConfig struct {
	Path           string
	OnWatts        float64
	OffWatts       float64
	OffImportWatts float64
	OnSoCPercent   float64
	OffSoCPercent  float64
	MinOn          time.Duration
	MinOff         time.Duration
	OnDelay        time.Duration
	OffDelay       time.Duration
	MaxAge         time.Duration
}

// ModbusConfig configures the SunSpec Modbus TCP client.
type ModbusConfig struct {
	Enabled        bool
	Addr           string
	Port           int
	Timeout        time.Duration
	BaseAddress    uint16
	InverterUnitID uint8
	MeterUnitIDs   []uint8
}

// SolarAPIConfig configures the official Fronius Solar API v1 HTTP client.
type SolarAPIConfig struct {
	Enabled    bool
	BaseURL    string
	Timeout    time.Duration
	InverterID string
	Headers    http.Header
}

// InternalAPIConfig configures optional opt-in scraping of GEN24 internal endpoints
// (/components/readable, /api/status/events, and authenticated /api/config/batteries).
type InternalAPIConfig struct {
	Enabled        bool
	AuthUser       string
	AuthPassword   string
	ConfigCacheTTL time.Duration
}

// DefaultConfig returns a Config populated with sensible defaults for a Fronius Symo GEN24 Plus.
func DefaultConfig() Config {
	return Config{
		ListenAddr:    ":9184",
		MetricsPath:   "/metrics",
		LogLevel:      "info",
		LogFormat:     "text",
		ScrapeTimeout: 10 * time.Second,
		Modbus: ModbusConfig{
			Enabled:        true,
			Port:           502,
			Timeout:        5 * time.Second,
			BaseAddress:    40000,
			InverterUnitID: 1,
			MeterUnitIDs:   []uint8{200},
		},
		SolarAPI: SolarAPIConfig{
			Enabled:    true,
			Timeout:    5 * time.Second,
			InverterID: "1",
			Headers:    http.Header{},
		},
		InternalAPI: InternalAPIConfig{
			Enabled:        false,
			AuthUser:       "customer",
			ConfigCacheTTL: 30 * time.Minute,
		},
		Surplus: SurplusConfig{
			Path:           "/surplus",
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
		},
	}
}

// Parse parses configuration from environment variables (FRONIUS_*) and CLI flags.
// CLI flags take precedence over environment variables, which take precedence over defaults.
func Parse(args []string, lookupEnv func(string) (string, bool), errOut io.Writer) (Config, error) {
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	if errOut == nil {
		errOut = os.Stderr
	}

	cfg := DefaultConfig()

	fs := flag.NewFlagSet("fronius-exporter", flag.ContinueOnError)
	fs.SetOutput(errOut)

	var (
		listenAddr     = envString(lookupEnv, "FRONIUS_LISTEN_ADDR", cfg.ListenAddr)
		metricsPath    = envString(lookupEnv, "FRONIUS_METRICS_PATH", cfg.MetricsPath)
		logLevel       = envString(lookupEnv, "FRONIUS_LOG_LEVEL", cfg.LogLevel)
		logFormat      = envString(lookupEnv, "FRONIUS_LOG_FORMAT", cfg.LogFormat)
		scrapeTimeout  = envDuration(lookupEnv, "FRONIUS_SCRAPE_TIMEOUT", cfg.ScrapeTimeout)
		host           = envString(lookupEnv, "FRONIUS_HOST", cfg.Host)
		modbusEnabled  = envBool(lookupEnv, "FRONIUS_MODBUS_ENABLED", cfg.Modbus.Enabled)
		modbusAddr     = envString(lookupEnv, "FRONIUS_MODBUS_ADDR", cfg.Modbus.Addr)
		modbusPort     = envInt(lookupEnv, "FRONIUS_MODBUS_PORT", cfg.Modbus.Port)
		modbusTimeout  = envDuration(lookupEnv, "FRONIUS_MODBUS_TIMEOUT", cfg.Modbus.Timeout)
		modbusBaseAddr = envInt(lookupEnv, "FRONIUS_MODBUS_BASE_ADDRESS", int(cfg.Modbus.BaseAddress))
		inverterUnitID = envInt(lookupEnv, "FRONIUS_MODBUS_INVERTER_UNIT_ID", int(cfg.Modbus.InverterUnitID))
		meterUnitIDs   = envString(lookupEnv, "FRONIUS_MODBUS_METER_UNIT_IDS", "200")
		solarEnabled   = envBool(lookupEnv, "FRONIUS_SOLAR_API_ENABLED", cfg.SolarAPI.Enabled)
		solarURL       = envString(lookupEnv, "FRONIUS_SOLAR_API_URL", cfg.SolarAPI.BaseURL)
		solarTimeout   = envDuration(lookupEnv, "FRONIUS_SOLAR_API_TIMEOUT", cfg.SolarAPI.Timeout)
		solarInvID     = envString(lookupEnv, "FRONIUS_SOLAR_API_INVERTER_ID", cfg.SolarAPI.InverterID)
		solarHeaders   = envString(lookupEnv, "FRONIUS_SOLAR_API_HEADERS", "")
		internalAPI      = envBool(lookupEnv, "FRONIUS_INTERNAL_API_ENABLED", cfg.InternalAPI.Enabled)
		authUser         = envString(lookupEnv, "FRONIUS_AUTH_USER", cfg.InternalAPI.AuthUser)
		authPassword     = envString(lookupEnv, "FRONIUS_AUTH_PASSWORD", cfg.InternalAPI.AuthPassword)
		configCacheTTL   = envDuration(lookupEnv, "FRONIUS_INTERNAL_API_CONFIG_CACHE_TTL", cfg.InternalAPI.ConfigCacheTTL)
		surplusPath      = envString(lookupEnv, "FRONIUS_SURPLUS_PATH", cfg.Surplus.Path)
		surplusOnW       = envFloat(lookupEnv, "FRONIUS_SURPLUS_ON_WATTS", cfg.Surplus.OnWatts)
		surplusOffW      = envFloat(lookupEnv, "FRONIUS_SURPLUS_OFF_WATTS", cfg.Surplus.OffWatts)
		surplusOffImpW   = envFloat(lookupEnv, "FRONIUS_SURPLUS_OFF_IMPORT_WATTS", cfg.Surplus.OffImportWatts)
		surplusOnSoC     = envFloat(lookupEnv, "FRONIUS_SURPLUS_ON_SOC", cfg.Surplus.OnSoCPercent)
		surplusOffSoC    = envFloat(lookupEnv, "FRONIUS_SURPLUS_OFF_SOC", cfg.Surplus.OffSoCPercent)
		surplusMinOn     = envDuration(lookupEnv, "FRONIUS_SURPLUS_MIN_ON", cfg.Surplus.MinOn)
		surplusMinOff    = envDuration(lookupEnv, "FRONIUS_SURPLUS_MIN_OFF", cfg.Surplus.MinOff)
		surplusOnDelay   = envDuration(lookupEnv, "FRONIUS_SURPLUS_ON_DELAY", cfg.Surplus.OnDelay)
		surplusOffDelay  = envDuration(lookupEnv, "FRONIUS_SURPLUS_OFF_DELAY", cfg.Surplus.OffDelay)
		surplusMaxAge    = envDuration(lookupEnv, "FRONIUS_SURPLUS_MAX_AGE", cfg.Surplus.MaxAge)
	)

	fs.StringVar(&listenAddr, "listen-addr", listenAddr, "Address to listen on for HTTP scrapes (env: FRONIUS_LISTEN_ADDR)")
	fs.StringVar(&metricsPath, "metrics-path", metricsPath, "HTTP path under which to expose metrics (env: FRONIUS_METRICS_PATH)")
	fs.StringVar(&logLevel, "log.level", logLevel, "Log level: debug, info, warn, error (env: FRONIUS_LOG_LEVEL)")
	fs.StringVar(&logFormat, "log.format", logFormat, "Log format: text, json (env: FRONIUS_LOG_FORMAT)")
	fs.DurationVar(&scrapeTimeout, "scrape.timeout", scrapeTimeout, "Overall timeout per Prometheus scrape (env: FRONIUS_SCRAPE_TIMEOUT)")
	fs.StringVar(&host, "host", host, "Fronius inverter hostname or IP; sets default Modbus TCP & Solar API targets (env: FRONIUS_HOST)")

	fs.BoolVar(&modbusEnabled, "modbus.enabled", modbusEnabled, "Enable Modbus TCP (SunSpec) collection (env: FRONIUS_MODBUS_ENABLED)")
	fs.StringVar(&modbusAddr, "modbus.addr", modbusAddr, "Explicit Modbus TCP host:port; overrides --host:--modbus.port (env: FRONIUS_MODBUS_ADDR)")
	fs.IntVar(&modbusPort, "modbus.port", modbusPort, "Modbus TCP port used with --host (env: FRONIUS_MODBUS_PORT)")
	fs.DurationVar(&modbusTimeout, "modbus.timeout", modbusTimeout, "Per-request Modbus TCP timeout (env: FRONIUS_MODBUS_TIMEOUT)")
	fs.IntVar(&modbusBaseAddr, "modbus.base-address", modbusBaseAddr, "SunSpec 0-based holding register base address (env: FRONIUS_MODBUS_BASE_ADDRESS)")
	fs.IntVar(&inverterUnitID, "modbus.inverter-unit-id", inverterUnitID, "Modbus unit ID for the inverter (env: FRONIUS_MODBUS_INVERTER_UNIT_ID)")
	fs.StringVar(&meterUnitIDs, "modbus.meter-unit-ids", meterUnitIDs, "Comma-separated Modbus unit IDs for Fronius Smart Meters; empty disables meter polling (env: FRONIUS_MODBUS_METER_UNIT_IDS)")

	fs.BoolVar(&solarEnabled, "solar-api.enabled", solarEnabled, "Enable Fronius Solar API v1 HTTP collection (env: FRONIUS_SOLAR_API_ENABLED)")
	fs.StringVar(&solarURL, "solar-api.url", solarURL, "Explicit Solar API base URL (e.g. http://192.168.1.50); overrides --host (env: FRONIUS_SOLAR_API_URL)")
	fs.DurationVar(&solarTimeout, "solar-api.timeout", solarTimeout, "HTTP timeout for Solar API requests (env: FRONIUS_SOLAR_API_TIMEOUT)")
	fs.StringVar(&solarInvID, "solar-api.inverter-id", solarInvID, "Fallback inverter DeviceId for Solar API device queries (env: FRONIUS_SOLAR_API_INVERTER_ID)")
	fs.StringVar(&solarHeaders, "solar-api.headers", solarHeaders, "Optional comma-separated HTTP headers as Key=Value (env: FRONIUS_SOLAR_API_HEADERS)")

	fs.BoolVar(&internalAPI, "internal-api.enabled", internalAPI, "Opt-in: also query undocumented GEN24 /components/readable and /api/status/events endpoints (env: FRONIUS_INTERNAL_API_ENABLED)")
	fs.StringVar(&authUser, "internal-api.auth-user", authUser, "GEN24 WebUI Digest auth username for authenticated config endpoints such as /api/config/batteries (env: FRONIUS_AUTH_USER)")
	fs.StringVar(&authPassword, "internal-api.auth-password", authPassword, "GEN24 WebUI Digest auth password; when set with --internal-api.enabled, scrapes /api/config/batteries (env: FRONIUS_AUTH_PASSWORD)")
	fs.DurationVar(&configCacheTTL, "internal-api.config-cache-ttl", configCacheTTL, "Cache TTL for authenticated GEN24 config endpoints like /api/config/batteries (env: FRONIUS_INTERNAL_API_CONFIG_CACHE_TTL)")

	fs.StringVar(&surplusPath, "surplus.path", surplusPath, "HTTP path for the PV surplus status JSON endpoint; empty disables endpoint (env: FRONIUS_SURPLUS_PATH)")
	fs.Float64Var(&surplusOnW, "surplus.on-watts", surplusOnW, "Minimum PV surplus power in Watts to turn surplus ON (env: FRONIUS_SURPLUS_ON_WATTS)")
	fs.Float64Var(&surplusOffW, "surplus.off-watts", surplusOffW, "Net PV surplus power in Watts below which surplus turns OFF (negative allows small deficit/hysteresis) (env: FRONIUS_SURPLUS_OFF_WATTS)")
	fs.Float64Var(&surplusOffImpW, "surplus.off-import-watts", surplusOffImpW, "Grid import power in Watts above which surplus turns OFF (env: FRONIUS_SURPLUS_OFF_IMPORT_WATTS)")
	fs.Float64Var(&surplusOnSoC, "surplus.on-soc", surplusOnSoC, "Minimum battery SoC (%) to treat battery-charging PV excess as surplus; >100 requires grid export only (env: FRONIUS_SURPLUS_ON_SOC)")
	fs.Float64Var(&surplusOffSoC, "surplus.off-soc", surplusOffSoC, "Battery SoC (%) below which surplus turns OFF when not exporting to grid (env: FRONIUS_SURPLUS_OFF_SOC)")
	fs.DurationVar(&surplusMinOn, "surplus.min-on", surplusMinOn, "Minimum duration surplus stays ON once activated (compressor protection) (env: FRONIUS_SURPLUS_MIN_ON)")
	fs.DurationVar(&surplusMinOff, "surplus.min-off", surplusMinOff, "Minimum duration surplus stays OFF once deactivated (env: FRONIUS_SURPLUS_MIN_OFF)")
	fs.DurationVar(&surplusOnDelay, "surplus.on-delay", surplusOnDelay, "Minimum continuous duration surplus must persist before turning ON (env: FRONIUS_SURPLUS_ON_DELAY)")
	fs.DurationVar(&surplusOffDelay, "surplus.off-delay", surplusOffDelay, "Minimum continuous duration deficit/import must persist before turning OFF (env: FRONIUS_SURPLUS_OFF_DELAY)")
	fs.DurationVar(&surplusMaxAge, "surplus.max-age", surplusMaxAge, "Maximum age of cached scrape data before /surplus triggers a fallback scrape (env: FRONIUS_SURPLUS_MAX_AGE)")

	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}

	if modbusPort < 1 || modbusPort > 65535 {
		return Config{}, fmt.Errorf("invalid --modbus.port %d: must be between 1 and 65535", modbusPort)
	}
	if modbusBaseAddr < 0 || modbusBaseAddr > 65535 {
		return Config{}, fmt.Errorf("invalid --modbus.base-address %d: must be between 0 and 65535", modbusBaseAddr)
	}
	if inverterUnitID < 1 || inverterUnitID > 247 {
		return Config{}, fmt.Errorf("invalid --modbus.inverter-unit-id %d: must be between 1 and 247", inverterUnitID)
	}

	parsedMeterIDs, err := parseUnitIDList(meterUnitIDs)
	if err != nil {
		return Config{}, fmt.Errorf("invalid --modbus.meter-unit-ids: %w", err)
	}

	parsedHeaders, err := parseHeaders(solarHeaders)
	if err != nil {
		return Config{}, fmt.Errorf("invalid --solar-api.headers: %w", err)
	}

	host = strings.TrimSpace(host)
	modbusAddr = strings.TrimSpace(modbusAddr)
	solarURL = strings.TrimRight(strings.TrimSpace(solarURL), "/")

	if modbusAddr == "" && host != "" {
		modbusAddr = net.JoinHostPort(stripSchemeAndPort(host), strconv.Itoa(modbusPort))
	}
	if solarURL == "" && host != "" {
		if strings.HasPrefix(host, "http://") || strings.HasPrefix(host, "https://") {
			solarURL = strings.TrimRight(host, "/")
		} else {
			solarURL = "http://" + host
		}
	}

	cfg = Config{
		ListenAddr:    listenAddr,
		MetricsPath:   metricsPath,
		LogLevel:      strings.ToLower(strings.TrimSpace(logLevel)),
		LogFormat:     strings.ToLower(strings.TrimSpace(logFormat)),
		ScrapeTimeout: scrapeTimeout,
		Host:          host,
		Modbus: ModbusConfig{
			Enabled:        modbusEnabled,
			Addr:           modbusAddr,
			Port:           modbusPort,
			Timeout:        modbusTimeout,
			BaseAddress:    uint16(modbusBaseAddr),
			InverterUnitID: uint8(inverterUnitID),
			MeterUnitIDs:   parsedMeterIDs,
		},
		SolarAPI: SolarAPIConfig{
			Enabled:    solarEnabled,
			BaseURL:    solarURL,
			Timeout:    solarTimeout,
			InverterID: solarInvID,
			Headers:    parsedHeaders,
		},
		InternalAPI: InternalAPIConfig{
			Enabled:        internalAPI,
			AuthUser:       strings.TrimSpace(authUser),
			AuthPassword:   authPassword,
			ConfigCacheTTL: configCacheTTL,
		},
		Surplus: SurplusConfig{
			Path:           strings.TrimSpace(surplusPath),
			OnWatts:        surplusOnW,
			OffWatts:       surplusOffW,
			OffImportWatts: surplusOffImpW,
			OnSoCPercent:   surplusOnSoC,
			OffSoCPercent:  surplusOffSoC,
			MinOn:          surplusMinOn,
			MinOff:         surplusMinOff,
			OnDelay:        surplusOnDelay,
			OffDelay:       surplusOffDelay,
			MaxAge:         surplusMaxAge,
		},
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks that the configuration is coherent and runnable.
func (c Config) Validate() error {
	if !c.Modbus.Enabled && !c.SolarAPI.Enabled && !c.InternalAPI.Enabled {
		return errors.New("at least one data source (--modbus.enabled, --solar-api.enabled, or --internal-api.enabled) must be enabled")
	}
	if c.ScrapeTimeout <= 0 {
		return errors.New("--scrape.timeout must be positive")
	}
	if c.Modbus.Enabled {
		if c.Modbus.Addr == "" {
			return errors.New("modbus is enabled but neither --host nor --modbus.addr was provided")
		}
		if _, _, err := net.SplitHostPort(c.Modbus.Addr); err != nil {
			return fmt.Errorf("invalid --modbus.addr %q: %w", c.Modbus.Addr, err)
		}
		if c.Modbus.Timeout <= 0 {
			return errors.New("--modbus.timeout must be positive")
		}
	}
	if c.SolarAPI.Enabled || c.InternalAPI.Enabled {
		if c.SolarAPI.BaseURL == "" {
			return errors.New("solar-api/internal-api is enabled but neither --host nor --solar-api.url was provided")
		}
		u, err := url.Parse(c.SolarAPI.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("invalid --solar-api.url %q: must be an http(s) URL", c.SolarAPI.BaseURL)
		}
		if c.SolarAPI.Timeout <= 0 {
			return errors.New("--solar-api.timeout must be positive")
		}
		if c.InternalAPI.ConfigCacheTTL < 0 {
			return errors.New("--internal-api.config-cache-ttl must not be negative")
		}
		if c.InternalAPI.AuthPassword != "" && c.InternalAPI.AuthUser == "" {
			return errors.New("--internal-api.auth-user must not be empty when --internal-api.auth-password is set")
		}
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("invalid --log.level %q: must be debug, info, warn, or error", c.LogLevel)
	}
	switch c.LogFormat {
	case "text", "json":
	default:
		return fmt.Errorf("invalid --log.format %q: must be text or json", c.LogFormat)
	}
	if c.Surplus.Path != "" {
		if !strings.HasPrefix(c.Surplus.Path, "/") {
			return fmt.Errorf("invalid --surplus.path %q: must start with '/'", c.Surplus.Path)
		}
		if c.Surplus.Path == c.MetricsPath || c.Surplus.Path == "/healthz" || c.Surplus.Path == "/" {
			return fmt.Errorf("invalid --surplus.path %q: conflicts with reserved exporter path", c.Surplus.Path)
		}
		if c.Surplus.OnWatts < 0 {
			return errors.New("--surplus.on-watts must not be negative")
		}
		if c.Surplus.OffWatts > c.Surplus.OnWatts {
			return errors.New("--surplus.off-watts must not exceed --surplus.on-watts")
		}
		if c.Surplus.OffImportWatts < 0 {
			return errors.New("--surplus.off-import-watts must not be negative")
		}
		if c.Surplus.OnSoCPercent < 0 {
			return errors.New("--surplus.on-soc must not be negative")
		}
		if c.Surplus.OffSoCPercent < 0 || c.Surplus.OffSoCPercent > 100 {
			return errors.New("--surplus.off-soc must be between 0 and 100")
		}
		if c.Surplus.OnSoCPercent <= 100 && c.Surplus.OffSoCPercent > c.Surplus.OnSoCPercent {
			return errors.New("--surplus.off-soc must not exceed --surplus.on-soc")
		}
		if c.Surplus.MinOn < 0 {
			return errors.New("--surplus.min-on must not be negative")
		}
		if c.Surplus.MinOff < 0 {
			return errors.New("--surplus.min-off must not be negative")
		}
		if c.Surplus.OnDelay < 0 {
			return errors.New("--surplus.on-delay must not be negative")
		}
		if c.Surplus.OffDelay < 0 {
			return errors.New("--surplus.off-delay must not be negative")
		}
		if c.Surplus.MaxAge <= 0 {
			return errors.New("--surplus.max-age must be positive")
		}
	}
	return nil
}

func stripSchemeAndPort(raw string) string {
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	if h, _, err := net.SplitHostPort(raw); err == nil {
		return h
	}
	return strings.Trim(raw, "[]")
}

func parseUnitIDList(raw string) ([]uint8, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	seen := make(map[uint8]bool, len(parts))
	out := make([]uint8, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 247 {
			return nil, fmt.Errorf("unit ID %q must be an integer between 1 and 247", p)
		}
		id := uint8(n)
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

func parseHeaders(raw string) (http.Header, error) {
	h := http.Header{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return h, nil
	}
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		k, v, ok := strings.Cut(item, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("header %q must be formatted as Key=Value", item)
		}
		h.Add(strings.TrimSpace(k), strings.TrimSpace(v))
	}
	return h, nil
}

func envString(lookup func(string) (string, bool), key, def string) string {
	if v, ok := lookup(key); ok {
		return v
	}
	return def
}

func envBool(lookup func(string) (string, bool), key string, def bool) bool {
	if v, ok := lookup(key); ok && v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

func envInt(lookup func(string) (string, bool), key string, def int) int {
	if v, ok := lookup(key); ok && v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envFloat(lookup func(string) (string, bool), key string, def float64) float64 {
	if v, ok := lookup(key); ok && v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

func envDuration(lookup func(string) (string, bool), key string, def time.Duration) time.Duration {
	if v, ok := lookup(key); ok && v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
