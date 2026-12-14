package collector

import (
	"strconv"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/towolf/fronius-exporter/internal/solarapi"
)

func (c *Collector) emitInternalAPI(ch chan<- prometheus.Metric, snap *solarapi.InternalSnapshot, state *scrapeState) {
	for idx, bms := range snap.BMS {
		storID := strconv.Itoa(idx)
		emitGauge(ch, c.storSoHRatio, bms.StateOfHealthRatio, storID)
		if !state.storVoltEmitted[storID] && bms.VoltageDC != nil {
			emitGauge(ch, c.storVoltageDC, bms.VoltageDC, storID)
			state.storVoltEmitted[storID] = true
		}
		if bms.CurrentDC != nil {
			emitGauge(ch, c.storCurrentDC, bms.CurrentDC, storID)
			state.storCurrentEmitted[storID] = true
		}
		if bms.CellTempC != nil {
			emitGauge(ch, c.storCellTemp, bms.CellTempC, storID)
			state.storCellTempEmitted[storID] = true
		}
		if bms.MaxCapacityWh != nil {
			emitGauge(ch, c.storCapacityMax, bms.MaxCapacityWh, storID)
			state.storCapMaxEmitted[storID] = true
		}
		emitGauge(ch, c.storCellTempMin, bms.CellTempMinC, storID)
		emitGauge(ch, c.storCellTempMax, bms.CellTempMaxC, storID)
		emitGauge(ch, c.storAmbientTemp, bms.AmbientTempC, storID)
		emitGauge(ch, c.storEnergyRemaining, bms.RemainingEnergyWh, storID)
		c.emitCounter(ch, c.storEnergyCharged, bms.LifetimeChargedWh, storID)
		c.emitCounter(ch, c.storEnergyDischarged, bms.LifetimeDischargedWh, storID)
		emitGauge(ch, c.storChargePowerLimit, bms.ChargePowerLimitW, storID)
		emitGauge(ch, c.storDischargePowerLim, bms.DischargePowerLimitW, storID)
		emitGauge(ch, c.storStatusBitmask, bms.BatteryStatusMask, storID, "battery")
		emitGauge(ch, c.storStatusBitmask, bms.BMSStatusMask, storID, "bms")
		emitGauge(ch, c.storWarningCode, bms.WarningCode, storID)
	}

	for idx, cd := range snap.Cache {
		invID := c.invLabelID
		if idx > 0 {
			invID = strconv.Itoa(idx + 1)
		}
		if !state.invCabinetTempEmitted[invID] && cd.AmbientTempC != nil {
			emitGauge(ch, c.invTemperature, cd.AmbientTempC, invID, "cabinet")
			state.invCabinetTempEmitted[invID] = true
		}
		for _, k := range sortedStringKeys(cd.ModuleTempsC) {
			v := cd.ModuleTempsC[k]
			emitGauge(ch, c.invTemperature, &v, invID, "module_"+k)
		}
		for _, k := range sortedStringKeys(cd.FanSpeedRatios) {
			v := cd.FanSpeedRatios[k]
			emitGauge(ch, c.invFanSpeedRatio, &v, invID, k)
		}
		c.emitCounter(ch, c.invUptimeSeconds, cd.UptimeSeconds, invID)
		c.emitCounter(ch, c.invBackupUptimeSeconds, cd.BackupUptimeSeconds, invID)
		emitGauge(ch, c.invDCLinkVoltage, cd.DCLinkVoltageV, invID)
		c.emitCounter(ch, c.invBatEnergyCharged, cd.BatteryChargedWh, invID)
		c.emitCounter(ch, c.invBatEnergyDischarged, cd.BatteryDischargedWh, invID)
		emitGauge(ch, c.invSurplusPowerAvail, cd.SurplusPowerAvailable, invID)
		if !state.invIsoEmitted[invID] && cd.IsolationResistanceOhms != nil {
			emitGauge(ch, c.invInsulationResistance, cd.IsolationResistanceOhms, invID)
			state.invIsoEmitted[invID] = true
		}
	}

	if snap.EventsOK || snap.ActiveEventsOK {
		c.emitInternalEvents(ch, snap.Events, snap.ActiveEvents, snap.ActiveEventsOK)
	}

	if cfg := snap.BatteryConfig; cfg != nil {
		storID := "0"
		emitGauge(ch, c.storMaxSoCLimitRatio, cfg.SoCMaxRatio, storID)
		emitGauge(ch, c.storMinSoCLimitRatio, cfg.SoCMinRatio, storID)
		if !state.storMinReserveEmitted[storID] && cfg.SoCMinRatio != nil {
			emitGauge(ch, c.storMinReserveRatio, cfg.SoCMinRatio, storID)
			state.storMinReserveEmitted[storID] = true
		}
		emitGauge(ch, c.storBackupReserveRatio, cfg.BackupReservedRatio, storID)
		emitGauge(ch, c.storBackupCritSoCRatio, cfg.BackupCriticalSoCRatio, storID)
		if cfg.SoCMode != "" {
			ch <- prometheus.MustNewConstMetric(c.storSoCModeInfo, prometheus.GaugeValue, 1, storID, cfg.SoCMode)
		}
		emitBool(ch, c.storCalibrationEnabled, cfg.CalibrationEnabled, storID)
		emitBool(ch, c.storServiceModeEnabled, cfg.ServiceModeEnabled, storID)
		emitBool(ch, c.storCfgGridChargingEna, cfg.ChargeFromGridEnabled, storID)
		emitBool(ch, c.storCfgACChargingEna, cfg.ChargeFromACEnabled, storID)
		emitBool(ch, c.storSupportSoCActive, cfg.SupportSoCActive, storID)
		emitGauge(ch, c.storSupportSoCRatio, cfg.SupportSoCRatio, storID)
	}

	for _, dev := range snap.Devices {
		devID := dev.ID
		if devID == "" {
			if dev.Type == "inverter" {
				devID = c.invLabelID
			} else {
				devID = "0"
			}
		}
		v := dev.Status
		emitGauge(ch, c.deviceStatus, &v, dev.Type, devID)
		if dev.StatusMessage != "" {
			ch <- prometheus.MustNewConstMetric(c.deviceStatusInfo, prometheus.GaugeValue, 1, dev.Type, devID, dev.StatusMessage)
		}
	}

	for _, comp := range sortedStringKeys(snap.FirmwareVersions) {
		ch <- prometheus.MustNewConstMetric(c.firmwareInfo, prometheus.GaugeValue, 1, comp, snap.FirmwareVersions[comp])
	}

	for _, iface := range snap.NetworkIfs {
		conn := iface.Connected
		emitBool(ch, c.networkIfaceConnected, &conn, iface.Name, iface.Mode)
	}

	emitBool(ch, c.firmwareUpdateRunning, snap.UpdateRunning)

	if pu := snap.PowerUnitConfig; pu != nil {
		invID := c.invLabelID
		for _, m := range pu.MPPTs {
			emitGauge(ch, c.mpptConnectedPeakPower, m.ConnectedPeakPowerW, invID, m.Module)
			emitGauge(ch, c.mpptDynamicPeakMode, m.DynamicPeakMode, invID, m.Module)
		}
		emitGauge(ch, c.invBackupModeType, pu.BackupModeType, invID)
		emitGauge(ch, c.invIsoWarnThreshold, pu.InsulationWarningThreshold, invID)
		emitBool(ch, c.invIsoWarnEnabled, pu.InsulationWarningEnabled, invID)
	}

	if cmd := snap.CommandStatus; cmd != nil {
		emitBool(ch, c.cloudMQTTConnected, cmd.CloudMQTTConnected)
		emitGauge(ch, c.storNightPreservationRatio, cmd.NightPreservationSoC, "0")
		emitBool(ch, c.invStandby, cmd.InverterStandby, c.invLabelID)
	}
}
