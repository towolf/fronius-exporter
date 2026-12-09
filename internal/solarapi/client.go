package solarapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	pathActiveDeviceInfo = "/solar_api/v1/GetActiveDeviceInfo.cgi?DeviceClass=System"
	pathPowerFlow        = "/solar_api/v1/GetPowerFlowRealtimeData.fcgi"
	pathStorageRealtime  = "/solar_api/v1/GetStorageRealtimeData.cgi?Scope=System"
	pathMeterRealtime    = "/solar_api/v1/GetMeterRealtimeData.cgi?Scope=System"
	pathOhmPilotRealtime = "/solar_api/v1/GetOhmPilotRealtimeData.cgi?Scope=System"
	pathInverterRealtime = "/solar_api/v1/GetInverterRealtimeData.cgi"

	defaultConfigCacheTTL = 30 * time.Minute
	maxResponseBytes      = 4 << 20 // 4 MiB safety cap
)

// Options configures a Fronius Solar API v1 HTTP client.
type Options struct {
	BaseURL            string
	Timeout            time.Duration
	FallbackInverterID string
	Headers            http.Header
	AuthUser           string
	AuthPassword       string
	ConfigCacheTTL     time.Duration
	HTTPClient         *http.Client
	Logger             *slog.Logger
}

// Client queries official Fronius Solar API v1 endpoints (and optionally GEN24 internal endpoints).
type Client struct {
	baseURL        string
	fallbackID     string
	headers        http.Header
	httpClient     *http.Client
	logger         *slog.Logger
	digest         *digestAuth
	configCacheTTL time.Duration

	devInfoOnce sync.Once
	devCache    ttlCache[*ActiveDeviceInfo]
	meterCache  ttlCache[map[string]MeterDevice]
	storCache   ttlCache[map[string]StorageDevice]

	batCfgCache    ttlCache[*InternalBatteryConfig]
	statusCache    ttlCache[*internalCachedStatus]
	powerUnitCache ttlCache[*InternalPowerUnitConfig]
	cmdCache       ttlCache[*InternalCommandStatus]

	skipMu           sync.Mutex
	skippedEndpoints map[string]bool
}

// New creates a new Solar API v1 HTTP client.
func New(opts Options) *Client {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 5 * time.Second
	}
	if opts.FallbackInverterID == "" {
		opts.FallbackInverterID = "1"
	}
	hc := opts.HTTPClient
	if hc == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.MaxConnsPerHost = 1
		tr.MaxIdleConnsPerHost = 1
		hc = &http.Client{
			Timeout:   opts.Timeout,
			Transport: tr,
		}
	}
	hdrs := http.Header{}
	for k, vals := range opts.Headers {
		for _, v := range vals {
			hdrs.Add(k, v)
		}
	}
	var da *digestAuth
	if opts.AuthPassword != "" {
		user := strings.TrimSpace(opts.AuthUser)
		if user == "" {
			user = "customer"
		}
		da = newDigestAuth(user, opts.AuthPassword)
	}
	cfgTTL := opts.ConfigCacheTTL
	if cfgTTL <= 0 {
		cfgTTL = defaultConfigCacheTTL
	}
	return &Client{
		baseURL:        strings.TrimRight(opts.BaseURL, "/"),
		fallbackID:     opts.FallbackInverterID,
		headers:        hdrs,
		httpClient:     hc,
		logger:         opts.Logger,
		digest:         da,
		configCacheTTL: cfgTTL,
	}
}

// Scrape sequentially fetches relevant Solar API v1 endpoints over a single keep-alive
// connection to minimize CPU load on the inverter, and returns a Snapshot.
// Per-endpoint errors are captured in Snapshot.Errors so a single failing subsystem
// (e.g., no battery present) does not abort collection of the rest.
func (c *Client) Scrape(ctx context.Context, opts ScrapeOptions) *Snapshot {
	snap := &Snapshot{
		InverterCommon: make(map[string]InverterCommonData),
		Inverter3P:     make(map[string]Inverter3PData),
		Errors:         make(map[string]error),
	}

	devInfo := c.getActiveDevices(ctx)

	invIDs := []string{c.fallbackID}
	queryStorage := true
	queryMeters := true
	queryOhmpilot := false

	if devInfo != nil {
		if len(devInfo.Inverter) > 0 {
			invIDs = sortedKeys(devInfo.Inverter)
		}
		queryStorage = len(devInfo.Storage) > 0
		queryMeters = len(devInfo.Meter) > 0
		queryOhmpilot = len(devInfo.Ohmpilot) > 0
	}

	recordErr := func(name string, err error) {
		snap.Errors[name] = err
		c.logger.Warn("Solar API endpoint failed", "endpoint", name, "err", err)
	}

	// 1. Site power flow (always fetched).
	if data, err := getJSON[PowerFlowData](ctx, c, pathPowerFlow); err != nil {
		recordErr("powerflow", err)
	} else {
		snap.PowerFlow = &data
	}

	// 2. Storage BMS telemetry (cached at ConfigCacheTTL when Modbus + internal API provide live BMS data).
	if queryStorage {
		if opts.CacheStorage {
			if cached, ok := c.storCache.get(c.configCacheTTL); ok {
				snap.Storage = cached
			} else if data, err := getJSON[map[string]StorageDevice](ctx, c, pathStorageRealtime); err != nil {
				recordErr("storage", err)
			} else {
				c.storCache.set(data)
				snap.Storage = data
			}
		} else if data, err := getJSON[map[string]StorageDevice](ctx, c, pathStorageRealtime); err != nil {
			recordErr("storage", err)
		} else {
			snap.Storage = data
		}
	}

	// 3. Inverter status/error codes (CommonInverterData) and optional 3P fallback.
	for _, invID := range invIDs {
		p := fmt.Sprintf("%s?Scope=Device&DeviceId=%s&DataCollection=CommonInverterData",
			pathInverterRealtime, url.QueryEscape(invID))
		if data, err := getJSON[InverterCommonData](ctx, c, p); err != nil {
			recordErr("inverter_common_"+invID, err)
		} else {
			snap.InverterCommon[invID] = data
		}

		if opts.IncludeInverter3P {
			p3 := fmt.Sprintf("%s?Scope=Device&DeviceId=%s&DataCollection=3PInverterData",
				pathInverterRealtime, url.QueryEscape(invID))
			if data, err := getJSON[Inverter3PData](ctx, c, p3); err != nil {
				recordErr("inverter_3p_"+invID, err)
			} else {
				snap.Inverter3P[invID] = data
			}
		}
	}

	// 4. Smart Meter metadata (cached at ConfigCacheTTL when Modbus already provides live meter telemetry).
	if queryMeters {
		if opts.CacheMeters {
			if cached, ok := c.meterCache.get(c.configCacheTTL); ok {
				snap.Meters = cached
			} else if data, err := getJSON[map[string]MeterDevice](ctx, c, pathMeterRealtime); err != nil {
				recordErr("meter", err)
			} else {
				c.meterCache.set(data)
				snap.Meters = data
			}
		} else if data, err := getJSON[map[string]MeterDevice](ctx, c, pathMeterRealtime); err != nil {
			recordErr("meter", err)
		} else {
			snap.Meters = data
		}
	}

	// 5. Ohmpilot (auto-queried when discovered via GetActiveDeviceInfo).
	if queryOhmpilot {
		if data, err := getJSON[map[string]OhmPilotDevice](ctx, c, pathOhmPilotRealtime); err != nil {
			recordErr("ohmpilot", err)
		} else {
			snap.OhmPilots = data
		}
	}

	return snap
}

