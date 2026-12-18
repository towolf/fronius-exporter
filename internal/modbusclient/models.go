package modbusclient

import "fmt"

// CommonModel holds SunSpec Model 1 (Common) identification fields.
type CommonModel struct {
	Manufacturer  string
	Model         string
	Options       string
	Version       string
	SerialNumber  string
	DeviceAddress uint16
}

// InverterModel holds unified AC/DC telemetry parsed from SunSpec Models 101-103 (int+SF)
// or 111-113 (float). Nil pointer fields indicate the inverter reported "Not Implemented" / NaN.
type InverterModel struct {
	ModelID uint16

	CurrentTotal *float64
	CurrentL1    *float64
	CurrentL2    *float64
	CurrentL3    *float64

	VoltageL1L2 *float64
	VoltageL2L3 *float64
	VoltageL3L1 *float64
	VoltageL1N  *float64
	VoltageL2N  *float64
	VoltageL3N  *float64

	PowerActive   *float64
	Frequency     *float64
	PowerApparent *float64
	PowerReactive *float64
	PowerFactor   *float64 // Normalized to [-1, 1]
	EnergyTotalWh *float64

	DCCurrent *float64
	DCVoltage *float64
	DCPower   *float64

	TempCabinet     *float64
	TempHeatsink    *float64
	TempTransformer *float64
	TempOther       *float64

	State       *uint16
	VendorState *uint16
	Event1      *uint32
	Event2      *uint32
	VendorEvt1  *uint32
	VendorEvt2  *uint32
	VendorEvt3  *uint32
	VendorEvt4  *uint32
}

// NameplateModel holds SunSpec Model 120 continuous nameplate ratings.
type NameplateModel struct {
	DERType         *uint16
	MaxActiveW      *float64
	MaxApparentVA   *float64
	MaxCurrentA     *float64
	StorageEnergyWh *float64
	StorageAh       *float64
	MaxChargeW      *float64
	MaxDischargeW   *float64
}

// ExtendedStatusModel holds SunSpec Model 122 extended measurements and status.
type ExtendedStatusModel struct {
	PVConn               *uint16
	StorConn             *uint16
	ECPConn              *uint16
	ActiveEnergyWh       *float64 // 64-bit accumulator (acc64)
	ApparentEnergyVAh    *float64
	ReactivePowerAvail   *float64
	ActivePowerAvail     *float64
	ActiveControlFlags   *uint32
	TimeSource           string   // TmSrc (e.g., "RTC")
	TimestampUnix        *int64   // Tms converted from 2000-01-01 UTC epoch to Unix epoch seconds
	InsulationResistance *float64 // Ohms
}

// ControlsModel holds SunSpec Model 123 immediate inverter control state.
type ControlsModel struct {
	GridConnected           *uint16
	ActivePowerLimPct       *float64 // Normalized to 0..1 ratio
	ActivePowerLimRvrtSec   *uint16
	ActivePowerLimEna       *uint16
	OutPFSet                *float64 // cos(phi) in [-1, 1]
	OutPFSetRvrtSec         *uint16
	OutPFSetEna             *uint16
	ReactivePowerLimPct     *float64 // VArMaxPct normalized to [-1, 1] ratio
	ReactivePowerLimRvrtSec *uint16
	ReactivePowerLimMod     *uint16
	ReactivePowerLimEna     *uint16
}

// StorageModel holds SunSpec Model 124 basic storage control & status (e.g., BYD HVS+).
type StorageModel struct {
	MaxChargePowerW     *float64
	ChargeRampRate      *float64
	DischargeRampRate   *float64
	ControlMode         *uint16
	MaxChargeApparentVA *float64
	MinReserveRatio     *float64 // 0..1
	StateOfChargeRatio  *float64 // 0..1
	AvailableStorageAh  *float64
	InternalVoltageV    *float64
	ChargeStatus        *uint16  // 1=Off,2=Empty,3=Discharging,4=Charging,5=Full,6=Holding,7=Testing
	DischargeRateRatio  *float64 // fraction of WChaMax (can be negative on Fronius for forced charge)
	ChargeRateRatio     *float64 // fraction of WChaMax
	RateRevertSec       *uint16  // InOutWRte_RvrtTms (0=no timeout)
	GridChargingEnabled *uint16  // ChaGriSet: 0=PV only, 1=Grid allowed
}

