package collector

import (
	"fmt"
	"strconv"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/towolf/fronius-exporter/internal/modbusclient"
	"github.com/towolf/fronius-exporter/internal/solarapi"
)

func (c *Collector) emitModbusInverter(
	ch chan<- prometheus.Metric,
	inv *modbusclient.InverterData,
	solarSnap *solarapi.Snapshot,
	internalSnap *solarapi.InternalSnapshot,
	state *scrapeState,
) {
	if inv == nil {
		return
	}
	invID := strconv.Itoa(int(inv.UnitID))
	state.modbusInverterIDs[invID] = true

	if cm := inv.Common; cm != nil {
		ch <- prometheus.MustNewConstMetric(c.invInfo, prometheus.GaugeValue, 1,
			invID, cm.Manufacturer, cm.Model, cm.Options, cm.Version, cm.SerialNumber)
		state.invInfoEmitted[invID] = true
	}

	// Prefer 64-bit Model 122 ActWh > Solar API float64 TOTAL_ENERGY > Model 113 float32 WH.
	// Guard against 0 (SunSpec acc64 "Not Implemented" sentinel) so fallbacks still apply.
	if ext := inv.ExtendedStatus; ext != nil {
		if ext.ActiveEnergyWh != nil && *ext.ActiveEnergyWh > 0 {
			c.emitCounter(ch, c.invEnergyTotal, ext.ActiveEnergyWh, invID)
			state.invEnergyEmitted[invID] = true
		}
		emitUint16(ch, c.invConnectionStatus, ext.PVConn, invID, "pv")
		emitUint16(ch, c.invConnectionStatus, ext.StorConn, invID, "storage")
		emitUint16(ch, c.invConnectionStatus, ext.ECPConn, invID, "grid")
		emitUint32(ch, c.invActiveControl, ext.ActiveControlFlags, invID)
		emitInt64(ch, c.invRTCTimestamp, ext.TimestampUnix, invID)
		if ext.InsulationResistance != nil {
			emitGauge(ch, c.invInsulationResistance, ext.InsulationResistance, invID)
			state.invIsoEmitted[invID] = true
		}
	}

	if m := inv.Inverter; m != nil {
		emitGauge(ch, c.invPowerActive, m.PowerActive, invID)
		emitGauge(ch, c.invPowerApparent, m.PowerApparent, invID)
		emitGauge(ch, c.invPowerReactive, m.PowerReactive, invID)
		emitGauge(ch, c.invPowerFactor, m.PowerFactor, invID)
		emitGauge(ch, c.invFrequency, m.Frequency, invID)
		emitGauge(ch, c.invCurrentACTotal, m.CurrentTotal, invID)
		emitGauge(ch, c.invCurrentACPhase, m.CurrentL1, invID, "L1")
		emitGauge(ch, c.invCurrentACPhase, m.CurrentL2, invID, "L2")
		emitGauge(ch, c.invCurrentACPhase, m.CurrentL3, invID, "L3")
		emitGauge(ch, c.invVoltageACPhase, m.VoltageL1N, invID, "L1")
		emitGauge(ch, c.invVoltageACPhase, m.VoltageL2N, invID, "L2")
		emitGauge(ch, c.invVoltageACPhase, m.VoltageL3N, invID, "L3")
		emitGauge(ch, c.invVoltageACPhase2Phase, m.VoltageL1L2, invID, "L1-L2")
		emitGauge(ch, c.invVoltageACPhase2Phase, m.VoltageL2L3, invID, "L2-L3")
		emitGauge(ch, c.invVoltageACPhase2Phase, m.VoltageL3L1, invID, "L3-L1")

		if !state.invEnergyEmitted[invID] {
			var solarTotal *float64
			if solarSnap != nil {
				if common, ok := solarSnap.InverterCommon[invID]; ok && common.TotalEnergy.Value != nil {
					solarTotal = common.TotalEnergy.Value
				}
			}
			if solarTotal != nil && *solarTotal >= 0 {
				c.emitCounter(ch, c.invEnergyTotal, solarTotal, invID)
				state.invEnergyEmitted[invID] = true
			} else if m.EnergyTotalWh != nil && *m.EnergyTotalWh >= 0 {
				c.emitCounter(ch, c.invEnergyTotal, m.EnergyTotalWh, invID)
				state.invEnergyEmitted[invID] = true
			}
		}

		emitGauge(ch, c.invDCCurrent, m.DCCurrent, invID)
		emitGauge(ch, c.invDCVoltage, m.DCVoltage, invID)
		emitGauge(ch, c.invDCPower, m.DCPower, invID)

		if m.TempCabinet != nil {
			emitGauge(ch, c.invTemperature, m.TempCabinet, invID, "cabinet")
			state.invCabinetTempEmitted[invID] = true
		}
		emitGauge(ch, c.invTemperature, m.TempHeatsink, invID, "heatsink")
		emitGauge(ch, c.invTemperature, m.TempTransformer, invID, "transformer")
		emitGauge(ch, c.invTemperature, m.TempOther, invID, "other")

		emitUint16(ch, c.invOperatingState, m.State, invID)
		emitUint16(ch, c.invVendorState, m.VendorState, invID)
		c.emitInverterEventRegister(ch, invID, "evt1", m.Event1)
		c.emitInverterEventRegister(ch, invID, "evt2", m.Event2)
		c.emitInverterEventRegister(ch, invID, "vendor1", m.VendorEvt1)
		c.emitInverterEventRegister(ch, invID, "vendor2", m.VendorEvt2)
		c.emitInverterEventRegister(ch, invID, "vendor3", m.VendorEvt3)
		c.emitInverterEventRegister(ch, invID, "vendor4", m.VendorEvt4)
	}

	if np := inv.Nameplate; np != nil {
		emitUint16(ch, c.invDERType, np.DERType, invID)
		emitGauge(ch, c.invRatedPowerActive, np.MaxActiveW, invID)
		emitGauge(ch, c.invRatedPowerApparent, np.MaxApparentVA, invID)
		emitGauge(ch, c.invRatedCurrent, np.MaxCurrentA, invID)
		emitGauge(ch, c.storRatedEnergy, np.StorageEnergyWh, "0")
		emitGauge(ch, c.storRatedChargePower, np.MaxChargeW, "0")
		emitGauge(ch, c.storRatedDischargePower, np.MaxDischargeW, "0")
	}

	if ctrl := inv.Controls; ctrl != nil {
		emitUint16(ch, c.invGridConnectControl, ctrl.GridConnected, invID)
		emitGauge(ch, c.invActivePowerLimit, ctrl.ActivePowerLimPct, invID)
		emitUint16(ch, c.invActivePowerLimitEna, ctrl.ActivePowerLimEna, invID)
		emitGauge(ch, c.invPowerFactorSet, ctrl.OutPFSet, invID)
		emitUint16(ch, c.invPowerFactorSetEna, ctrl.OutPFSetEna, invID)
		emitGauge(ch, c.invReactivePowerLimit, ctrl.ReactivePowerLimPct, invID)
		emitUint16(ch, c.invReactivePowerLimEna, ctrl.ReactivePowerLimEna, invID)
	}

	// Model 160: Multiple MPPT + Battery Charge/Discharge DC channels.
	if mppt := inv.MPPT; mppt != nil {
		for _, mod := range mppt.Modules {
			modNum := strconv.Itoa(mod.Index)
			modName := mod.IDStr
			if modName == "" {
				modName = fmt.Sprintf("module_%d", mod.Index)
			}
			emitGauge(ch, c.mpptVoltage, mod.VoltageV, invID, modNum, modName)
			emitGauge(ch, c.mpptCurrent, mod.CurrentA, invID, modNum, modName)
			emitGauge(ch, c.mpptPower, mod.PowerW, invID, modNum, modName)
			c.emitCounter(ch, c.mpptEnergyTotal, mod.EnergyWh, invID, modNum, modName)
			emitUint16(ch, c.mpptState, mod.State, invID, modNum, modName)
			emitGauge(ch, c.mpptTemperature, mod.Temperature, invID, modNum, modName)
			emitUint32(ch, c.mpptEvents, mod.Events, invID, modNum, modName)
		}
	}

	// Model 124: Basic Storage Control (aligned with Solar API primary storage ID "0").
	if st := inv.Storage; st != nil {
		storID := "0"
		if st.StateOfChargeRatio != nil {
			emitGauge(ch, c.storSoCRatio, st.StateOfChargeRatio, storID)
			state.storSoCEmitted[storID] = true
		}
		emitUint16(ch, c.storChargeStatus, st.ChargeStatus, storID)
		if st.MinReserveRatio != nil {
			emitGauge(ch, c.storMinReserveRatio, st.MinReserveRatio, storID)
			state.storMinReserveEmitted[storID] = true
		}
		emitGauge(ch, c.storMaxChargePower, st.MaxChargePowerW, storID)
		emitGauge(ch, c.storChargeRateLimit, st.ChargeRateRatio, storID)
		emitGauge(ch, c.storDischargeRateLimit, st.DischargeRateRatio, storID)
		emitUint16(ch, c.storRateRevertSec, st.RateRevertSec, storID)
		emitUint16(ch, c.storControlMode, st.ControlMode, storID)
		emitUint16(ch, c.storGridChargingEna, st.GridChargingEnabled, storID)

		// Prefer live BMS DC voltage (internal API or Solar API) over Model 124 InBatV.
		hasBMSVolt := (internalSnap != nil && len(internalSnap.BMS) > 0 && internalSnap.BMS[0].VoltageDC != nil)
		if !hasBMSVolt && solarSnap != nil {
			if sd, ok := solarSnap.Storage[storID]; ok && sd.Controller.VoltageDC != nil {
				hasBMSVolt = true
			}
		}
		if !hasBMSVolt && st.InternalVoltageV != nil {
			emitGauge(ch, c.storVoltageDC, st.InternalVoltageV, storID)
			state.storVoltEmitted[storID] = true
		}
	}
}

