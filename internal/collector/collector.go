package collector

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/towolf/fronius-exporter/internal/modbusclient"
	"github.com/towolf/fronius-exporter/internal/solarapi"
	"github.com/towolf/fronius-exporter/internal/surplus"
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
	Surplus         *surplus.Evaluator
	Logger          *slog.Logger
}

// Collector implements prometheus.Collector, querying Modbus TCP, Solar API v1, and optional
// GEN24 internal endpoints sequentially on each scrape and emitting deduplicated metrics.
type Collector struct {
	modbus         ModbusScraper
	solarAPI       SolarAPIScraper
	enableSolarAPI bool
	enableInternal bool
	scrapeTimeout  time.Duration
	invLabelID     string
	surplus        *surplus.Evaluator
	logger         *slog.Logger

	scrapeMu     sync.Mutex
	errMu        sync.Mutex
	errCounters  map[errKey]float64
	lastCounters map[counterKey]float64

	descs []*prometheus.Desc

	// Exporter health & scrape metrics
	up                    *prometheus.Desc
	scrapeDuration        *prometheus.Desc
	scrapeErrors          *prometheus.Desc
	surplusAvailable      *prometheus.Desc
	surplusPowerWatts     *prometheus.Desc
	surplusHoldState      *prometheus.Desc
	surplusDelayState     *prometheus.Desc
	surplusHoldRemaining  *prometheus.Desc
	surplusDelayRemaining *prometheus.Desc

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
	invEventFlagActive      *prometheus.Desc
	invRatedPowerActive     *prometheus.Desc
	invRatedPowerApparent   *prometheus.Desc
	invRatedCurrent         *prometheus.Desc
	invInsulationResistance *prometheus.Desc
	invRTCTimestamp         *prometheus.Desc
	invGridConnectControl   *prometheus.Desc
	invActivePowerLimit     *prometheus.Desc
	invActivePowerLimitEna  *prometheus.Desc
	invPowerFactorSet       *prometheus.Desc
	invPowerFactorSetEna    *prometheus.Desc
	invReactivePowerLimit   *prometheus.Desc
	invReactivePowerLimEna  *prometheus.Desc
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

	// MPPT / DC channel metrics
	mpptVoltage            *prometheus.Desc
	mpptCurrent            *prometheus.Desc
	mpptPower              *prometheus.Desc
	mpptEnergyTotal        *prometheus.Desc
	mpptState              *prometheus.Desc
	mpptTemperature        *prometheus.Desc
	mpptEvents             *prometheus.Desc
	mpptConnectedPeakPower *prometheus.Desc
	mpptDynamicPeakMode    *prometheus.Desc

	// Storage / Battery metrics
	storInfo                   *prometheus.Desc
	storSoCRatio               *prometheus.Desc
	storChargeStatus           *prometheus.Desc
	storMinReserveRatio        *prometheus.Desc
	storMaxChargePower         *prometheus.Desc
	storRatedEnergy            *prometheus.Desc
	storChargeRateLimit        *prometheus.Desc
	storDischargeRateLimit     *prometheus.Desc
	storRateRevertSec          *prometheus.Desc
	storControlMode            *prometheus.Desc
	storGridChargingEna        *prometheus.Desc
	storVoltageDC              *prometheus.Desc
	storCurrentDC              *prometheus.Desc
	storCellTemp               *prometheus.Desc
	storCellTempMin            *prometheus.Desc
	storCellTempMax            *prometheus.Desc
	storAmbientTemp            *prometheus.Desc
	storCapacityMax            *prometheus.Desc
	storEnergyRemaining        *prometheus.Desc
	storCapacityDesigned       *prometheus.Desc
	storCellStatus             *prometheus.Desc
	storEnabled                *prometheus.Desc
	storSoHRatio               *prometheus.Desc
	storEnergyCharged          *prometheus.Desc
	storEnergyDischarged       *prometheus.Desc
	storChargePowerLimit       *prometheus.Desc
	storDischargePowerLim      *prometheus.Desc
	storStatusBitmask          *prometheus.Desc
	storWarningCode            *prometheus.Desc
	storMaxSoCLimitRatio       *prometheus.Desc
	storMinSoCLimitRatio       *prometheus.Desc
	storBackupReserveRatio     *prometheus.Desc
	storBackupCritSoCRatio     *prometheus.Desc
	storSoCModeInfo            *prometheus.Desc
	storCalibrationEnabled     *prometheus.Desc
	storServiceModeEnabled     *prometheus.Desc
	storCfgGridChargingEna     *prometheus.Desc
	storCfgACChargingEna       *prometheus.Desc
	storSupportSoCActive       *prometheus.Desc
	storSupportSoCRatio        *prometheus.Desc
	storNightPreservationRatio *prometheus.Desc

	// Smart Meter metrics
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
	meterEventFlagActive      *prometheus.Desc

	// Ohmpilot metrics
	ohmpilotInfo           *prometheus.Desc
	ohmpilotPowerActive    *prometheus.Desc
	ohmpilotEnergyConsumed *prometheus.Desc
	ohmpilotTemperature    *prometheus.Desc
	ohmpilotStateCode      *prometheus.Desc
	ohmpilotErrorCode      *prometheus.Desc

	// GEN24 service events
	eventActive      *prometheus.Desc
	eventOccurrences *prometheus.Desc
	eventLastTS      *prometheus.Desc
	eventsActiveCnt  *prometheus.Desc

	// GEN24 system/status/cloud internal API metrics
	deviceStatus          *prometheus.Desc
	deviceStatusInfo      *prometheus.Desc
	firmwareInfo          *prometheus.Desc
	networkIfaceConnected *prometheus.Desc
	firmwareUpdateRunning *prometheus.Desc
	cloudMQTTConnected    *prometheus.Desc

	eventMu             sync.Mutex
	knownEvents         map[eventKey]struct{}
	seenEventUUIDs      map[string]struct{}
	eventOccurrencesMap map[eventKey]float64
	eventLastTSMap      map[eventKey]int64
}