// MPPTModule holds one repeating channel block from SunSpec Model 160.
// On a Fronius GEN24 Plus with storage, modules 1 & 2 are PV strings and modules 3 & 4
// are DC battery charge and discharge channels.
type MPPTModule struct {
	Index       int // 1-based position in Model 160
	ID          uint16
	IDStr       string
	CurrentA    *float64
	VoltageV    *float64
	PowerW      *float64
	EnergyWh    *float64
	Timestamp   *uint32
	Temperature *float64
	State       *uint16
	Events      *uint32
}

// MPPTModel holds SunSpec Model 160 (Multiple MPPT Inverter Extension).
type MPPTModel struct {
	GlobalEvents *uint32
	Modules      []MPPTModule
}

// MeterModel holds unified Smart Meter telemetry parsed from SunSpec Models 201-204 (int+SF)
// or 211-214 (float). Positive active power indicates grid import; negative indicates export.
type MeterModel struct {
	ModelID uint16

	CurrentTotal *float64
	CurrentL1    *float64
	CurrentL2    *float64
	CurrentL3    *float64

	VoltageLNAvg *float64
	VoltageL1N   *float64
	VoltageL2N   *float64
	VoltageL3N   *float64

	VoltageLLAvg *float64
	VoltageL1L2  *float64
	VoltageL2L3  *float64
	VoltageL3L1  *float64

	Frequency *float64

	PowerActiveTotal *float64
	PowerActiveL1    *float64
	PowerActiveL2    *float64
	PowerActiveL3    *float64

	PowerApparentTotal *float64
	PowerApparentL1    *float64
	PowerApparentL2    *float64
	PowerApparentL3    *float64

	PowerReactiveTotal *float64
	PowerReactiveL1    *float64
	PowerReactiveL2    *float64
	PowerReactiveL3    *float64

	PowerFactorTotal *float64
	PowerFactorL1    *float64
	PowerFactorL2    *float64
	PowerFactorL3    *float64

	EnergyExportWh   *float64
	EnergyExportWhL1 *float64
	EnergyExportWhL2 *float64
	EnergyExportWhL3 *float64

	EnergyImportWh   *float64
	EnergyImportWhL1 *float64
	EnergyImportWhL2 *float64
	EnergyImportWhL3 *float64

	EnergyExportVAh *float64
	EnergyImportVAh *float64

	EnergyReactiveImpQ1 *float64
	EnergyReactiveImpQ2 *float64
	EnergyReactiveExpQ3 *float64
	EnergyReactiveExpQ4 *float64

	Events *uint32
}

// InverterData aggregates all SunSpec models read from the inverter unit ID.
type InverterData struct {
	UnitID         uint8
	Common         *CommonModel
	Inverter       *InverterModel
	Nameplate      *NameplateModel
	ExtendedStatus *ExtendedStatusModel
	Controls       *ControlsModel
	Storage        *StorageModel
	MPPT           *MPPTModel
}

// MeterData aggregates SunSpec models read from a Smart Meter unit ID.
type MeterData struct {
	UnitID uint8
	Common *CommonModel
	Meter  *MeterModel
}

// Snapshot holds a full Modbus scrape across the inverter and any discovered Smart Meters.
type Snapshot struct {
	Inverter    *InverterData
	InverterErr error
	Meters      []MeterData
	MeterErrors map[uint8]error
}

// ParseCommonModel decodes SunSpec Model 1 from a full block slice ([0]=ID, [1]=L, [2..]=data).
func ParseCommonModel(regs []uint16) (*CommonModel, error) {
	if len(regs) < 66 {
		return nil, fmt.Errorf("model 1 too short: %d registers", len(regs))
	}
	m := &CommonModel{
		Manufacturer: sunSpecString(regs[2:18]),
		Model:        sunSpecString(regs[18:34]),
		Options:      sunSpecString(regs[34:42]),
		Version:      sunSpecString(regs[42:50]),
		SerialNumber: sunSpecString(regs[50:66]),
	}
	if len(regs) > 66 {
		if da, ok := sunSpecUint16(regs, 66); ok {
			m.DeviceAddress = da
		}
	}
	return m, nil
}

