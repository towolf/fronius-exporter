package solarapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

const (
	pathInternalStatusDevices  = "/api/status/devices"
	pathInternalStatusVersion  = "/api/status/version"
	pathInternalStatusNetwork  = "/api/status/network"
	pathInternalStatusCommon   = "/api/status/common"
	pathInternalPowerUnit      = "/api/config/powerunit"
	pathInternalCmdCloudStatus = "/api/commands/GetCloudConnectionStatus"
	pathInternalCmdNightLimit  = "/api/commands/GetNightPreservationLimit"
	pathInternalCmdStandby     = "/api/commands/StandbyState"
)

var errOptionalEndpointSkipped = errors.New("optional internal endpoint unavailable or forbidden for current role")

// InternalDeviceStatus represents a subsystem status entry from /api/status/devices.
type InternalDeviceStatus struct {
	ID            string
	Type          string // "inverter", "powermeter", "battery"
	Status        float64
	StatusMessage string // e.g. "STATE_RUNNING", "STATE_3"
}

// InternalNetworkInterface represents a network interface status entry from /api/status/network.
type InternalNetworkInterface struct {
	Name      string // e.g. "wlan0", "eth0"
	Mode      string // e.g. "station", "lan", "bridge"
	Connected bool
}

// InternalMPPTConfig holds configured per-MPPT metadata from /api/config/powerunit.
type InternalMPPTConfig struct {
	Module              string   // "1", "2", ...
	ConnectedPeakPowerW *float64 // PV_POWERACTIVE_CONNECTED_PEAK_MAX_0N_U32 (Wp)
	DynamicPeakMode     *float64 // PV_MODE_DYNAMICPEAK_0N_U16 (0=off, 1=on, 2=on_mlsd)
}

// InternalPowerUnitConfig holds high-value settings from /api/config/powerunit.
type InternalPowerUnitConfig struct {
	MPPTs                      []InternalMPPTConfig
	BackupModeType             *float64 // DEVICE_MODE_BACKUPMODE_TYPE_U16 (0=Off, 1=FullBackup, 2=PvPoint, 3=PvPointComfort, 4=BackupSupport)
	InsulationWarningThreshold *float64 // ISO_RESISTANCE_WARNINGTHRESHOLD_F32 (Ohms)
	InsulationWarningEnabled   *bool    // ISO_MODE_WARNING_U16 != 0
}

// InternalCommandStatus holds operational states from authenticated /api/commands/* endpoints.
type InternalCommandStatus struct {
	CloudMQTTConnected   *bool    // GetCloudConnectionStatus.resultData.mqttConnected
	NightPreservationSoC *float64 // GetNightPreservationLimit.resultData.socMinValue / 100 (0..1)
	InverterStandby      *bool    // StandbyState.resultData.standby
}

type internalCachedStatus struct {
	FirmwareVersions map[string]string
	NetworkIfs       []InternalNetworkInterface
	UpdateRunning    *bool
}

func (c *Client) fetchInternalDevices(ctx context.Context) ([]InternalDeviceStatus, error) {
	type rawDevice struct {
		ID            string  `json:"id"`
		Type          string  `json:"type"`
		Status        float64 `json:"status"`
		StatusMessage string  `json:"statusMessage"`
	}
	raw, err := getInternalJSON[[]rawDevice](ctx, c, pathInternalStatusDevices, false, true)
	if err != nil {
		return nil, err
	}
	out := make([]InternalDeviceStatus, 0, len(raw))
	for _, r := range raw {
		out = append(out, InternalDeviceStatus{
			ID:            strings.TrimSpace(r.ID),
			Type:          strings.TrimSpace(r.Type),
			Status:        r.Status,
			StatusMessage: strings.TrimSpace(r.StatusMessage),
		})
	}
	return out, nil
}