func (c *Collector) emitModbusMeter(ch chan<- prometheus.Metric, md *modbusclient.MeterData, state *scrapeState) {
	if md == nil || md.Meter == nil {
		return
	}
	meterID := normalizeMeterUnitID(md.UnitID)
	state.modbusMeterIDs[meterID] = true

	if cm := md.Common; cm != nil {
		ch <- prometheus.MustNewConstMetric(c.meterInfo, prometheus.GaugeValue, 1,
			meterID, cm.Manufacturer, cm.Model, cm.Version, cm.SerialNumber)
	}

	m := md.Meter
	emitGauge(ch, c.meterPowerActiveTotal, m.PowerActiveTotal, meterID)
	emitGauge(ch, c.meterPowerActivePhase, m.PowerActiveL1, meterID, "L1")
	emitGauge(ch, c.meterPowerActivePhase, m.PowerActiveL2, meterID, "L2")
	emitGauge(ch, c.meterPowerActivePhase, m.PowerActiveL3, meterID, "L3")

	emitGauge(ch, c.meterPowerApparentTotal, m.PowerApparentTotal, meterID)
	emitGauge(ch, c.meterPowerApparentPhase, m.PowerApparentL1, meterID, "L1")
	emitGauge(ch, c.meterPowerApparentPhase, m.PowerApparentL2, meterID, "L2")
	emitGauge(ch, c.meterPowerApparentPhase, m.PowerApparentL3, meterID, "L3")

	emitGauge(ch, c.meterPowerReactiveTotal, m.PowerReactiveTotal, meterID)
	emitGauge(ch, c.meterPowerReactivePhase, m.PowerReactiveL1, meterID, "L1")
	emitGauge(ch, c.meterPowerReactivePhase, m.PowerReactiveL2, meterID, "L2")
	emitGauge(ch, c.meterPowerReactivePhase, m.PowerReactiveL3, meterID, "L3")

	emitGauge(ch, c.meterPowerFactorTotal, m.PowerFactorTotal, meterID)
	emitGauge(ch, c.meterPowerFactorPhase, m.PowerFactorL1, meterID, "L1")
	emitGauge(ch, c.meterPowerFactorPhase, m.PowerFactorL2, meterID, "L2")
	emitGauge(ch, c.meterPowerFactorPhase, m.PowerFactorL3, meterID, "L3")

	emitGauge(ch, c.meterCurrentACTotal, m.CurrentTotal, meterID)
	emitGauge(ch, c.meterCurrentACPhase, m.CurrentL1, meterID, "L1")
	emitGauge(ch, c.meterCurrentACPhase, m.CurrentL2, meterID, "L2")
	emitGauge(ch, c.meterCurrentACPhase, m.CurrentL3, meterID, "L3")

	emitGauge(ch, c.meterVoltageLNAvg, m.VoltageLNAvg, meterID)
	emitGauge(ch, c.meterVoltageLNPhase, m.VoltageL1N, meterID, "L1")
	emitGauge(ch, c.meterVoltageLNPhase, m.VoltageL2N, meterID, "L2")
	emitGauge(ch, c.meterVoltageLNPhase, m.VoltageL3N, meterID, "L3")

	emitGauge(ch, c.meterVoltageLLAvg, m.VoltageLLAvg, meterID)
	emitGauge(ch, c.meterVoltageLLPhase, m.VoltageL1L2, meterID, "L1-L2")
	emitGauge(ch, c.meterVoltageLLPhase, m.VoltageL2L3, meterID, "L2-L3")
	emitGauge(ch, c.meterVoltageLLPhase, m.VoltageL3L1, meterID, "L3-L1")

	emitGauge(ch, c.meterFrequency, m.Frequency, meterID)

	c.emitCounter(ch, c.meterEnergyImportTotal, m.EnergyImportWh, meterID)
	c.emitCounter(ch, c.meterEnergyImportPhase, m.EnergyImportWhL1, meterID, "L1")
	c.emitCounter(ch, c.meterEnergyImportPhase, m.EnergyImportWhL2, meterID, "L2")
	c.emitCounter(ch, c.meterEnergyImportPhase, m.EnergyImportWhL3, meterID, "L3")

	c.emitCounter(ch, c.meterEnergyExportTotal, m.EnergyExportWh, meterID)
	c.emitCounter(ch, c.meterEnergyExportPhase, m.EnergyExportWhL1, meterID, "L1")
	c.emitCounter(ch, c.meterEnergyExportPhase, m.EnergyExportWhL2, meterID, "L2")
	c.emitCounter(ch, c.meterEnergyExportPhase, m.EnergyExportWhL3, meterID, "L3")

	c.emitCounter(ch, c.meterEnergyImportApparent, m.EnergyImportVAh, meterID)
	c.emitCounter(ch, c.meterEnergyExportApparent, m.EnergyExportVAh, meterID)

	c.emitCounter(ch, c.meterEnergyReactive, m.EnergyReactiveImpQ1, meterID, "import_q1")
	c.emitCounter(ch, c.meterEnergyReactive, m.EnergyReactiveImpQ2, meterID, "import_q2")
	c.emitCounter(ch, c.meterEnergyReactive, m.EnergyReactiveExpQ3, meterID, "export_q3")
	c.emitCounter(ch, c.meterEnergyReactive, m.EnergyReactiveExpQ4, meterID, "export_q4")

	emitUint32(ch, c.meterEvents, m.Events, meterID)
	if m.Events != nil && *m.Events != 0 {
		for _, flag := range modbusclient.DecodeMeterEvents(*m.Events) {
			ch <- prometheus.MustNewConstMetric(c.meterEventFlagActive, prometheus.GaugeValue, 1, meterID, flag)
		}
	}
}

func (c *Collector) emitInverterEventRegister(ch chan<- prometheus.Metric, invID, register string, mask *uint32) {
	if mask == nil {
		return
	}
	emitUint32(ch, c.invEvents, mask, invID, register)
	if *mask == 0 {
		return
	}
	for _, flag := range modbusclient.DecodeInverterEvents(register, *mask) {
		ch <- prometheus.MustNewConstMetric(c.invEventFlagActive, prometheus.GaugeValue, 1, invID, register, flag)
	}
}

// normalizeMeterUnitID aligns Fronius Modbus meter unit IDs with Solar API device IDs:
// GEN24 uses 200+N (200->"0", 201->"1"), legacy Datamanager uses 240+N (240->"0").
func normalizeMeterUnitID(unitID uint8) string {
	switch {
	case unitID >= 200 && unitID < 240:
		return strconv.Itoa(int(unitID - 200))
	case unitID >= 240:
		return strconv.Itoa(int(unitID - 240))
	default:
		return strconv.Itoa(int(unitID))
	}
}