// ParseInverterFloatModel decodes SunSpec Models 111, 112, 113 (float32 inverter models).
func ParseInverterFloatModel(regs []uint16) (*InverterModel, error) {
	if len(regs) < 62 {
		return nil, fmt.Errorf("model %d too short: %d registers (need 62)", regs[0], len(regs))
	}
	return &InverterModel{
		ModelID:         regs[0],
		CurrentTotal:    sunSpecFloat32(regs, 2),
		CurrentL1:       sunSpecFloat32(regs, 4),
		CurrentL2:       sunSpecFloat32(regs, 6),
		CurrentL3:       sunSpecFloat32(regs, 8),
		VoltageL1L2:     sunSpecFloat32(regs, 10),
		VoltageL2L3:     sunSpecFloat32(regs, 12),
		VoltageL3L1:     sunSpecFloat32(regs, 14),
		VoltageL1N:      sunSpecFloat32(regs, 16),
		VoltageL2N:      sunSpecFloat32(regs, 18),
		VoltageL3N:      sunSpecFloat32(regs, 20),
		PowerActive:     sunSpecFloat32(regs, 22),
		Frequency:       sunSpecFloat32(regs, 24),
		PowerApparent:   sunSpecFloat32(regs, 26),
		PowerReactive:   sunSpecFloat32(regs, 28),
		PowerFactor:     percentToRatio(sunSpecFloat32(regs, 30)),
		EnergyTotalWh:   sunSpecFloat32(regs, 32),
		DCCurrent:       sunSpecFloat32(regs, 34),
		DCVoltage:       sunSpecFloat32(regs, 36),
		DCPower:         sunSpecFloat32(regs, 38),
		TempCabinet:     sunSpecFloat32(regs, 40),
		TempHeatsink:    sunSpecFloat32(regs, 42),
		TempTransformer: sunSpecFloat32(regs, 44),
		TempOther:       sunSpecFloat32(regs, 46),
		State:           sunSpecEnum16(regs, 48),
		VendorState:     sunSpecEnum16(regs, 49),
		Event1:          sunSpecBitfield32(regs, 50),
		Event2:          sunSpecBitfield32(regs, 52),
		VendorEvt1:      sunSpecBitfield32(regs, 54),
		VendorEvt2:      sunSpecBitfield32(regs, 56),
		VendorEvt3:      sunSpecBitfield32(regs, 58),
		VendorEvt4:      sunSpecBitfield32(regs, 60),
	}, nil
}

