package solarapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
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
	Module               string   // "1", "2", ...
	ConnectedPeakPowerW  *float64 // PV_POWERACTIVE_CONNECTED_PEAK_MAX_0N_U32 (Wp)
	DynamicPeakMode      *float64 // PV_MODE_DYNAMICPEAK_0N_U16 (0=off, 1=on, 2=on_mlsd)
}

// InternalPowerUnitConfig holds high-value settings from /api/config/powerunit.
type InternalPowerUnitConfig struct {
	MPPTs                       []InternalMPPTConfig
	BackupModeType              *float64 // DEVICE_MODE_BACKUPMODE_TYPE_U16 (0=Off, 1=FullBackup, 2=PvPoint, 3=PvPointComfort, 4=BackupSupport)
	InsulationWarningThreshold  *float64 // ISO_RESISTANCE_WARNINGTHRESHOLD_F32 (Ohms)
	InsulationWarningEnabled    *bool    // ISO_MODE_WARNING_U16 != 0
}

// InternalCommandStatus holds operational states from authenticated /api/commands/* endpoints.
type InternalCommandStatus struct {
	CloudMQTTConnected       *bool    // GetCloudConnectionStatus.resultData.mqttConnected
	NightPreservationSoC     *float64 // GetNightPreservationLimit.resultData.socMinValue / 100 (0..1)
	InverterStandby          *bool    // StandbyState.resultData.standby
}

type internalCachedStatus struct {
	FirmwareVersions map[string]string
	NetworkIfs       []InternalNetworkInterface
	UpdateRunning    *bool
}

type internalCachedCommands struct {
	Status InternalCommandStatus
}

func (c *Client) fetchInternalDevices(ctx context.Context) ([]InternalDeviceStatus, error) {
	body, statusCode, err := c.doGet(ctx, pathInternalStatusDevices)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusNotFound || statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		return nil, errOptionalEndpointSkipped
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: unexpected HTTP status %d", pathInternalStatusDevices, statusCode)
	}
	var raw []struct {
		ID            string  `json:"id"`
		Type          string  `json:"type"`
		Status        float64 `json:"status"`
		StatusMessage string  `json:"statusMessage"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode %s: %w", pathInternalStatusDevices, err)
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
	c.statusMu.Lock()
	if c.statusCached != nil && time.Since(c.statusAt) < c.configCacheTTL {
		cp := cloneCachedStatus(c.statusCached)
		c.statusMu.Unlock()
		return cp, nil
	}
	c.statusMu.Unlock()

	var (
		verMap   map[string]string
		verErr   error
		netIfs   []InternalNetworkInterface
		netErr   error
		updRun   *bool
		comErr   error
		wg       sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		verMap, verErr = c.fetchInternalVersion(ctx)
	}()
	go func() {
		defer wg.Done()
		netIfs, netErr = c.fetchInternalNetwork(ctx)
	}()
	go func() {
		defer wg.Done()
		updRun, comErr = c.fetchInternalCommonStatus(ctx)
	}()
	wg.Wait()

	errs := make(map[string]error)
	res := &internalCachedStatus{}
	anyData := false

	if verErr != nil {
		if !errors.Is(verErr, errOptionalEndpointSkipped) {
			errs["internal_version"] = verErr
		}
	} else if len(verMap) > 0 {
		res.FirmwareVersions = verMap
		anyData = true
	}

	if netErr != nil {
		if !errors.Is(netErr, errOptionalEndpointSkipped) {
			errs["internal_network"] = netErr
		}
	} else if len(netIfs) > 0 {
		res.NetworkIfs = netIfs
		anyData = true
	}

	if comErr != nil {
		if !errors.Is(comErr, errOptionalEndpointSkipped) {
			errs["internal_common"] = comErr
		}
	} else if updRun != nil {
		res.UpdateRunning = updRun
		anyData = true
	}

	if anyData {
		c.statusMu.Lock()
		c.statusCached = res
		c.statusAt = time.Now()
		c.statusMu.Unlock()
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

func (c *Client) fetchInternalVersion(ctx context.Context) (map[string]string, error) {
	body, statusCode, err := c.doGet(ctx, pathInternalStatusVersion)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusNotFound || statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		return nil, errOptionalEndpointSkipped
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: unexpected HTTP status %d", pathInternalStatusVersion, statusCode)
	}
	var raw struct {
		SWRevisions map[string]string `json:"swrevisions"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode %s: %w", pathInternalStatusVersion, err)
	}
	out := make(map[string]string, len(raw.SWRevisions))
	for comp, ver := range raw.SWRevisions {
		comp = strings.TrimSpace(comp)
		ver = strings.TrimSpace(ver)
		if comp != "" && ver != "" {
			out[comp] = ver
		}
	}
	return out, nil
}