type errKey struct {
	source    string
	component string
}

type counterKey struct {
	desc   *prometheus.Desc
	labels string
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
	storCurrentEmitted    map[string]bool
	storCellTempEmitted   map[string]bool
	storCapMaxEmitted     map[string]bool
	modbusMeterIDs        map[string]bool
}

func newScrapeState() *scrapeState {
	return &scrapeState{
		modbusInverterIDs:     make(map[string]bool),
		invEnergyEmitted:      make(map[string]bool),
		invInfoEmitted:        make(map[string]bool),
		invIsoEmitted:         make(map[string]bool),
		invCabinetTempEmitted: make(map[string]bool),
		storSoCEmitted:        make(map[string]bool),
		storMinReserveEmitted: make(map[string]bool),
		storVoltEmitted:       make(map[string]bool),
		storCurrentEmitted:    make(map[string]bool),
		storCellTempEmitted:   make(map[string]bool),
		storCapMaxEmitted:     make(map[string]bool),
		modbusMeterIDs:        make(map[string]bool),
	}
}

// Describe sends all metric descriptors to Prometheus.
func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range c.descs {
		ch <- d
	}
}

type scrapeResult struct {
	modbusSnap   *modbusclient.Snapshot
	modbusDur    time.Duration
	solarSnap    *solarapi.Snapshot
	solarDur     time.Duration
	internalSnap *solarapi.InternalSnapshot
	internalDur  time.Duration
	scrapedAt    time.Time
}

// scrapeAll queries all configured Fronius sources sequentially. Caller must hold scrapeMu.
func (c *Collector) scrapeAll(ctx context.Context) scrapeResult {
	var res scrapeResult

	if c.modbus != nil {
		t0 := time.Now()
		res.modbusSnap = c.modbus.Scrape(ctx)
		res.modbusDur = time.Since(t0)
	}

	if c.solarAPI != nil && c.enableSolarAPI {
		t0 := time.Now()
		res.solarSnap = c.solarAPI.Scrape(ctx, solarapi.ScrapeOptions{
			IncludeInverter3P: c.modbus == nil,
			CacheMeters:       c.modbus != nil,
			CacheStorage:      c.modbus != nil && c.enableInternal,
		})
		res.solarDur = time.Since(t0)
	}

	if c.solarAPI != nil && c.enableInternal {
		t0 := time.Now()
		res.internalSnap = c.solarAPI.ScrapeInternal(ctx)
		res.internalDur = time.Since(t0)
	}

	res.scrapedAt = time.Now()
	return res
}

