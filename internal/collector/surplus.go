package collector

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/towolf/fronius-exporter/internal/modbusclient"
	"github.com/towolf/fronius-exporter/internal/solarapi"
	"github.com/towolf/fronius-exporter/internal/surplus"
)

// SurplusStatus returns the current PV surplus status. When recent telemetry from a
// Prometheus scrape is available, it returns immediately with zero extra inverter traffic.
// If the cache is empty or stale beyond MaxAge, it performs a single fallback scrape
// serialized under scrapeMu.
func (c *Collector) SurplusStatus(ctx context.Context) surplus.Status {
	if c.surplus == nil {
		return surplus.Status{
			Surplus: false,
			State:   "OFF",
			Reason:  "disabled",
			Stale:   true,
		}
	}

	now := time.Now()
	if !c.surplus.IsStale(now) {
		return c.surplus.Status(now)
	}

	c.scrapeMu.Lock()
	defer c.scrapeMu.Unlock()

	// Double-check after acquiring scrapeMu in case a concurrent Prometheus scrape or
	// another /surplus request refreshed the cache while we waited.
	now = time.Now()
	if !c.surplus.IsStale(now) {
		return c.surplus.Status(now)
	}

	scrapeCtx, cancel := context.WithTimeout(ctx, c.scrapeTimeout)
	defer cancel()

	res := c.scrapeAll(scrapeCtx)
	tel := c.extractSurplusTelemetry(res.modbusSnap, res.solarSnap, res.internalSnap)
	return c.surplus.Update(tel, res.scrapedAt)
}

