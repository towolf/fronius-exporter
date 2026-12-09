package solarapi

// Envelope is the standard Fronius Solar API v1 JSON wrapper.
type Envelope[T any] struct {
	Head ResponseHead `json:"Head"`
	Body struct {
		Data T `json:"Data"`
	} `json:"Body"`
}

// ResponseHead carries status metadata returned on every Solar API response.
type ResponseHead struct {
	Status struct {
		Code        int    `json:"Code"`
		Reason      string `json:"Reason"`
		UserMessage string `json:"UserMessage"`
	} `json:"Status"`
	Timestamp string `json:"Timestamp"`
}

// ActiveDevice represents one active device entry from GetActiveDeviceInfo.cgi.
type ActiveDevice struct {
	DT     int    `json:"DT"`
	Serial string `json:"Serial"`
}

// ActiveDeviceInfo holds the System-scope map of connected devices.
type ActiveDeviceInfo struct {
	Inverter map[string]ActiveDevice `json:"Inverter"`
	Meter    map[string]ActiveDevice `json:"Meter"`
	Storage  map[string]ActiveDevice `json:"Storage"`
	Ohmpilot map[string]ActiveDevice `json:"Ohmpilot"`
}

// PowerFlowData represents Body.Data from GetPowerFlowRealtimeData.fcgi.
type PowerFlowData struct {
	Site      PowerFlowSite                `json:"Site"`
	Inverters map[string]PowerFlowInverter `json:"Inverters"`
	Version   string                       `json:"Version"`
}

// PowerFlowSite holds site-wide instantaneous power flows and energy ratios.
type PowerFlowSite struct {
	Mode               string   `json:"Mode"`
	MeterLocation      string   `json:"Meter_Location"`
	BackupMode         *bool    `json:"BackupMode"`
	BatteryStandby     *bool    `json:"BatteryStandby"`
	PowerGrid          *float64 `json:"P_Grid"`
	PowerLoad          *float64 `json:"P_Load"`
	PowerAkku          *float64 `json:"P_Akku"`
	PowerPV            *float64 `json:"P_PV"`
	RelAutonomy        *float64 `json:"rel_Autonomy"`
	RelSelfConsumption *float64 `json:"rel_SelfConsumption"`
	EnergyDay          *float64 `json:"E_Day"`
	EnergyYear         *float64 `json:"E_Year"`
	EnergyTotal        *float64 `json:"E_Total"`
}

// PowerFlowInverter holds per-inverter summary fields from GetPowerFlowRealtimeData.fcgi.
type PowerFlowInverter struct {
	DT          int      `json:"DT"`
	Power       *float64 `json:"P"`
	SOC         *float64 `json:"SOC"`
	BatteryMode string   `json:"Battery_Mode"`
	EnergyDay   *float64 `json:"E_Day"`
	EnergyYear  *float64 `json:"E_Year"`
	EnergyTotal *float64 `json:"E_Total"`
}

// DeviceDetails contains hardware identity metadata reported by Storage, Meter, and Ohmpilot APIs.
type DeviceDetails struct {
	Manufacturer string `json:"Manufacturer"`
	Model        string `json:"Model"`
	Serial       string `json:"Serial"`
	Hardware     string `json:"Hardware,omitempty"`
	Software     string `json:"Software,omitempty"`
}

// StorageDevice represents one entry in Body.Data from GetStorageRealtimeData.cgi?Scope=System.
type StorageDevice struct {
	Controller StorageController `json:"Controller"`
}

// StorageController contains BMS telemetry for an attached battery stack (e.g., BYD HVS+).
type StorageController struct {
	CapacityMaximum       *float64      `json:"Capacity_Maximum"`
	DesignedCapacity      *float64      `json:"DesignedCapacity"`
	StateOfChargeRelative *float64      `json:"StateOfCharge_Relative"`
	VoltageDC             *float64      `json:"Voltage_DC"`
	CurrentDC             *float64      `json:"Current_DC"`
	TemperatureCell       *float64      `json:"Temperature_Cell"`
	StatusBatteryCell     *float64      `json:"Status_BatteryCell"`
	Enable                *float64      `json:"Enable"`
	TimeStamp             *float64      `json:"TimeStamp"`
	Details               DeviceDetails `json:"Details"`
}