// ParseInverterIntModel decodes SunSpec Models 101, 102, 103 (int+SF inverter models).
func ParseInverterIntModel(regs []uint16) (*InverterModel, error) {
	if len(regs) < 52 {
		return nil, fmt.Errorf("model %d too short: %d registers (need 52)", regs[0], len(regs))
	}
	aSF, aSFOK := sunSpecSF(regs, 6)
	vSF, vSFOK := sunSpecSF(regs, 13)
	wSF, wSFOK := sunSpecSF(regs, 15)
	hzSF, hzSFOK := sunSpecSF(regs, 17)
	vaSF, vaSFOK := sunSpecSF(regs, 19)
	varSF, varSFOK := sunSpecSF(regs, 21)
	pfSF, pfSFOK := sunSpecSF(regs, 23)
	whSF, whSFOK := sunSpecSF(regs, 26)
	dcaSF, dcaSFOK := sunSpecSF(regs, 28)
	dcvSF, dcvSFOK := sunSpecSF(regs, 30)
	dcwSF, dcwSFOK := sunSpecSF(regs, 32)
	tmpSF, tmpSFOK := sunSpecSF(regs, 37)

	return &InverterModel{
		ModelID:         regs[0],
		CurrentTotal:    sunSpecUint16Scaled(regs, 2, aSF, aSFOK),
		CurrentL1:       sunSpecUint16Scaled(regs, 3, aSF, aSFOK),
		CurrentL2:       sunSpecUint16Scaled(regs, 4, aSF, aSFOK),
		CurrentL3:       sunSpecUint16Scaled(regs, 5, aSF, aSFOK),
		VoltageL1L2:     sunSpecUint16Scaled(regs, 7, vSF, vSFOK),
		VoltageL2L3:     sunSpecUint16Scaled(regs, 8, vSF, vSFOK),
		VoltageL3L1:     sunSpecUint16Scaled(regs, 9, vSF, vSFOK),
		VoltageL1N:      sunSpecUint16Scaled(regs, 10, vSF, vSFOK),
		VoltageL2N:      sunSpecUint16Scaled(regs, 11, vSF, vSFOK),
		VoltageL3N:      sunSpecUint16Scaled(regs, 12, vSF, vSFOK),
		PowerActive:     sunSpecInt16Scaled(regs, 14, wSF, wSFOK),
		Frequency:       sunSpecUint16Scaled(regs, 16, hzSF, hzSFOK),
		PowerApparent:   sunSpecInt16Scaled(regs, 18, vaSF, vaSFOK),
		PowerReactive:   sunSpecInt16Scaled(regs, 20, varSF, varSFOK),
		PowerFactor:     normalizePowerFactor(sunSpecInt16Scaled(regs, 22, pfSF, pfSFOK)),
		EnergyTotalWh:   sunSpecAcc32Scaled(regs, 24, whSF, whSFOK),
		DCCurrent:       sunSpecUint16Scaled(regs, 27, dcaSF, dcaSFOK),
		DCVoltage:       sunSpecUint16Scaled(regs, 29, dcvSF, dcvSFOK),
		DCPower:         sunSpecInt16Scaled(regs, 31, dcwSF, dcwSFOK),
		TempCabinet:     sunSpecInt16Scaled(regs, 33, tmpSF, tmpSFOK),
		TempHeatsink:    sunSpecInt16Scaled(regs, 34, tmpSF, tmpSFOK),
		TempTransformer: sunSpecInt16Scaled(regs, 35, tmpSF, tmpSFOK),
		TempOther:       sunSpecInt16Scaled(regs, 36, tmpSF, tmpSFOK),
		State:           sunSpecEnum16(regs, 38),
		VendorState:     sunSpecEnum16(regs, 39),
		Event1:          sunSpecBitfield32(regs, 40),
		Event2:          sunSpecBitfield32(regs, 42),
		VendorEvt1:      sunSpecBitfield32(regs, 44),
		VendorEvt2:      sunSpecBitfield32(regs, 46),
		VendorEvt3:      sunSpecBitfield32(regs, 48),
		VendorEvt4:      sunSpecBitfield32(regs, 50),
	}, nil
}

// ParseNameplateModel decodes SunSpec Model 120.
func ParseNameplateModel(regs []uint16) (*NameplateModel, error) {
	if len(regs) < 28 {
		return nil, fmt.Errorf("model 120 too short: %d registers (need 28)", len(regs))
	}
	wSF, wSFOK := sunSpecSF(regs, 4)
	vaSF, vaSFOK := sunSpecSF(regs, 6)
	aSF, aSFOK := sunSpecSF(regs, 13)
	whSF, whSFOK := sunSpecSF(regs, 20)
	ahSF, ahSFOK := sunSpecSF(regs, 22)
	chaSF, chaSFOK := sunSpecSF(regs, 24)
	disSF, disSFOK := sunSpecSF(regs, 26)

	return &NameplateModel{
		DERType:         sunSpecEnum16(regs, 2),
		MaxActiveW:      sunSpecUint16Scaled(regs, 3, wSF, wSFOK),
		MaxApparentVA:   sunSpecUint16Scaled(regs, 5, vaSF, vaSFOK),
		MaxCurrentA:     sunSpecUint16Scaled(regs, 12, aSF, aSFOK),
		StorageEnergyWh: sunSpecUint16Scaled(regs, 19, whSF, whSFOK),
		StorageAh:       sunSpecUint16Scaled(regs, 21, ahSF, ahSFOK),
		MaxChargeW:      sunSpecUint16Scaled(regs, 23, chaSF, chaSFOK),
		MaxDischargeW:   sunSpecUint16Scaled(regs, 25, disSF, disSFOK),
	}, nil
}