func (c *Client) getInternalCachedStatus(ctx context.Context) (*internalCachedStatus, map[string]error) {
	if cached, ok := c.statusCache.get(c.configCacheTTL); ok {
		return cloneCachedStatus(cached), nil
	}

	errs := make(map[string]error)
	res := &internalCachedStatus{}
	anyData := false

	// 1. /api/status/version
	type rawVersion struct {
		SWRevisions map[string]string `json:"swrevisions"`
	}
	if raw, err := getInternalJSON[rawVersion](ctx, c, pathInternalStatusVersion, false, true); err != nil {
		if !errors.Is(err, errOptionalEndpointSkipped) {
			errs["internal_version"] = err
		}
	} else {
		verMap := make(map[string]string, len(raw.SWRevisions))
		for comp, ver := range raw.SWRevisions {
			comp, ver = strings.TrimSpace(comp), strings.TrimSpace(ver)
			if comp != "" && ver != "" {
				verMap[comp] = ver
			}
		}
		if len(verMap) > 0 {
			res.FirmwareVersions = verMap
			anyData = true
		}
	}

	// 2. /api/status/network
	type rawNetEntry struct {
		Network struct {
			InterfaceMode string `json:"interface_mode"`
			Status        string `json:"status"`
		} `json:"network"`
	}
	if raw, err := getInternalJSON[map[string]rawNetEntry](ctx, c, pathInternalStatusNetwork, false, true); err != nil {
		if !errors.Is(err, errOptionalEndpointSkipped) {
			errs["internal_network"] = err
		}
	} else if len(raw) > 0 {
		ifs := make([]InternalNetworkInterface, 0, len(raw))
		for _, name := range sortedKeys(raw) {
			n := raw[name].Network
			ifs = append(ifs, InternalNetworkInterface{
				Name:      name,
				Mode:      strings.TrimSpace(n.InterfaceMode),
				Connected: strings.EqualFold(strings.TrimSpace(n.Status), "connected"),
			})
		}
		res.NetworkIfs = ifs
		anyData = true
	}

	// 3. /api/status/common
	type rawCommon struct {
		UpdateRunning *bool `json:"updateRunning"`
	}
	if raw, err := getInternalJSON[rawCommon](ctx, c, pathInternalStatusCommon, false, true); err != nil {
		if !errors.Is(err, errOptionalEndpointSkipped) {
			errs["internal_common"] = err
		}
	} else if raw.UpdateRunning != nil {
		res.UpdateRunning = raw.UpdateRunning
		anyData = true
	}

	if anyData {
		c.statusCache.set(res)
		return cloneCachedStatus(res), errs
	}
	return nil, errs
}

func cloneCachedStatus(s *internalCachedStatus) *internalCachedStatus {
	if s == nil {
		return nil
	}
	cp := &internalCachedStatus{}
	if len(s.FirmwareVersions) > 0 {
		cp.FirmwareVersions = make(map[string]string, len(s.FirmwareVersions))
		for k, v := range s.FirmwareVersions {
			cp.FirmwareVersions[k] = v
		}
	}
	if len(s.NetworkIfs) > 0 {
		cp.NetworkIfs = make([]InternalNetworkInterface, len(s.NetworkIfs))
		copy(cp.NetworkIfs, s.NetworkIfs)
	}
	if s.UpdateRunning != nil {
		v := *s.UpdateRunning
		cp.UpdateRunning = &v
	}
	return cp
}