func (c *Client) fetchInternalNetwork(ctx context.Context) ([]InternalNetworkInterface, error) {
	body, statusCode, err := c.doGet(ctx, pathInternalStatusNetwork)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusNotFound || statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		return nil, errOptionalEndpointSkipped
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: unexpected HTTP status %d", pathInternalStatusNetwork, statusCode)
	}
	var raw map[string]struct {
		Network struct {
			InterfaceMode string `json:"interface_mode"`
			Status        string `json:"status"`
		} `json:"network"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode %s: %w", pathInternalStatusNetwork, err)
	}
	out := make([]InternalNetworkInterface, 0, len(raw))
	for _, name := range sortedKeys(raw) {
		entry := raw[name]
		out = append(out, InternalNetworkInterface{
			Name:      name,
			Mode:      strings.TrimSpace(entry.Network.InterfaceMode),
			Connected: strings.EqualFold(strings.TrimSpace(entry.Network.Status), "connected"),
		})
	}
	return out, nil
}

func (c *Client) fetchInternalCommonStatus(ctx context.Context) (*bool, error) {
	body, statusCode, err := c.doGet(ctx, pathInternalStatusCommon)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusNotFound || statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		return nil, errOptionalEndpointSkipped
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: unexpected HTTP status %d", pathInternalStatusCommon, statusCode)
	}
	var raw struct {
		UpdateRunning *bool `json:"updateRunning"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode %s: %w", pathInternalStatusCommon, err)
	}
	return raw.UpdateRunning, nil
}