// ParseExtendedStatusModel decodes SunSpec Model 122.
func ParseExtendedStatusModel(regs []uint16) (*ExtendedStatusModel, error) {
	if len(regs) < 46 {
		return nil, fmt.Errorf("model 122 too short: %d registers (need 46)", len(regs))
	}
	varSF, varSFOK := sunSpecSF(regs, 30)
	wSF, wSFOK := sunSpecSF(regs, 32)
	risSF, risSFOK := sunSpecSF(regs, 45)

	return &ExtendedStatusModel{
		PVConn:               sunSpecBitfield16(regs, 2),
		StorConn:             sunSpecBitfield16(regs, 3),
		ECPConn:              sunSpecBitfield16(regs, 4),
		ActiveEnergyWh:       sunSpecAcc64(regs, 5),
		ApparentEnergyVAh:    sunSpecAcc64(regs, 9),
		ReactivePowerAvail:   sunSpecInt16Scaled(regs, 29, varSF, varSFOK),
		ActivePowerAvail:     sunSpecUint16Scaled(regs, 31, wSF, wSFOK),
		ActiveControlFlags:   sunSpecBitfield32(regs, 35),
		TimeSource:           sunSpecString(regs[37:41]),
		TimestampUnix:        sunSpecTimestampUnix(regs, 41),
		InsulationResistance: sunSpecUint16Scaled(regs, 44, risSF, risSFOK),
	}, nil
}

// ParseControlsModel decodes SunSpec Model 123.
func ParseControlsModel(regs []uint16) (*ControlsModel, error) {
	if len(regs) < 26 {
		return nil, fmt.Errorf("model 123 too short: %d registers (need 26)", len(regs))
	}
	limSF, limSFOK := sunSpecSF(regs, 23)
	pfSF, pfSFOK := sunSpecSF(regs, 24)
	varSF, varSFOK := sunSpecSF(regs, 25)

	return &ControlsModel{
		GridConnected:           sunSpecEnum16(regs, 4),
		ActivePowerLimPct:       percentToRatio(sunSpecUint16Scaled(regs, 5, limSF, limSFOK)),
		ActivePowerLimRvrtSec:   sunSpecEnum16(regs, 7),
		ActivePowerLimEna:       sunSpecEnum16(regs, 9),
		OutPFSet:                sunSpecInt16Scaled(regs, 10, pfSF, pfSFOK),
		OutPFSetRvrtSec:         sunSpecEnum16(regs, 12),
		OutPFSetEna:             sunSpecEnum16(regs, 14),
		ReactivePowerLimPct:     percentToRatio(sunSpecInt16Scaled(regs, 16, varSF, varSFOK)),
		ReactivePowerLimRvrtSec: sunSpecEnum16(regs, 19),
		ReactivePowerLimMod:     sunSpecEnum16(regs, 21),
		ReactivePowerLimEna:     sunSpecEnum16(regs, 22),
	}, nil
}

// ParseStorageModel decodes SunSpec Model 124 (Basic Storage Controls).
func ParseStorageModel(regs []uint16) (*StorageModel, error) {
	if len(regs) < 26 {
		return nil, fmt.Errorf("model 124 too short: %d registers (need 26)", len(regs))
	}
	wChaMaxSF, wChaMaxSFOK := sunSpecSF(regs, 18)
	graSF, graSFOK := sunSpecSF(regs, 19)
	vaChaSF, vaChaSFOK := sunSpecSF(regs, 20)
	minRsvSF, minRsvSFOK := sunSpecSF(regs, 21)
	socSF, socSFOK := sunSpecSF(regs, 22)
	storAvalSF, storAvalSFOK := sunSpecSF(regs, 23)
	batVSF, batVSFOK := sunSpecSF(regs, 24)
	inOutSF, inOutSFOK := sunSpecSF(regs, 25)

	return &StorageModel{
		MaxChargePowerW:     sunSpecUint16Scaled(regs, 2, wChaMaxSF, wChaMaxSFOK),
		ChargeRampRate:      sunSpecUint16Scaled(regs, 3, graSF, graSFOK),
		DischargeRampRate:   sunSpecUint16Scaled(regs, 4, graSF, graSFOK),
		ControlMode:         sunSpecBitfield16(regs, 5),
		MaxChargeApparentVA: sunSpecUint16Scaled(regs, 6, vaChaSF, vaChaSFOK),
		MinReserveRatio:     percentToRatio(sunSpecUint16Scaled(regs, 7, minRsvSF, minRsvSFOK)),
		StateOfChargeRatio:  percentToRatio(sunSpecUint16Scaled(regs, 8, socSF, socSFOK)),
		AvailableStorageAh:  sunSpecUint16Scaled(regs, 9, storAvalSF, storAvalSFOK),
		InternalVoltageV:    sunSpecUint16Scaled(regs, 10, batVSF, batVSFOK),
		ChargeStatus:        sunSpecEnum16(regs, 11),
		DischargeRateRatio:  percentToRatio(sunSpecInt16Scaled(regs, 12, inOutSF, inOutSFOK)),
		ChargeRateRatio:     percentToRatio(sunSpecInt16Scaled(regs, 13, inOutSF, inOutSFOK)),
		RateRevertSec:       sunSpecEnum16(regs, 15),
		GridChargingEnabled: sunSpecEnum16(regs, 17),
	}, nil
}