func (c *Client) getInternalPowerUnitConfig(ctx context.Context) (*InternalPowerUnitConfig, error) {
	if cached, ok := c.powerUnitCache.get(c.configCacheTTL); ok {
		return clonePowerUnitConfig(cached), nil
	}

	type rawPowerUnit struct {
		BackupPower struct {
			BackupModeType *float64 `json:"DEVICE_MODE_BACKUPMODE_TYPE_U16"`
		} `json:"backuppower"`
		IsoWarning struct {
			WarningMode      *float64 `json:"ISO_MODE_WARNING_U16"`
			WarningThreshold *float64 `json:"ISO_RESISTANCE_WARNINGTHRESHOLD_F32"`
		} `json:"isowarning"`
		MPPT map[string]json.RawMessage `json:"mppt"`
	}
	raw, err := getInternalJSON[rawPowerUnit](ctx, c, pathInternalPowerUnit, true, true)
	if err != nil {
		return nil, err
	}

	out := &InternalPowerUnitConfig{
		BackupModeType:             raw.BackupPower.BackupModeType,
		InsulationWarningThreshold: raw.IsoWarning.WarningThreshold,
	}
	if raw.IsoWarning.WarningMode != nil {
		b := *raw.IsoWarning.WarningMode != 0
		out.InsulationWarningEnabled = &b
	}

	for _, key := range sortedKeys(raw.MPPT) {
		if !strings.HasPrefix(key, "mppt") {
			continue
		}
		modIdx := strings.TrimPrefix(key, "mppt")
		if modIdx == "" || strings.HasPrefix(modIdx, "_") {
			continue
		}
		var fields map[string]any
		if err := json.Unmarshal(raw.MPPT[key], &fields); err != nil || len(fields) == 0 {
			continue
		}
		padded := modIdx
		if len(padded) == 1 {
			padded = "0" + padded
		}
		mc := InternalMPPTConfig{Module: modIdx}
		hasField := false
		if v, ok := extractJSONFloat(fields, "PV_POWERACTIVE_CONNECTED_PEAK_MAX_"+padded+"_U32"); ok {
			mc.ConnectedPeakPowerW = &v
			hasField = true
		}
		if v, ok := extractJSONFloat(fields, "PV_MODE_DYNAMICPEAK_"+padded+"_U16"); ok {
			mc.DynamicPeakMode = &v
			hasField = true
		}
		if hasField {
			out.MPPTs = append(out.MPPTs, mc)
		}
	}

	c.powerUnitCache.set(out)
	return clonePowerUnitConfig(out), nil
}

func clonePowerUnitConfig(p *InternalPowerUnitConfig) *InternalPowerUnitConfig {
	if p == nil {
		return nil
	}
	cp := *p
	if len(p.MPPTs) > 0 {
		cp.MPPTs = make([]InternalMPPTConfig, len(p.MPPTs))
		copy(cp.MPPTs, p.MPPTs)
	}
	return &cp
}

func extractJSONFloat(m map[string]any, key string) (float64, bool) {
	v, ok := m[key]
	if !ok {
		return 0, false
	}
	f, ok := v.(float64)
	return f, ok
}

func (c *Client) getInternalCommands(ctx context.Context) (*InternalCommandStatus, map[string]error) {
	if cached, ok := c.cmdCache.get(c.configCacheTTL); ok {
		cp := *cached
		return &cp, nil
	}

	errs := make(map[string]error)
	st := InternalCommandStatus{}
	anyData := false

	// 1. GetCloudConnectionStatus
	type rawCloud struct {
		Success    bool `json:"success"`
		ResultData struct {
			MQTTConnected *bool `json:"mqttConnected"`
		} `json:"resultData"`
	}
	if raw, err := getInternalJSON[rawCloud](ctx, c, pathInternalCmdCloudStatus, true, true); err != nil {
		if !errors.Is(err, errOptionalEndpointSkipped) {
			errs["internal_cloud_status"] = err
		}
	} else if raw.Success && raw.ResultData.MQTTConnected != nil {
		st.CloudMQTTConnected = raw.ResultData.MQTTConnected
		anyData = true
	}

	// 2. GetNightPreservationLimit
	type rawNight struct {
		Success    bool `json:"success"`
		ResultData struct {
			SoCMinValue *float64 `json:"socMinValue"`
		} `json:"resultData"`
	}
	if raw, err := getInternalJSON[rawNight](ctx, c, pathInternalCmdNightLimit, true, true); err != nil {
		if !errors.Is(err, errOptionalEndpointSkipped) {
			errs["internal_night_preservation"] = err
		}
	} else if raw.Success && raw.ResultData.SoCMinValue != nil {
		ratio := *raw.ResultData.SoCMinValue / 100.0
		st.NightPreservationSoC = &ratio
		anyData = true
	}

	// 3. StandbyState
	type rawStandby struct {
		Success    bool `json:"success"`
		ResultData struct {
			Standby *bool `json:"standby"`
		} `json:"resultData"`
	}
	if raw, err := getInternalJSON[rawStandby](ctx, c, pathInternalCmdStandby, true, true); err != nil {
		if !errors.Is(err, errOptionalEndpointSkipped) {
			errs["internal_standby_state"] = err
		}
	} else if raw.Success && raw.ResultData.Standby != nil {
		st.InverterStandby = raw.ResultData.Standby
		anyData = true
	}

	if anyData {
		c.cmdCache.set(&st)
		cp := st
		return &cp, errs
	}
	return nil, errs
}