func (c *Client) getInternalPowerUnitConfig(ctx context.Context) (*InternalPowerUnitConfig, error) {
	c.powerUnitMu.Lock()
	if c.powerUnit != nil && time.Since(c.powerUnitAt) < c.configCacheTTL {
		cp := clonePowerUnitConfig(c.powerUnit)
		c.powerUnitMu.Unlock()
		return cp, nil
	}
	c.powerUnitMu.Unlock()

	cfg, err := c.fetchInternalPowerUnitConfig(ctx)
	if err != nil {
		return nil, err
	}

	c.powerUnitMu.Lock()
	c.powerUnit = cfg
	c.powerUnitAt = time.Now()
	c.powerUnitMu.Unlock()
	return clonePowerUnitConfig(cfg), nil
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

func (c *Client) fetchInternalPowerUnitConfig(ctx context.Context) (*InternalPowerUnitConfig, error) {
	body, statusCode, err := c.doGetDigest(ctx, pathInternalPowerUnit)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusNotFound || statusCode == http.StatusForbidden {
		return nil, errOptionalEndpointSkipped
	}
	if statusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("%s: %w", pathInternalPowerUnit, ErrInternalAPIUnauthorized)
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: unexpected HTTP status %d", pathInternalPowerUnit, statusCode)
	}

	var raw struct {
		BackupPower struct {
			BackupModeType *float64 `json:"DEVICE_MODE_BACKUPMODE_TYPE_U16"`
		} `json:"backuppower"`
		IsoWarning struct {
			WarningMode      *float64 `json:"ISO_MODE_WARNING_U16"`
			WarningThreshold *float64 `json:"ISO_RESISTANCE_WARNINGTHRESHOLD_F32"`
		} `json:"isowarning"`
		MPPT map[string]json.RawMessage `json:"mppt"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode %s: %w", pathInternalPowerUnit, err)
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

	return out, nil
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
	c.cmdMu.Lock()
	if c.cmdCached != nil && time.Since(c.cmdAt) < c.configCacheTTL {
		st := c.cmdCached.Status
		c.cmdMu.Unlock()
		return &st, nil
	}
	c.cmdMu.Unlock()

	var (
		mqttConn *bool
		cloudErr error
		nightSoC *float64
		nightErr error
		standby  *bool
		stbyErr  error
		wg       sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		mqttConn, cloudErr = c.fetchInternalCloudStatus(ctx)
	}()
	go func() {
		defer wg.Done()
		nightSoC, nightErr = c.fetchInternalNightPreservationLimit(ctx)
	}()
	go func() {
		defer wg.Done()
		standby, stbyErr = c.fetchInternalStandbyState(ctx)
	}()
	wg.Wait()

	errs := make(map[string]error)
	st := InternalCommandStatus{}
	anyData := false

	if cloudErr != nil {
		if !errors.Is(cloudErr, errOptionalEndpointSkipped) {
			errs["internal_cloud_status"] = cloudErr
		}
	} else if mqttConn != nil {
		st.CloudMQTTConnected = mqttConn
		anyData = true
	}

	if nightErr != nil {
		if !errors.Is(nightErr, errOptionalEndpointSkipped) {
			errs["internal_night_preservation"] = nightErr
		}
	} else if nightSoC != nil {
		st.NightPreservationSoC = nightSoC
		anyData = true
	}

	if stbyErr != nil {
		if !errors.Is(stbyErr, errOptionalEndpointSkipped) {
			errs["internal_standby_state"] = stbyErr
		}
	} else if standby != nil {
		st.InverterStandby = standby
		anyData = true
	}

	if anyData {
		c.cmdMu.Lock()
		c.cmdCached = &internalCachedCommands{Status: st}
		c.cmdAt = time.Now()
		c.cmdMu.Unlock()
		cp := st
		return &cp, errs
	}
	return nil, errs
}

func (c *Client) fetchInternalCloudStatus(ctx context.Context) (*bool, error) {
	body, statusCode, err := c.doGetDigest(ctx, pathInternalCmdCloudStatus)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusNotFound || statusCode == http.StatusForbidden {
		return nil, errOptionalEndpointSkipped
	}
	if statusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("%s: %w", pathInternalCmdCloudStatus, ErrInternalAPIUnauthorized)
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: unexpected HTTP status %d", pathInternalCmdCloudStatus, statusCode)
	}
	var raw struct {
		Success    bool `json:"success"`
		ResultData struct {
			MQTTConnected *bool `json:"mqttConnected"`
		} `json:"resultData"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode %s: %w", pathInternalCmdCloudStatus, err)
	}
	if !raw.Success {
		return nil, nil
	}
	return raw.ResultData.MQTTConnected, nil
}

func (c *Client) fetchInternalNightPreservationLimit(ctx context.Context) (*float64, error) {
	body, statusCode, err := c.doGetDigest(ctx, pathInternalCmdNightLimit)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusNotFound || statusCode == http.StatusForbidden {
		return nil, errOptionalEndpointSkipped
	}
	if statusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("%s: %w", pathInternalCmdNightLimit, ErrInternalAPIUnauthorized)
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: unexpected HTTP status %d", pathInternalCmdNightLimit, statusCode)
	}
	var raw struct {
		Success    bool `json:"success"`
		ResultData struct {
			SoCMinValue *float64 `json:"socMinValue"`
		} `json:"resultData"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode %s: %w", pathInternalCmdNightLimit, err)
	}
	if !raw.Success || raw.ResultData.SoCMinValue == nil {
		return nil, nil
	}
	ratio := *raw.ResultData.SoCMinValue / 100.0
	return &ratio, nil
}

func (c *Client) fetchInternalStandbyState(ctx context.Context) (*bool, error) {
	body, statusCode, err := c.doGetDigest(ctx, pathInternalCmdStandby)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusNotFound || statusCode == http.StatusForbidden {
		return nil, errOptionalEndpointSkipped
	}
	if statusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("%s: %w", pathInternalCmdStandby, ErrInternalAPIUnauthorized)
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: unexpected HTTP status %d", pathInternalCmdStandby, statusCode)
	}
	var raw struct {
		Success    bool `json:"success"`
		ResultData struct {
			Standby *bool `json:"standby"`
		} `json:"resultData"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode %s: %w", pathInternalCmdStandby, err)
	}
	if !raw.Success {
		return nil, nil
	}
	return raw.ResultData.Standby, nil
}