// ParseMPPTModel decodes SunSpec Model 160 (Multiple MPPT Inverter Extension).
func ParseMPPTModel(regs []uint16) (*MPPTModel, error) {
	if len(regs) < 10 {
		return nil, fmt.Errorf("model 160 too short: %d registers (need at least 10)", len(regs))
	}
	dcaSF, dcaSFOK := sunSpecSF(regs, 2)
	dcvSF, dcvSFOK := sunSpecSF(regs, 3)
	dcwSF, dcwSFOK := sunSpecSF(regs, 4)
	dcwhSF, dcwhSFOK := sunSpecSF(regs, 5)

	out := &MPPTModel{
		GlobalEvents: sunSpecBitfield32(regs, 6),
	}

	n, ok := sunSpecUint16(regs, 8)
	if !ok {
		return out, nil
	}

	const moduleSize = 20
	for i := 0; i < int(n); i++ {
		base := 10 + i*moduleSize
		if base+moduleSize > len(regs) {
			break
		}
		modID, hasID := sunSpecUint16(regs, base)
		if !hasID {
			modID = uint16(i + 1)
		}
		var tmsPtr *uint32
		if tms, ok := sunSpecUint32(regs, base+14); ok {
			tmsPtr = &tms
		}
		out.Modules = append(out.Modules, MPPTModule{
			Index:       i + 1,
			ID:          modID,
			IDStr:       sunSpecString(regs[base+1 : base+9]),
			CurrentA:    sunSpecUint16Scaled(regs, base+9, dcaSF, dcaSFOK),
			VoltageV:    sunSpecUint16Scaled(regs, base+10, dcvSF, dcvSFOK),
			PowerW:      sunSpecUint16Scaled(regs, base+11, dcwSF, dcwSFOK),
			EnergyWh:    sunSpecAcc32Scaled(regs, base+12, dcwhSF, dcwhSFOK),
			Timestamp:   tmsPtr,
			Temperature: sunSpecInt16Float(regs, base+16),
			State:       sunSpecEnum16(regs, base+17),
			Events:      sunSpecBitfield32(regs, base+18),
		})
	}
	return out, nil
}