// Measurement represents a Solar API {Value, Unit} pair where Value may be null.
type Measurement struct {
	Value *float64 `json:"Value"`
	Unit  string   `json:"Unit"`
}

// InverterDeviceStatus holds Fronius status and error codes from CommonInverterData.
type InverterDeviceStatus struct {
	StatusCode    int    `json:"StatusCode"`
	ErrorCode     int    `json:"ErrorCode"`
	InverterState string `json:"InverterState"`
}

// InverterCommonData represents Body.Data from GetInverterRealtimeData.cgi (CommonInverterData).
type InverterCommonData struct {
	DeviceStatus InverterDeviceStatus `json:"DeviceStatus"`
	PAC          Measurement          `json:"PAC"`
	SAC          Measurement          `json:"SAC"`
	FAC          Measurement          `json:"FAC"`
	IAC          Measurement          `json:"IAC"`
	UAC          Measurement          `json:"UAC"`
	IDC          Measurement          `json:"IDC"`
	IDC2         Measurement          `json:"IDC_2"`
	IDC3         Measurement          `json:"IDC_3"`
	IDC4         Measurement          `json:"IDC_4"`
	UDC          Measurement          `json:"UDC"`
	UDC2         Measurement          `json:"UDC_2"`
	UDC3         Measurement          `json:"UDC_3"`
	UDC4         Measurement          `json:"UDC_4"`
	DayEnergy    Measurement          `json:"DAY_ENERGY"`
	YearEnergy   Measurement          `json:"YEAR_ENERGY"`
	TotalEnergy  Measurement          `json:"TOTAL_ENERGY"`
}

// Inverter3PData represents Body.Data from GetInverterRealtimeData.cgi (3PInverterData).
type Inverter3PData struct {
	IACL1 Measurement `json:"IAC_L1"`
	IACL2 Measurement `json:"IAC_L2"`
	IACL3 Measurement `json:"IAC_L3"`
	UACL1 Measurement `json:"UAC_L1"`
	UACL2 Measurement `json:"UAC_L2"`
	UACL3 Measurement `json:"UAC_L3"`
}

