package collector

import (
	"math"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/towolf/fronius-exporter/internal/modbusclient"
	"github.com/towolf/fronius-exporter/internal/solarapi"
)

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
		c.emitCounter(ch, c.siteEnergyTotal, s.EnergyTotal)
		emitGauge(ch, c.siteEnergyDay, s.EnergyDay)
		emitGauge(ch, c.siteEnergyYear, s.EnergyYear)

		for _, invID := range sortedStringKeys(pf.Inverters) {
			inv := pf.Inverters[invID]
			if inv.BatteryMode != "" {
				ch <- prometheus.MustNewConstMetric(c.invBatteryModeInfo, prometheus.GaugeValue, 1, invID, inv.BatteryMode)
			}
		}
	}

	// 2. Storage BMS metadata + fallbacks for any live BMS fields not already emitted by Modbus/internal API.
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
		if !state.storCurrentEmitted[storID] {
			emitGauge(ch, c.storCurrentDC, ctrl.CurrentDC, storID)
		}
		if !state.storCellTempEmitted[storID] {
			emitGauge(ch, c.storCellTemp, ctrl.TemperatureCell, storID)
		}
		if !state.storCapMaxEmitted[storID] {
			emitGauge(ch, c.storCapacityMax, ctrl.CapacityMaximum, storID)
		}
		emitGauge(ch, c.storCapacityDesigned, ctrl.DesignedCapacity, storID)
		emitGauge(ch, c.storCellStatus, ctrl.StatusBatteryCell, storID)
		emitGauge(ch, c.storEnabled, ctrl.Enable, storID)
	}

	// 3. Inverter status/error codes (always unique to Solar API) + fallback electrical telemetry.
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
				c.emitCounter(ch, c.invEnergyTotal, d.TotalEnergy.Value, invID)
				state.invEnergyEmitted[invID] = true
			}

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

	// 4. Meter metadata (Meter_Location_Current) + full fallback if Modbus did not cover this meter.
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
		c.emitCounter(ch, c.meterEnergyImportTotal, m.EnergyRealWACSumConsumed, meterID)
		c.emitCounter(ch, c.meterEnergyExportTotal, m.EnergyRealWACSumProduced, meterID)
		c.emitCounter(ch, c.meterEnergyReactive, m.EnergyReactiveVArACSumConsumed, meterID, "consumed")
		c.emitCounter(ch, c.meterEnergyReactive, m.EnergyReactiveVArACSumProduced, meterID, "produced")
	}

	// 5. Ohmpilot (auto-discovered via Solar API).
	for _, opID := range sortedStringKeys(snap.OhmPilots) {
		op := snap.OhmPilots[opID]
		ch <- prometheus.MustNewConstMetric(c.ohmpilotInfo, prometheus.GaugeValue, 1,
			opID, op.Details.Manufacturer, op.Details.Model, op.Details.Serial, op.Details.Hardware, op.Details.Software)
		emitGauge(ch, c.ohmpilotPowerActive, op.PowerRealPACSum, opID)
		c.emitCounter(ch, c.ohmpilotEnergyConsumed, op.EnergyRealWACSumConsumed, opID)
		emitGauge(ch, c.ohmpilotTemperature, op.TemperatureChannel1, opID, "1")
		emitGauge(ch, c.ohmpilotTemperature, op.TemperatureChannel2, opID, "2")
		emitGauge(ch, c.ohmpilotStateCode, op.CodeOfState, opID)
		emitGauge(ch, c.ohmpilotErrorCode, op.CodeOfError, opID)
	}
}

// emitSitePowerFlows emits non-negative, AC-congruent site power flow breakdown series
// (pv, load, consumed, from_battery, to_battery, grid_to_battery, to_grid, from_grid)
// so stacked energy-balance charts in Grafana and the TV screensaver can query clean
// single-metric selectors. When the inverter draws AC from the grid to charge the battery
// (batCharge > 0 and gridImport > load), the excess grid import is split into grid_to_battery,
// from_grid is capped to household load, and to_battery reflects only PV-to-battery charging.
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

	gridToBattery := 0.0
	fromGrid := gridImport
	toBattery := batCharge
	if batCharge > 0 && gridImport > load {
		gridToBattery = gridImport - load
		fromGrid = load
		toBattery = math.Min(batCharge, pv)
	}

	consumed := 0.0
	if pv > 0 {
		consumed = math.Min(pv, math.Max(0, load-fromGrid-batDischargeDC))
	}
	fromBattery := 0.0
	if batDischargeDC > 0 {
		fromBattery = math.Min(batDischargeDC, math.Max(0, load-fromGrid-consumed))
	}

	emitGauge(ch, c.sitePowerFlow, &pv, "pv")
	emitGauge(ch, c.sitePowerFlow, &load, "load")
	emitGauge(ch, c.sitePowerFlow, &consumed, "consumed")
	emitGauge(ch, c.sitePowerFlow, &fromBattery, "from_battery")
	emitGauge(ch, c.sitePowerFlow, &toBattery, "to_battery")
	emitGauge(ch, c.sitePowerFlow, &gridToBattery, "grid_to_battery")
	emitGauge(ch, c.sitePowerFlow, &gridExport, "to_grid")
	emitGauge(ch, c.sitePowerFlow, &fromGrid, "from_grid")
}

// emitSiteLoadPerPhase computes and emits fronius_site_power_load_phase_watts{phase="L1|L2|L3"}
// (positive = household consuming active power on that phase).
func (c *Collector) emitSiteLoadPerPhase(
	ch chan<- prometheus.Metric,
	modbusSnap *modbusclient.Snapshot,
	solarSnap *solarapi.Snapshot,
	internalSnap *solarapi.InternalSnapshot,
) {
	phases := []string{"L1", "L2", "L3"}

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

func emitSolarMPPTFallback(ch chan<- prometheus.Metric, voltDesc, currDesc *prometheus.Desc, invID, modNum, name string, u, i *float64) {
	if u == nil && i == nil {
		return
	}
	emitGauge(ch, voltDesc, u, invID, modNum, name)
	emitGauge(ch, currDesc, i, invID, modNum, name)
}