// ParseMeterFloatModel decodes SunSpec Models 211, 212, 213, 214 (float32 AC meters).
func ParseMeterFloatModel(regs []uint16) (*MeterModel, error) {
	if len(regs) < 126 {
		return nil, fmt.Errorf("model %d too short: %d registers (need 126)", regs[0], len(regs))
	}
	return &MeterModel{
		ModelID:             regs[0],
		CurrentTotal:        sunSpecFloat32(regs, 2),
		CurrentL1:           sunSpecFloat32(regs, 4),
		CurrentL2:           sunSpecFloat32(regs, 6),
		CurrentL3:           sunSpecFloat32(regs, 8),
		VoltageLNAvg:        sunSpecFloat32(regs, 10),
		VoltageL1N:          sunSpecFloat32(regs, 12),
		VoltageL2N:          sunSpecFloat32(regs, 14),
		VoltageL3N:          sunSpecFloat32(regs, 16),
		VoltageLLAvg:        sunSpecFloat32(regs, 18),
		VoltageL1L2:         sunSpecFloat32(regs, 20),
		VoltageL2L3:         sunSpecFloat32(regs, 22),
		VoltageL3L1:         sunSpecFloat32(regs, 24),
		Frequency:           sunSpecFloat32(regs, 26),
		PowerActiveTotal:    sunSpecFloat32(regs, 28),
		PowerActiveL1:       sunSpecFloat32(regs, 30),
		PowerActiveL2:       sunSpecFloat32(regs, 32),
		PowerActiveL3:       sunSpecFloat32(regs, 34),
		PowerApparentTotal:  sunSpecFloat32(regs, 36),
		PowerApparentL1:     sunSpecFloat32(regs, 38),
		PowerApparentL2:     sunSpecFloat32(regs, 40),
		PowerApparentL3:     sunSpecFloat32(regs, 42),
		PowerReactiveTotal:  sunSpecFloat32(regs, 44),
		PowerReactiveL1:     sunSpecFloat32(regs, 46),
		PowerReactiveL2:     sunSpecFloat32(regs, 48),
		PowerReactiveL3:     sunSpecFloat32(regs, 50),
		PowerFactorTotal:    normalizePowerFactor(sunSpecFloat32(regs, 52)),
		PowerFactorL1:       normalizePowerFactor(sunSpecFloat32(regs, 54)),
		PowerFactorL2:       normalizePowerFactor(sunSpecFloat32(regs, 56)),
		PowerFactorL3:       normalizePowerFactor(sunSpecFloat32(regs, 58)),
		EnergyExportWh:      sunSpecFloat32(regs, 60),
		EnergyExportWhL1:    sunSpecFloat32(regs, 62),
		EnergyExportWhL2:    sunSpecFloat32(regs, 64),
		EnergyExportWhL3:    sunSpecFloat32(regs, 66),
		EnergyImportWh:      sunSpecFloat32(regs, 68),
		EnergyImportWhL1:    sunSpecFloat32(regs, 70),
		EnergyImportWhL2:    sunSpecFloat32(regs, 72),
		EnergyImportWhL3:    sunSpecFloat32(regs, 74),
		EnergyExportVAh:     sunSpecFloat32(regs, 76),
		EnergyImportVAh:     sunSpecFloat32(regs, 84),
		EnergyReactiveImpQ1: sunSpecFloat32(regs, 92),
		EnergyReactiveImpQ2: sunSpecFloat32(regs, 100),
		EnergyReactiveExpQ3: sunSpecFloat32(regs, 108),
		EnergyReactiveExpQ4: sunSpecFloat32(regs, 116),
		Events:              sunSpecBitfield32(regs, 124),
	}, nil
}