// MeterDevice represents one entry in Body.Data from GetMeterRealtimeData.cgi?Scope=System.
type MeterDevice struct {
	Details                        DeviceDetails `json:"Details"`
	Enable                         *float64      `json:"Enable"`
	Visible                        *float64      `json:"Visible"`
	MeterLocationCurrent           *float64      `json:"Meter_Location_Current"`
	FrequencyPhaseAverage          *float64      `json:"Frequency_Phase_Average"`
	CurrentACSum                   *float64      `json:"Current_AC_Sum"`
	CurrentACPhase1                *float64      `json:"Current_AC_Phase_1"`
	CurrentACPhase2                *float64      `json:"Current_AC_Phase_2"`
	CurrentACPhase3                *float64      `json:"Current_AC_Phase_3"`
	VoltageACPhase1                *float64      `json:"Voltage_AC_Phase_1"`
	VoltageACPhase2                *float64      `json:"Voltage_AC_Phase_2"`
	VoltageACPhase3                *float64      `json:"Voltage_AC_Phase_3"`
	VoltageACPhaseToPhase12        *float64      `json:"Voltage_AC_PhaseToPhase_12"`
	VoltageACPhaseToPhase23        *float64      `json:"Voltage_AC_PhaseToPhase_23"`
	VoltageACPhaseToPhase31        *float64      `json:"Voltage_AC_PhaseToPhase_31"`
	PowerRealPSum                  *float64      `json:"PowerReal_P_Sum"`
	PowerRealPPhase1               *float64      `json:"PowerReal_P_Phase_1"`
	PowerRealPPhase2               *float64      `json:"PowerReal_P_Phase_2"`
	PowerRealPPhase3               *float64      `json:"PowerReal_P_Phase_3"`
	PowerApparentSSum              *float64      `json:"PowerApparent_S_Sum"`
	PowerApparentSPhase1           *float64      `json:"PowerApparent_S_Phase_1"`
	PowerApparentSPhase2           *float64      `json:"PowerApparent_S_Phase_2"`
	PowerApparentSPhase3           *float64      `json:"PowerApparent_S_Phase_3"`
	PowerReactiveQSum              *float64      `json:"PowerReactive_Q_Sum"`
	PowerReactiveQPhase1           *float64      `json:"PowerReactive_Q_Phase_1"`
	PowerReactiveQPhase2           *float64      `json:"PowerReactive_Q_Phase_2"`
	PowerReactiveQPhase3           *float64      `json:"PowerReactive_Q_Phase_3"`
	PowerFactorSum                 *float64      `json:"PowerFactor_Sum"`
	PowerFactorPhase1              *float64      `json:"PowerFactor_Phase_1"`
	PowerFactorPhase2              *float64      `json:"PowerFactor_Phase_2"`
	PowerFactorPhase3              *float64      `json:"PowerFactor_Phase_3"`
	EnergyRealWACSumConsumed       *float64      `json:"EnergyReal_WAC_Sum_Consumed"`
	EnergyRealWACSumProduced       *float64      `json:"EnergyReal_WAC_Sum_Produced"`
	EnergyReactiveVArACSumConsumed *float64      `json:"EnergyReactive_VArAC_Sum_Consumed"`
	EnergyReactiveVArACSumProduced *float64      `json:"EnergyReactive_VArAC_Sum_Produced"`
}

// OhmPilotDevice represents one entry in Body.Data from GetOhmPilotRealtimeData.cgi?Scope=System.
type OhmPilotDevice struct {
	Details                  DeviceDetails `json:"Details"`
	CodeOfState              *float64      `json:"CodeOfState"`
	CodeOfError              *float64      `json:"CodeOfError"`
	PowerRealPACSum          *float64      `json:"PowerReal_PAC_Sum"`
	EnergyRealWACSumConsumed *float64      `json:"EnergyReal_WAC_Sum_Consumed"`
	TemperatureChannel1      *float64      `json:"Temperature_Channel_1"`
	TemperatureChannel2      *float64      `json:"Temperature_Channel_2"`
}

// ScrapeOptions controls which Solar API v1 endpoints to query during a scrape.
type ScrapeOptions struct {
	// IncludeInverter3P requests 3PInverterData (L1/L2/L3 AC V/A) in addition to CommonInverterData.
	// Typically enabled only when Modbus TCP is disabled or unavailable.
	IncludeInverter3P bool
	// CacheMeters caches GetMeterRealtimeData.cgi for ConfigCacheTTL when Modbus already
	// provides live Smart Meter telemetry (leaving only static Meter_Location_Current).
	CacheMeters bool
	// CacheStorage caches GetStorageRealtimeData.cgi for ConfigCacheTTL when Modbus and
	// /components/readable already provide live BYD BMS telemetry (leaving only static
	// metadata like model/serial and DesignedCapacity).
	CacheStorage bool
}

// Snapshot holds the combined result of a Solar API v1 scrape.
type Snapshot struct {
	PowerFlow      *PowerFlowData
	Storage        map[string]StorageDevice
	InverterCommon map[string]InverterCommonData
	Inverter3P     map[string]Inverter3PData
	Meters         map[string]MeterDevice
	OhmPilots      map[string]OhmPilotDevice
	Errors         map[string]error
}

// AnySuccess returns true if at least one Solar API endpoint succeeded.
func (s *Snapshot) AnySuccess() bool {
	if s == nil {
		return false
	}
	return s.PowerFlow != nil ||
		len(s.Storage) > 0 ||
		len(s.InverterCommon) > 0 ||
		len(s.Meters) > 0 ||
		len(s.OhmPilots) > 0
}