func (c *Client) getActiveDevices(ctx context.Context) *ActiveDeviceInfo {
	if info, ok := c.devCache.get(c.configCacheTTL); ok {
		return info
	}

	info, err := getJSON[ActiveDeviceInfo](ctx, c, pathActiveDeviceInfo)
	if err != nil {
		c.logger.Debug("GetActiveDeviceInfo failed, using default Solar API discovery", "err", err)
		if cached, ok := c.devCache.stale(); ok {
			return cached
		}
		return nil
	}

	c.devCache.set(&info)
	c.devInfoOnce.Do(func() {
		c.logger.Info("Discovered active Solar API devices",
			"inverters", len(info.Inverter),
			"meters", len(info.Meter),
			"storage", len(info.Storage),
			"ohmpilot", len(info.Ohmpilot),
		)
	})
	return &info
}

func getJSON[T any](ctx context.Context, c *Client, path string) (T, error) {
	var zero T
	body, statusCode, err := c.doGet(ctx, path)
	if err != nil {
		return zero, err
	}
	if statusCode != http.StatusOK {
		return zero, fmt.Errorf("GET %s: unexpected HTTP status %d", path, statusCode)
	}
	var env Envelope[T]
	if err := json.Unmarshal(body, &env); err != nil {
		return zero, fmt.Errorf("decode %s: %w", path, err)
	}
	if env.Head.Status.Code != 0 {
		return zero, fmt.Errorf("GET %s: Solar API error code %d (%s)",
			path, env.Head.Status.Code, env.Head.Status.Reason)
	}
	return env.Body.Data, nil
}

func (c *Client) doGet(ctx context.Context, path string) ([]byte, int, error) {
	body, statusCode, _, err := c.doGetRaw(ctx, path, "")
	return body, statusCode, err
}

func (c *Client) doGetRaw(ctx context.Context, path, authHeader string) ([]byte, int, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("build request %s: %w", path, err)
	}
	for k, vals := range c.headers {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("GET %s: %w", path, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, resp.StatusCode, resp.Header, fmt.Errorf("read body %s: %w", path, err)
	}
	return body, resp.StatusCode, resp.Header, nil
}

// doGetDigest performs an HTTP GET with GEN24 SHA-256 Digest authentication,
// reusing the cached nonce when possible and performing a single challenge-response
// retry on HTTP 401 (checking X-WWW-Authenticate first, then WWW-Authenticate).
func (c *Client) doGetDigest(ctx context.Context, path string) ([]byte, int, error) {
	if c.digest == nil {
		return c.doGet(ctx, path)
	}

	reqURI := path
	if u, err := url.Parse(c.baseURL + path); err == nil {
		reqURI = u.RequestURI()
	}

	authHdr, hasCached := c.digest.cachedHeader(http.MethodGet, reqURI)
	body, statusCode, respHdr, err := c.doGetRaw(ctx, path, authHdr)
	if err != nil {
		return nil, statusCode, err
	}
	if statusCode != http.StatusUnauthorized {
		return body, statusCode, nil
	}

	challenge := respHdr.Get("X-WWW-Authenticate")
	if challenge == "" {
		challenge = respHdr.Get("WWW-Authenticate")
	}
	if challenge == "" {
		if hasCached {
			c.digest.clear()
		}
		return body, statusCode, nil
	}

	authHdr, err = c.digest.updateChallenge(challenge, http.MethodGet, reqURI)
	if err != nil {
		c.digest.clear()
		return body, statusCode, fmt.Errorf("parse digest challenge for %s: %w", path, err)
	}

	body, statusCode, _, err = c.doGetRaw(ctx, path, authHdr)
	if err != nil {
		return nil, statusCode, err
	}
	if statusCode == http.StatusUnauthorized {
		c.digest.clear()
	}
	return body, statusCode, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