// ParseMeterIntModel decodes SunSpec Models 201, 202, 203, 204 (int+SF AC meters).
func ParseMeterIntModel(regs []uint16) (*MeterModel, error) {
	if len(regs) < 107 {
		return nil, fmt.Errorf("model %d too short: %d registers (need 107)", regs[0], len(regs))
	}
	aSF, aSFOK := sunSpecSF(regs, 6)
	vSF, vSFOK := sunSpecSF(regs, 15)
	hzSF, hzSFOK := sunSpecSF(regs, 17)
	wSF, wSFOK := sunSpecSF(regs, 22)
	vaSF, vaSFOK := sunSpecSF(regs, 27)
	varSF, varSFOK := sunSpecSF(regs, 32)
	pfSF, pfSFOK := sunSpecSF(regs, 37)
	whSF, whSFOK := sunSpecSF(regs, 54)
	vahSF, vahSFOK := sunSpecSF(regs, 71)
	varhSF, varhSFOK := sunSpecSF(regs, 104)

	return &MeterModel{
		ModelID:             regs[0],
		CurrentTotal:        sunSpecInt16Scaled(regs, 2, aSF, aSFOK),
		CurrentL1:           sunSpecInt16Scaled(regs, 3, aSF, aSFOK),
		CurrentL2:           sunSpecInt16Scaled(regs, 4, aSF, aSFOK),
		CurrentL3:           sunSpecInt16Scaled(regs, 5, aSF, aSFOK),
		VoltageLNAvg:        sunSpecInt16Scaled(regs, 7, vSF, vSFOK),
		VoltageL1N:          sunSpecInt16Scaled(regs, 8, vSF, vSFOK),
		VoltageL2N:          sunSpecInt16Scaled(regs, 9, vSF, vSFOK),
		VoltageL3N:          sunSpecInt16Scaled(regs, 10, vSF, vSFOK),
		VoltageLLAvg:        sunSpecInt16Scaled(regs, 11, vSF, vSFOK),
		VoltageL1L2:         sunSpecInt16Scaled(regs, 12, vSF, vSFOK),
		VoltageL2L3:         sunSpecInt16Scaled(regs, 13, vSF, vSFOK),
		VoltageL3L1:         sunSpecInt16Scaled(regs, 14, vSF, vSFOK),
		Frequency:           sunSpecInt16Scaled(regs, 16, hzSF, hzSFOK),
		PowerActiveTotal:    sunSpecInt16Scaled(regs, 18, wSF, wSFOK),
		PowerActiveL1:       sunSpecInt16Scaled(regs, 19, wSF, wSFOK),
		PowerActiveL2:       sunSpecInt16Scaled(regs, 20, wSF, wSFOK),
		PowerActiveL3:       sunSpecInt16Scaled(regs, 21, wSF, wSFOK),
		PowerApparentTotal:  sunSpecInt16Scaled(regs, 23, vaSF, vaSFOK),
		PowerApparentL1:     sunSpecInt16Scaled(regs, 24, vaSF, vaSFOK),
		PowerApparentL2:     sunSpecInt16Scaled(regs, 25, vaSF, vaSFOK),
		PowerApparentL3:     sunSpecInt16Scaled(regs, 26, vaSF, vaSFOK),
		PowerReactiveTotal:  sunSpecInt16Scaled(regs, 28, varSF, varSFOK),
		PowerReactiveL1:     sunSpecInt16Scaled(regs, 29, varSF, varSFOK),
		PowerReactiveL2:     sunSpecInt16Scaled(regs, 30, varSF, varSFOK),
		PowerReactiveL3:     sunSpecInt16Scaled(regs, 31, varSF, varSFOK),
		PowerFactorTotal:    normalizePowerFactor(sunSpecInt16Scaled(regs, 33, pfSF, pfSFOK)),
		PowerFactorL1:       normalizePowerFactor(sunSpecInt16Scaled(regs, 34, pfSF, pfSFOK)),
		PowerFactorL2:       normalizePowerFactor(sunSpecInt16Scaled(regs, 35, pfSF, pfSFOK)),
		PowerFactorL3:       normalizePowerFactor(sunSpecInt16Scaled(regs, 36, pfSF, pfSFOK)),
		EnergyExportWh:      sunSpecAcc32Scaled(regs, 38, whSF, whSFOK),
		EnergyExportWhL1:    sunSpecAcc32Scaled(regs, 40, whSF, whSFOK),
		EnergyExportWhL2:    sunSpecAcc32Scaled(regs, 42, whSF, whSFOK),
		EnergyExportWhL3:    sunSpecAcc32Scaled(regs, 44, whSF, whSFOK),
		EnergyImportWh:      sunSpecAcc32Scaled(regs, 46, whSF, whSFOK),
		EnergyImportWhL1:    sunSpecAcc32Scaled(regs, 48, whSF, whSFOK),
		EnergyImportWhL2:    sunSpecAcc32Scaled(regs, 50, whSF, whSFOK),
		EnergyImportWhL3:    sunSpecAcc32Scaled(regs, 52, whSF, whSFOK),
		EnergyExportVAh:     sunSpecAcc32Scaled(regs, 55, vahSF, vahSFOK),
		EnergyImportVAh:     sunSpecAcc32Scaled(regs, 63, vahSF, vahSFOK),
		EnergyReactiveImpQ1: sunSpecAcc32Scaled(regs, 72, varhSF, varhSFOK),
		EnergyReactiveImpQ2: sunSpecAcc32Scaled(regs, 80, varhSF, varhSFOK),
		EnergyReactiveExpQ3: sunSpecAcc32Scaled(regs, 88, varhSF, varhSFOK),
		EnergyReactiveExpQ4: sunSpecAcc32Scaled(regs, 96, varhSF, varhSFOK),
		Events:              sunSpecBitfield32(regs, 105),
	}, nil
}