func (c *Collector) extractSurplusTelemetry(
	modbusSnap *modbusclient.Snapshot,
	solarSnap *solarapi.Snapshot,
	internalSnap *solarapi.InternalSnapshot,
) surplus.Telemetry {
	var tel surplus.Telemetry

	// Determine whether Smart Meter is installed on the consumption path (location 1)
	// rather than the grid feed-in point (location 0).
	consumptionPath := false
	if internalSnap != nil && len(internalSnap.Meters) > 0 && internalSnap.Meters[0].MeterLocation == "1" {
		consumptionPath = true
	} else if solarSnap != nil {
		if m, ok := solarSnap.Meters["0"]; ok && m.MeterLocationCurrent != nil && *m.MeterLocationCurrent == 1 {
			consumptionPath = true
		}
	}

	// 1. Grid power (positive = importing, negative = exporting).
	if solarSnap != nil && solarSnap.PowerFlow != nil && isFinite(solarSnap.PowerFlow.Site.PowerGrid) {
		v := *solarSnap.PowerFlow.Site.PowerGrid
		tel.GridPowerW = &v
	}
	if tel.GridPowerW == nil && !consumptionPath && modbusSnap != nil {
		for i := range modbusSnap.Meters {
			md := &modbusSnap.Meters[i]
			if normalizeMeterUnitID(md.UnitID) == "0" && md.Meter != nil && isFinite(md.Meter.PowerActiveTotal) {
				v := *md.Meter.PowerActiveTotal
				tel.GridPowerW = &v
				break
			}
		}
	}
	if tel.GridPowerW == nil && !consumptionPath && solarSnap != nil {
		if m, ok := solarSnap.Meters["0"]; ok && isFinite(m.PowerRealPSum) {
			v := *m.PowerRealPSum
			tel.GridPowerW = &v
		}
	}

	// 2. PV generation power (>= 0).
	if solarSnap != nil && solarSnap.PowerFlow != nil && isFinite(solarSnap.PowerFlow.Site.PowerPV) {
		v := math.Max(0, *solarSnap.PowerFlow.Site.PowerPV)
		tel.PVPowerW = &v
	} else if modbusSnap != nil && modbusSnap.Inverter != nil && modbusSnap.Inverter.MPPT != nil {
		var pvSum float64
		hasPV := false
		for _, mod := range modbusSnap.Inverter.MPPT.Modules {
			if isStorageMPPTModule(mod) || !isFinite(mod.PowerW) {
				continue
			}
			pvSum += math.Max(0, *mod.PowerW)
			hasPV = true
		}
		if hasPV {
			tel.PVPowerW = &pvSum
		}
	}

	// 3. Battery power (Fronius convention: positive = discharging, negative = charging).
	if solarSnap != nil && solarSnap.PowerFlow != nil && isFinite(solarSnap.PowerFlow.Site.PowerAkku) {
		v := *solarSnap.PowerFlow.Site.PowerAkku
		tel.BatteryPowerW = &v
	} else if modbusSnap != nil && modbusSnap.Inverter != nil && modbusSnap.Inverter.MPPT != nil {
		var chaW, dischaW float64
		hasBat := false
		for _, mod := range modbusSnap.Inverter.MPPT.Modules {
			if !isFinite(mod.PowerW) {
				continue
			}
			name := strings.ToLower(strings.TrimSpace(mod.IDStr))
			switch {
			case strings.HasPrefix(name, "stdischa") || (name == "" && mod.Index == 4):
				dischaW += math.Max(0, *mod.PowerW)
				hasBat = true
			case strings.HasPrefix(name, "stcha") || (name == "" && mod.Index == 3):
				chaW += math.Max(0, *mod.PowerW)
				hasBat = true
			}
		}
		if hasBat {
			v := dischaW - chaW
			tel.BatteryPowerW = &v
		}
	}

	// 4. Household load power (>= 0).
	if solarSnap != nil && solarSnap.PowerFlow != nil && isFinite(solarSnap.PowerFlow.Site.PowerLoad) {
		v := math.Max(0, -*solarSnap.PowerFlow.Site.PowerLoad)
		tel.LoadPowerW = &v
	} else if tel.GridPowerW != nil && modbusSnap != nil && modbusSnap.Inverter != nil &&
		modbusSnap.Inverter.Inverter != nil && isFinite(modbusSnap.Inverter.Inverter.PowerActive) {
		v := math.Max(0, *modbusSnap.Inverter.Inverter.PowerActive+*tel.GridPowerW)
		tel.LoadPowerW = &v
	}

	// 5. Battery State of Charge (0..100%).
	if modbusSnap != nil && modbusSnap.Inverter != nil && modbusSnap.Inverter.Storage != nil &&
		isFinite(modbusSnap.Inverter.Storage.StateOfChargeRatio) {
		v := *modbusSnap.Inverter.Storage.StateOfChargeRatio * 100.0
		tel.BatterySoCPct = &v
	} else if solarSnap != nil {
		if sd, ok := solarSnap.Storage["0"]; ok && isFinite(sd.Controller.StateOfChargeRelative) {
			v := *sd.Controller.StateOfChargeRelative
			tel.BatterySoCPct = &v
		} else if solarSnap.PowerFlow != nil {
			if inv, ok := solarSnap.PowerFlow.Inverters[c.invLabelID]; ok && isFinite(inv.SOC) {
				v := *inv.SOC
				tel.BatterySoCPct = &v
			}
		}
	}

	// 6. Backup mode flag.
	if solarSnap != nil && solarSnap.PowerFlow != nil && solarSnap.PowerFlow.Site.BackupMode != nil {
		tel.BackupMode = *solarSnap.PowerFlow.Site.BackupMode
	}

	// 7. Optional GEN24 internal power manager surplus flag.
	if internalSnap != nil && len(internalSnap.Cache) > 0 && isFinite(internalSnap.Cache[0].SurplusPowerAvailable) {
		b := *internalSnap.Cache[0].SurplusPowerAvailable > 0
		tel.InverterSurplusAvailable = &b
	}

	return tel
}

func isStorageMPPTModule(mod modbusclient.MPPTModule) bool {
	name := strings.ToLower(strings.TrimSpace(mod.IDStr))
	if strings.HasPrefix(name, "stcha") || strings.HasPrefix(name, "stdischa") {
		return true
	}
	return name == "" && mod.Index >= 3
}

func isFinite(p *float64) bool {
	return p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0)
}