// Collect scrapes the configured Fronius sources sequentially to avoid overloading the
// inverter's single-core Pilot CPU, and emits deduplicated metrics.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	c.scrapeMu.Lock()
	defer c.scrapeMu.Unlock()

	totalStart := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), c.scrapeTimeout)
	defer cancel()

	res := c.scrapeAll(ctx)
	modbusSnap, modbusDur := res.modbusSnap, res.modbusDur
	solarSnap, solarDur := res.solarSnap, res.solarDur
	internalSnap, internalDur := res.internalSnap, res.internalDur

	state := newScrapeState()

	// 1. Emit Modbus TCP metrics (primary source for electrical, MPPT, storage control, meter).
	if c.modbus != nil && modbusSnap != nil {
		ch <- prometheus.MustNewConstMetric(c.scrapeDuration, prometheus.GaugeValue, modbusDur.Seconds(), "modbus")
		if modbusSnap.InverterErr != nil {
			c.incError("modbus", "inverter")
			ch <- prometheus.MustNewConstMetric(c.up, prometheus.GaugeValue, 0, "modbus")
		} else {
			ch <- prometheus.MustNewConstMetric(c.up, prometheus.GaugeValue, 1, "modbus")
			c.emitModbusInverter(ch, modbusSnap.Inverter, solarSnap, internalSnap, state)
		}
		for unitID := range modbusSnap.MeterErrors {
			c.incError("modbus", fmt.Sprintf("meter_%d", unitID))
		}
		for i := range modbusSnap.Meters {
			c.emitModbusMeter(ch, &modbusSnap.Meters[i], state)
		}
	}

	// 2. Emit GEN24 internal API metrics (live BYD BMS DC/temps/SOH, inverter thermals, events, devices, cached configs).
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

	// 3. Emit Solar API v1 metrics (site powerflow, status/error, Ohmpilot, static metadata, and fallbacks).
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

	c.emitSiteLoadPerPhase(ch, modbusSnap, solarSnap, internalSnap)

	if c.surplus != nil {
		tel := c.extractSurplusTelemetry(modbusSnap, solarSnap, internalSnap)
		st := c.surplus.Update(tel, res.scrapedAt)
		if !st.Stale {
			avail := st.Surplus
			emitBool(ch, c.surplusAvailable, &avail)
			emitGauge(ch, c.surplusPowerWatts, st.SurplusWatts)
			ch <- prometheus.MustNewConstMetric(c.surplusHoldState, prometheus.GaugeValue, float64(st.HoldState()))
			ch <- prometheus.MustNewConstMetric(c.surplusDelayState, prometheus.GaugeValue, float64(st.DelayState()))
			ch <- prometheus.MustNewConstMetric(c.surplusHoldRemaining, prometheus.GaugeValue, float64(st.HoldRemainingSeconds))
			ch <- prometheus.MustNewConstMetric(c.surplusDelayRemaining, prometheus.GaugeValue, float64(st.DelayRemainingSeconds))
		}
	}

	ch <- prometheus.MustNewConstMetric(c.scrapeDuration, prometheus.GaugeValue, time.Since(totalStart).Seconds(), "total")
	c.emitErrorCounters(ch)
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

func emitGauge(ch chan<- prometheus.Metric, desc *prometheus.Desc, val *float64, labels ...string) {
	if val == nil || math.IsNaN(*val) || math.IsInf(*val, 0) {
		return
	}
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, *val, labels...)
}

func (c *Collector) emitCounter(ch chan<- prometheus.Metric, desc *prometheus.Desc, val *float64, labels ...string) {
	if val == nil || math.IsNaN(*val) || math.IsInf(*val, 0) || *val < 0 {
		return
	}
	v := *val
	key := counterKey{desc: desc, labels: strings.Join(labels, "\x00")}
	if prev, ok := c.lastCounters[key]; ok && v < prev {
		c.logger.Warn("Suppressing non-monotonic counter drop",
			"metric", desc.String(),
			"labels", labels,
			"value", v,
			"previous", prev,
		)
		return
	}
	c.lastCounters[key] = v
	ch <- prometheus.MustNewConstMetric(desc, prometheus.CounterValue, v, labels...)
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

func emitInt64(ch chan<- prometheus.Metric, desc *prometheus.Desc, val *int64, labels ...string) {
	if val == nil {
		return
	}
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, float64(*val), labels...)
}

func sortedStringKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
