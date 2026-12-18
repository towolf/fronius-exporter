package modbusclient

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"testing"
	"time"

	"github.com/simonvetter/modbus"
)

// memDevice simulates one Modbus unit's holding register space.
type memDevice struct {
	regs map[uint16]uint16
}

func newMemDevice() *memDevice {
	return &memDevice{regs: make(map[uint16]uint16)}
}

func (d *memDevice) writeSlice(start uint16, vals []uint16) {
	for i, v := range vals {
		d.regs[start+uint16(i)] = v
	}
}

type memReader struct {
	units map[uint8]*memDevice
}

func (r *memReader) ReadHoldingRegisters(unitID uint8, addr uint16, quantity uint16) ([]uint16, error) {
	dev, ok := r.units[unitID]
	if !ok {
		return nil, modbus.ErrGWTargetFailedToRespond
	}
	out := make([]uint16, quantity)
	for i := uint16(0); i < quantity; i++ {
		v, exists := dev.regs[addr+i]
		if !exists {
			return nil, fmt.Errorf("addr %d: %w", addr+i, modbus.ErrIllegalDataAddress)
		}
		out[i] = v
	}
	return out, nil
}

// Helper encoders to build authentic SunSpec register blocks.
func putString(dst []uint16, off, regLen int, s string) {
	buf := make([]byte, regLen*2)
	copy(buf, []byte(s))
	for i := 0; i < regLen; i++ {
		dst[off+i] = binary.BigEndian.Uint16(buf[i*2 : i*2+2])
	}
}

func putFloat32(dst []uint16, off int, v float32) {
	bits := math.Float32bits(v)
	dst[off] = uint16(bits >> 16)
	dst[off+1] = uint16(bits & 0xFFFF)
}

func putUint32(dst []uint16, off int, v uint32) {
	dst[off] = uint16(v >> 16)
	dst[off+1] = uint16(v & 0xFFFF)
}

func putUint64(dst []uint16, off int, v uint64) {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], v)
	for i := 0; i < 4; i++ {
		dst[off+i] = binary.BigEndian.Uint16(buf[i*2 : i*2+2])
	}
}

func sfReg(sf int16) uint16 { return uint16(sf) }

// buildGen24FloatInverter constructs a complete Fronius Symo GEN24 10 Plus + BYD HVS+
// SunSpec float register map starting at baseAddr (40000).
func buildGen24FloatInverter(baseAddr uint16) *memDevice {
	dev := newMemDevice()
	var buf []uint16
	appendBlock := func(block []uint16) {
		buf = append(buf, block...)
	}

	// SunSpec marker "SunS"
	buf = append(buf, 0x5375, 0x6E53)

	// Model 1: Common (L=65, matching Fronius GEN24 quirk without trailing pad!)
	m1 := make([]uint16, 2+65)
	m1[0], m1[1] = 1, 65
	putString(m1, 2, 16, "Fronius")
	putString(m1, 18, 16, "Symo GEN24 10.0 Plus")
	putString(m1, 34, 8, "3.2")
	putString(m1, 42, 8, "1.35.4-1")
	putString(m1, 50, 16, "34123456")
	m1[66] = 1
	appendBlock(m1)

	// Model 113: Three-Phase Inverter Float (L=60)
	m113 := make([]uint16, 2+60)
	m113[0], m113[1] = 113, 60
	putFloat32(m113, 2, 18.6)                               // A
	putFloat32(m113, 4, 6.2)                                // AphA
	putFloat32(m113, 6, 6.1)                                // AphB
	putFloat32(m113, 8, 6.3)                                // AphC
	putFloat32(m113, 10, 400.2)                             // PPVphAB
	putFloat32(m113, 12, 401.1)                             // PPVphBC
	putFloat32(m113, 14, 399.8)                             // PPVphCA
	putFloat32(m113, 16, 231.1)                             // PhVphA
	putFloat32(m113, 18, 231.5)                             // PhVphB
	putFloat32(m113, 20, 230.9)                             // PhVphC
	putFloat32(m113, 22, 4285.5)                            // W
	putFloat32(m113, 24, 50.01)                             // Hz
	putFloat32(m113, 26, 4290.0)                            // VA
	putFloat32(m113, 28, -12.5)                             // VAr
	putFloat32(m113, 30, 99.9)                              // PF (percent -> normalized to 0.999)
	putFloat32(m113, 32, 1234567.0)                         // WH (float32)
	putFloat32(m113, 34, float32(math.NaN()))               // DCA unimplemented
	putFloat32(m113, 36, float32(math.NaN()))               // DCV unimplemented
	putFloat32(m113, 38, 4410.0)                            // DCW
	putFloat32(m113, 40, float32(math.NaN()))               // TmpCab unimplemented on GEN24
	putFloat32(m113, 42, 44.5)                              // TmpSnk
	putFloat32(m113, 44, float32(math.NaN()))               // TmpTrns
	putFloat32(m113, 46, float32(math.NaN()))               // TmpOt
	m113[48] = 4                                            // St = MPPT
	m113[49] = 0                                            // StVnd
	putUint32(m113, 50, 0)                                  // Evt1
	putUint32(m113, 52, 0)                                  // Evt2
	putUint32(m113, 54, 0)                                  // EvtVnd1
	putUint32(m113, 56, 0xFFFFFFFF)                         // EvtVnd2 unimplemented
	putUint32(m113, 58, 0xFFFFFFFF)                         // EvtVnd3 unimplemented
	putUint32(m113, 60, 0xFFFFFFFF)                         // EvtVnd4 unimplemented
	appendBlock(m113)

	// Model 120: Nameplate (L=26)
	m120 := make([]uint16, 2+26)
	m120[0], m120[1] = 120, 26
	for i := 2; i < len(m120); i++ {
		m120[i] = 0xFFFF
	}
	m120[2] = 82 // PV + Storage
	m120[3] = 10000
	m120[4] = sfReg(0)
	m120[5] = 10000
	m120[6] = sfReg(0)
	m120[12] = 160
	m120[13] = sfReg(-1) // 16.0 A
	m120[19] = 10225     // WHRtg = 10225 Wh
	m120[20] = sfReg(0)
	m120[23] = 10225     // MaxChaRte = 10225 W
	m120[24] = sfReg(0)
	m120[25] = 10225     // MaxDisChaRte = 10225 W
	m120[26] = sfReg(0)
	appendBlock(m120)

	// Model 122: Extended Status (L=44)
	m122 := make([]uint16, 2+44)
	m122[0], m122[1] = 122, 44
	for i := 2; i < len(m122); i++ {
		m122[i] = 0xFFFF
	}
	m122[2] = 7                // PVConn: connected|available|operating
	m122[3] = 7                // StorConn
	m122[4] = 1                // ECPConn: connected
	putUint64(m122, 5, 12345678) // ActWh exact 64-bit counter
	putUint64(m122, 9, 0)        // ActVAh unimplemented (acc64 sentinel = 0)
	putUint32(m122, 35, 0)       // StActCtl
	putString(m122, 37, 4, "RTC")
	putUint32(m122, 41, 850905627) // Tms = 2026-12-18T10:40:27Z
	m122[44] = 12500             // Ris = 12.5 MOhm
	m122[45] = sfReg(3)          // * 10^3 = 12,500,000 Ohms
	appendBlock(m122)

	// Model 123: Controls (L=24)
	m123 := make([]uint16, 2+24)
	m123[0], m123[1] = 123, 24
	for i := 2; i < len(m123); i++ {
		m123[i] = 0xFFFF
	}
	m123[4] = 1         // Conn = connected
	m123[5] = 10000     // WMaxLimPct = 100.00%
	m123[7] = 0         // WMaxLimPct_RvrtTms
	m123[9] = 0         // WMaxLim_Ena = disabled
	m123[10] = 1000     // OutPFSet = 1.000
	m123[12] = 0        // OutPFSet_RvrtTms
	m123[14] = 0        // OutPFSet_Ena = disabled
	m123[16] = 100      // VArMaxPct = 100%
	m123[19] = 0        // VArPct_RvrtTms
	m123[21] = 2        // VArPct_Mod = 2 (% of VArMax)
	m123[22] = 0        // VArPct_Ena = disabled
	m123[23] = sfReg(-2)
	m123[24] = sfReg(-3) // OutPFSet_SF
	m123[25] = sfReg(0)  // VArPct_SF
	appendBlock(m123)

	// Model 124: Basic Storage Control (L=24)
	m124 := make([]uint16, 2+24)
	m124[0], m124[1] = 124, 24
	m124[2] = 10240          // WChaMax = 10240 W
	m124[3] = 0xFFFF         // WChaGra unimpl
	m124[4] = 0xFFFF         // WDisChaGra unimpl
	m124[5] = 0              // StorCtl_Mod = 0 (automatic)
	m124[6] = 0xFFFF         // VAChaMax unimpl
	m124[7] = 700            // MinRsvPct = 7.00%
	m124[8] = 6840           // ChaState = 68.40%
	m124[9] = 0xFFFF         // StorAval unimpl
	m124[10] = 0xFFFF        // InBatV unimpl (typical on GEN24)
	m124[11] = 4             // ChaSt = 4 (Charging)
	m124[12] = 10000         // OutWRte = 100.00%
	m124[13] = 10000         // InWRte = 100.00%
	m124[14] = 0xFFFF        // InOutWRte_WinTms unimpl
	m124[15] = 300           // InOutWRte_RvrtTms = 300s
	m124[16] = 0xFFFF        // InOutWRte_RmpTms unimpl
	m124[17] = 0             // ChaGriSet = 0 (PV only)
	m124[18] = sfReg(0)      // WChaMax_SF
	m124[19] = 0x8000        // WChaDisChaGra_SF
	m124[20] = 0x8000        // VAChaMax_SF
	m124[21] = sfReg(-2)     // MinRsvPct_SF
	m124[22] = sfReg(-2)     // ChaState_SF
	m124[23] = 0x8000        // StorAval_SF
	m124[24] = 0x8000        // InBatV_SF
	m124[25] = sfReg(-2)     // InOutWRte_SF
	appendBlock(m124)

	// Model 160: Multiple MPPT (L = 8 + 4*20 = 88)
	m160 := make([]uint16, 2+8+4*20)
	m160[0], m160[1] = 160, 88
	m160[2] = sfReg(-2) // DCA_SF
	m160[3] = sfReg(-1) // DCV_SF
	m160[4] = sfReg(0)  // DCW_SF
	m160[5] = sfReg(0)  // DCWH_SF
	putUint32(m160, 6, 0)
	m160[8] = 4 // N = 4 modules (PV1, PV2, StCha 3, StDisCha 4)
	m160[9] = 0

	writeMod := func(idx int, id uint16, name string, dca, dcv, dcw uint16, dcwh uint32, st uint16) {
		base := 10 + idx*20
		m160[base] = id
		putString(m160, base+1, 8, name)
		m160[base+9] = dca
		m160[base+10] = dcv
		m160[base+11] = dcw
		putUint32(m160, base+12, dcwh)
		putUint32(m160, base+14, 1700000000)
		m160[base+16] = 0x8000 // Tmp unimplemented
		m160[base+17] = st
		putUint32(m160, base+18, 0)
	}
	writeMod(0, 1, "MPPT 1", 725, 5805, 4208, 6500100, 4)   // 7.25 A, 580.5 V, 4208 W
	writeMod(1, 2, "MPPT 2", 410, 5120, 2099, 5100200, 4)   // 4.10 A, 512.0 V, 2099 W
	writeMod(2, 3, "StCha 3", 520, 3650, 1898, 2200000, 4)  // Battery charging: 1898 W, 2.2 MWh charged
	writeMod(3, 4, "StDisCha 4", 0, 3650, 0, 1950000, 2)    // Battery discharging: 0 W, 1.95 MWh discharged
	appendBlock(m160)

	// End model (0xFFFF, 0)
	buf = append(buf, 0xFFFF, 0)
	dev.writeSlice(baseAddr, buf)
	return dev
}

// buildSmartMeterFloat constructs a Fronius Smart Meter TS 65A-3 SunSpec float map (Model 1 + Model 213).
func buildSmartMeterFloat(baseAddr uint16) *memDevice {
	dev := newMemDevice()
	var buf []uint16
	buf = append(buf, 0x5375, 0x6E53)

	m1 := make([]uint16, 2+65)
	m1[0], m1[1] = 1, 65
	putString(m1, 2, 16, "Fronius")
	putString(m1, 18, 16, "Smart Meter TS 65A-3")
	putString(m1, 34, 8, "Grid")
	putString(m1, 42, 8, "1.4")
	putString(m1, 50, 16, "24998877")
	m1[66] = 200
	buf = append(buf, m1...)

	m213 := make([]uint16, 2+124)
	m213[0], m213[1] = 213, 124
	// Fill float slots with NaN by default to verify unimplemented fields are omitted cleanly.
	for off := 2; off < 124; off += 2 {
		putFloat32(m213, off, float32(math.NaN()))
	}
	putFloat32(m213, 2, 5.4)          // A
	putFloat32(m213, 4, 1.8)          // AphA
	putFloat32(m213, 6, 1.7)          // AphB
	putFloat32(m213, 8, 1.9)          // AphC
	putFloat32(m213, 10, 231.2)       // PhV avg
	putFloat32(m213, 12, 231.0)       // PhVphA
	putFloat32(m213, 14, 231.4)       // PhVphB
	putFloat32(m213, 16, 231.2)       // PhVphC
	putFloat32(m213, 18, 400.4)       // PPV avg
	putFloat32(m213, 20, 400.2)       // PPVphAB
	putFloat32(m213, 22, 400.6)       // PPVphBC
	putFloat32(m213, 24, 400.4)       // PPVphCA
	putFloat32(m213, 26, 50.01)       // Hz
	putFloat32(m213, 28, -1250.5)     // W (negative = exporting to grid!)
	putFloat32(m213, 30, -410.0)      // WphA
	putFloat32(m213, 32, -420.5)      // WphB
	putFloat32(m213, 34, -420.0)      // WphC
	putFloat32(m213, 36, 1260.0)      // VA
	putFloat32(m213, 44, -120.0)      // VAR
	putFloat32(m213, 52, 0.992)       // PF
	putFloat32(m213, 60, 8450000.0)   // TotWhExp (8.45 MWh exported)
	putFloat32(m213, 68, 1320000.0)   // TotWhImp (1.32 MWh imported)
	putUint32(m213, 124, 0)           // Evt
	buf = append(buf, m213...)

	buf = append(buf, 0xFFFF, 0)
	dev.writeSlice(baseAddr, buf)
	return dev
}

func assertNear(t *testing.T, name string, got *float64, want, tol float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %v", name, want)
	}
	if math.Abs(*got-want) > tol {
		t.Errorf("%s = %v, want %v (tol %v)", name, *got, want, tol)
	}
}

func TestScrapeGen24FloatAndMeter(t *testing.T) {
	reader := &memReader{
		units: map[uint8]*memDevice{
			1:   buildGen24FloatInverter(40000),
			200: buildSmartMeterFloat(40000),
		},
	}

	c := NewWithReader(Options{
		BaseAddress:    40000,
		InverterUnitID: 1,
		MeterUnitIDs:   []uint8{200, 201}, // 201 absent -> non-fatal error
	}, reader)

	snap := c.Scrape(context.Background())
	if snap.InverterErr != nil {
		t.Fatalf("unexpected inverter err: %v", snap.InverterErr)
	}
	if snap.Inverter == nil || snap.Inverter.Common == nil || snap.Inverter.Inverter == nil {
		t.Fatal("missing inverter models in snapshot")
	}

	// Common model
	if got := snap.Inverter.Common.Model; got != "Symo GEN24 10.0 Plus" {
		t.Errorf("model = %q", got)
	}
	if got := snap.Inverter.Common.SerialNumber; got != "34123456" {
		t.Errorf("serial = %q", got)
	}

	// Inverter Model 113
	inv := snap.Inverter.Inverter
	assertNear(t, "W", inv.PowerActive, 4285.5, 0.1)
	assertNear(t, "Hz", inv.Frequency, 50.01, 0.01)
	assertNear(t, "PF", inv.PowerFactor, 0.999, 0.001)
	assertNear(t, "TmpSnk", inv.TempHeatsink, 44.5, 0.01)
	if inv.TempCabinet != nil {
		t.Errorf("expected TmpCabinet=nil for NaN, got %v", *inv.TempCabinet)
	}
	if inv.DCCurrent != nil {
		t.Errorf("expected DCCurrent=nil for NaN, got %v", *inv.DCCurrent)
	}
	if inv.VendorEvt2 != nil {
		t.Errorf("expected VendorEvt2=nil for 0xFFFFFFFF, got %v", *inv.VendorEvt2)
	}

	// Model 120 Nameplate
	assertNear(t, "WRtg", snap.Inverter.Nameplate.MaxActiveW, 10000, 0.1)
	assertNear(t, "ARtg", snap.Inverter.Nameplate.MaxCurrentA, 16.0, 0.01)
	assertNear(t, "WHRtg", snap.Inverter.Nameplate.StorageEnergyWh, 10225, 0.1)
	assertNear(t, "MaxChaRte", snap.Inverter.Nameplate.MaxChargeW, 10225, 0.1)
	assertNear(t, "MaxDisChaRte", snap.Inverter.Nameplate.MaxDischargeW, 10225, 0.1)

	// Model 122 Extended Status
	assertNear(t, "ActWh", snap.Inverter.ExtendedStatus.ActiveEnergyWh, 12345678, 0.1)
	if snap.Inverter.ExtendedStatus.ApparentEnergyVAh != nil {
		t.Errorf("expected ActVAh=nil for acc64 sentinel 0, got %v", *snap.Inverter.ExtendedStatus.ApparentEnergyVAh)
	}
	if snap.Inverter.ExtendedStatus.TimeSource != "RTC" {
		t.Errorf("TmSrc = %q, want RTC", snap.Inverter.ExtendedStatus.TimeSource)
	}
	wantUnix := int64(850905627) + sunSpecEpochUnix
	if snap.Inverter.ExtendedStatus.TimestampUnix == nil || *snap.Inverter.ExtendedStatus.TimestampUnix != wantUnix {
		t.Errorf("TimestampUnix = %v, want %d", snap.Inverter.ExtendedStatus.TimestampUnix, wantUnix)
	}
	assertNear(t, "Ris", snap.Inverter.ExtendedStatus.InsulationResistance, 12500000, 1.0)

	// Model 123 Controls
	assertNear(t, "WMaxLimPct", snap.Inverter.Controls.ActivePowerLimPct, 1.0, 0.001)
	if snap.Inverter.Controls.GridConnected == nil || *snap.Inverter.Controls.GridConnected != 1 {
		t.Errorf("Conn = %v, want 1", snap.Inverter.Controls.GridConnected)
	}
	assertNear(t, "OutPFSet", snap.Inverter.Controls.OutPFSet, 1.0, 0.001)
	assertNear(t, "VArMaxPct", snap.Inverter.Controls.ReactivePowerLimPct, 1.0, 0.001)

	// Model 124 Storage
	st := snap.Inverter.Storage
	if st == nil {
		t.Fatal("missing Model 124 storage")
	}
	assertNear(t, "ChaState", st.StateOfChargeRatio, 0.684, 0.0001)
	assertNear(t, "MinRsvPct", st.MinReserveRatio, 0.07, 0.0001)
	assertNear(t, "WChaMax", st.MaxChargePowerW, 10240, 0.1)
	if st.InternalVoltageV != nil {
		t.Errorf("expected InBatV=nil for 0xFFFF, got %v", *st.InternalVoltageV)
	}
	if st.ChargeStatus == nil || *st.ChargeStatus != 4 {
		t.Errorf("ChaSt = %v, want 4", st.ChargeStatus)
	}
	if st.RateRevertSec == nil || *st.RateRevertSec != 300 {
		t.Errorf("InOutWRte_RvrtTms = %v, want 300", st.RateRevertSec)
	}

	// Model 160 MPPT (4 channels: PV1, PV2, Battery Charge, Battery Discharge)
	if snap.Inverter.MPPT == nil || len(snap.Inverter.MPPT.Modules) != 4 {
		t.Fatalf("expected 4 MPPT modules, got %+v", snap.Inverter.MPPT)
	}
	m0 := snap.Inverter.MPPT.Modules[0]
	if m0.IDStr != "MPPT 1" {
		t.Errorf("module 0 IDStr = %q", m0.IDStr)
	}
	assertNear(t, "MPPT1 DCA", m0.CurrentA, 7.25, 0.001)
	assertNear(t, "MPPT1 DCV", m0.VoltageV, 580.5, 0.01)
	assertNear(t, "MPPT1 DCW", m0.PowerW, 4208, 0.1)
	assertNear(t, "MPPT1 DCWH", m0.EnergyWh, 6500100, 0.1)
	if m0.Temperature != nil {
		t.Errorf("expected unimplemented MPPT Tmp=nil, got %v", *m0.Temperature)
	}
	m2 := snap.Inverter.MPPT.Modules[2]
	if m2.IDStr != "StCha 3" {
		t.Errorf("module 2 IDStr = %q", m2.IDStr)
	}
	assertNear(t, "StCha3 DCW", m2.PowerW, 1898, 0.1)
	assertNear(t, "StCha3 DCWH", m2.EnergyWh, 2200000, 0.1)

	// Meter 200 succeeded, Meter 201 recorded error
	if len(snap.Meters) != 1 {
		t.Fatalf("expected 1 meter, got %d", len(snap.Meters))
	}
	if _, hasErr := snap.MeterErrors[201]; !hasErr {
		t.Error("expected error recorded for absent meter 201")
	}
	mt := snap.Meters[0]
	if mt.Common.Model != "Smart Meter TS 65A-3" {
		t.Errorf("meter model = %q", mt.Common.Model)
	}
	assertNear(t, "Meter W", mt.Meter.PowerActiveTotal, -1250.5, 0.1)
	assertNear(t, "Meter TotWhExp", mt.Meter.EnergyExportWh, 8450000, 1.0)
	assertNear(t, "Meter TotWhImp", mt.Meter.EnergyImportWh, 1320000, 1.0)
	if mt.Meter.EnergyExportWhL1 != nil {
		t.Errorf("expected unimplemented per-phase export energy = nil, got %v", *mt.Meter.EnergyExportWhL1)
	}
}

func TestParseIntSFModelsAndMapRediscovery(t *testing.T) {
	// Build an Int+SF inverter (Model 1 + Model 103) + Int+SF meter (Model 1 + Model 203).
	invDev := newMemDevice()
	var buf []uint16
	buf = append(buf, 0x5375, 0x6E53)

	m1 := make([]uint16, 2+66)
	m1[0], m1[1] = 1, 66
	putString(m1, 2, 16, "Fronius")
	putString(m1, 18, 16, "Symo GEN24 10.0 Plus")
	buf = append(buf, m1...)

	m103 := make([]uint16, 2+50)
	m103[0], m103[1] = 103, 50
	m103[2] = 1500            // A = 15.00
	m103[3], m103[4], m103[5] = 500, 500, 500
	m103[6] = sfReg(-2)       // A_SF
	m103[7], m103[8], m103[9] = 4000, 4005, 3995
	m103[10], m103[11], m103[12] = 2310, 2312, 2308
	m103[13] = sfReg(-1)      // V_SF
	m103[14] = 3450           // W = 3450
	m103[15] = sfReg(0)       // W_SF
	m103[16] = 5000           // Hz = 50.00
	m103[17] = sfReg(-2)      // Hz_SF
	m103[18] = 3460
	m103[19] = sfReg(0)
	m103[20] = sfReg(-20)
	m103[21] = sfReg(0)
	m103[22] = 995            // PF = 0.995
	m103[23] = sfReg(-3)      // PF_SF
	putUint32(m103, 24, 987654)
	m103[26] = sfReg(0)       // WH_SF
	m103[27], m103[28] = 0xFFFF, 0x8000
	m103[29], m103[30] = 0xFFFF, 0x8000
	m103[31], m103[32] = 3520, sfReg(0)
	m103[33], m103[34], m103[35], m103[36] = 0x8000, 420, 0x8000, 0x8000
	m103[37] = sfReg(-1)      // Tmp_SF -> TmpSnk = 42.0
	m103[38] = 4              // MPPT
	m103[39] = 0
	putUint32(m103, 40, 0)
	putUint32(m103, 42, 0)
	putUint32(m103, 44, 0)
	putUint32(m103, 46, 0xFFFFFFFF)
	putUint32(m103, 48, 0xFFFFFFFF)
	putUint32(m103, 50, 0xFFFFFFFF)
	buf = append(buf, m103...)
	buf = append(buf, 0xFFFF, 0)
	invDev.writeSlice(40000, buf)

	meterDev := newMemDevice()
	var mbuf []uint16
	mbuf = append(mbuf, 0x5375, 0x6E53)
	mbuf = append(mbuf, m1...)
	m203 := make([]uint16, 2+105)
	m203[0], m203[1] = 203, 105
	for i := 2; i < len(m203); i++ {
		m203[i] = 0x8000
	}
	m203[2] = 100
	m203[6] = sfReg(-1) // 10.0 A
	m203[7] = 2305
	m203[15] = sfReg(-1) // 230.5 V
	m203[16] = 5002
	m203[17] = sfReg(-2) // 50.02 Hz
	m203[18] = sfReg(-540)
	m203[22] = sfReg(0) // -540 W export
	putUint32(m203, 38, 50000)
	putUint32(m203, 46, 12000)
	m203[54] = sfReg(0)
	putUint32(m203, 105, 0)
	mbuf = append(mbuf, m203...)
	mbuf = append(mbuf, 0xFFFF, 0)
	meterDev.writeSlice(40000, mbuf)

	reader := &memReader{units: map[uint8]*memDevice{1: invDev, 200: meterDev}}
	c := NewWithReader(Options{BaseAddress: 40000, InverterUnitID: 1, MeterUnitIDs: []uint8{200}}, reader)

	snap := c.Scrape(context.Background())
	if snap.InverterErr != nil {
		t.Fatalf("int+SF scrape failed: %v", snap.InverterErr)
	}
	assertNear(t, "103 W", snap.Inverter.Inverter.PowerActive, 3450, 0.1)
	assertNear(t, "103 PF", snap.Inverter.Inverter.PowerFactor, 0.995, 0.001)
	assertNear(t, "103 TmpSnk", snap.Inverter.Inverter.TempHeatsink, 42.0, 0.01)
	assertNear(t, "203 W", snap.Meters[0].Meter.PowerActiveTotal, -540, 0.1)
	assertNear(t, "203 Exp", snap.Meters[0].Meter.EnergyExportWh, 50000, 0.1)

	// Now hot-swap unit 1 to Float mode (Model 113) and verify cache self-heals via ErrModelMapChanged!
	reader.units[1] = buildGen24FloatInverter(40000)
	snap2 := c.Scrape(context.Background())
	if snap2.InverterErr != nil {
		t.Fatalf("re-discovery after mode switch failed: %v", snap2.InverterErr)
	}
	if snap2.Inverter.Inverter.ModelID != 113 {
		t.Errorf("expected re-discovered Model 113, got %d", snap2.Inverter.Inverter.ModelID)
	}
	assertNear(t, "113 W after rediscovery", snap2.Inverter.Inverter.PowerActive, 4285.5, 0.1)

	// Now hot-swap BOTH inverter and meter from longer Float maps back to shorter Int+SF maps!
	// For the Smart Meter (Model 213=126 regs -> Model 203=107 regs), reading the cached 126-reg
	// span triggers ErrIllegalDataAddress; verify cache self-heals and re-discovers cleanly.
	reader.units[200] = buildSmartMeterFloat(40000)
	snap3 := c.Scrape(context.Background())
	if len(snap3.Meters) != 1 || snap3.Meters[0].Meter.ModelID != 213 {
		t.Fatalf("expected meter re-discovery to Model 213, got %+v (errs=%v)", snap3.Meters, snap3.MeterErrors)
	}

	reader.units[1] = invDev
	reader.units[200] = meterDev
	snap4 := c.Scrape(context.Background())
	if snap4.InverterErr != nil {
		t.Fatalf("re-discovery from Float to shorter Int+SF inverter failed: %v", snap4.InverterErr)
	}
	if snap4.Inverter.Inverter.ModelID != 103 {
		t.Errorf("expected inverter Model 103 after shrink, got %d", snap4.Inverter.Inverter.ModelID)
	}
	if len(snap4.Meters) != 1 || snap4.Meters[0].Meter.ModelID != 203 {
		t.Fatalf("re-discovery from Float (126 regs) to shorter Int+SF (107 regs) meter failed: meters=%+v errs=%v",
			snap4.Meters, snap4.MeterErrors)
	}
	assertNear(t, "203 W after shrink rediscovery", snap4.Meters[0].Meter.PowerActiveTotal, -540, 0.1)
}

func TestSunSpecProtocolEdgeCases(t *testing.T) {
	// 1. Model 113 float PF is always percent (-100..100), so small values like 0.5% must become 0.005 (no 100x jump).
	m113 := make([]uint16, 62)
	m113[0], m113[1] = 113, 60
	for off := 2; off < 48; off += 2 {
		putFloat32(m113, off, float32(math.NaN()))
	}
	putFloat32(m113, 30, -0.5) // -0.5% -> -0.005
	inv, err := ParseInverterFloatModel(m113)
	if err != nil {
		t.Fatalf("ParseInverterFloatModel: %v", err)
	}
	assertNear(t, "Model 113 small PF", inv.PowerFactor, -0.005, 1e-6)

	// 2. Model 213 float meter PF is cos(phi) in [-1, 1], so 0.013 must remain 0.013.
	m213 := make([]uint16, 126)
	m213[0], m213[1] = 213, 124
	for off := 2; off < 124; off += 2 {
		putFloat32(m213, off, float32(math.NaN()))
	}
	putFloat32(m213, 52, 0.013)
	meter, err := ParseMeterFloatModel(m213)
	if err != nil {
		t.Fatalf("ParseMeterFloatModel: %v", err)
	}
	assertNear(t, "Model 213 small cos(phi) PF", meter.PowerFactorTotal, 0.013, 1e-6)

	// 3. acc32 / acc64 sentinel 0 must parse as nil (unimplemented per SunSpec & Fronius spec).
	m203 := make([]uint16, 107)
	m203[0], m203[1] = 203, 105
	for i := 2; i < len(m203); i++ {
		m203[i] = 0x8000
	}
	putUint32(m203, 38, 50000) // TotWhExp implemented
	putUint32(m203, 40, 0)     // TotWhExpPhA unimplemented (acc32=0)
	putUint32(m203, 46, 12000) // TotWhImp implemented
	m203[54] = sfReg(0)        // TotWh_SF valid
	m203Parsed, err := ParseMeterIntModel(m203)
	if err != nil {
		t.Fatalf("ParseMeterIntModel: %v", err)
	}
	assertNear(t, "203 TotWhExp", m203Parsed.EnergyExportWh, 50000, 0.1)
	if m203Parsed.EnergyExportWhL1 != nil {
		t.Errorf("expected unimplemented acc32 TotWhExpPhA=nil, got %v", *m203Parsed.EnergyExportWhL1)
	}
}

func TestDecodeEventBitmasks(t *testing.T) {
	if got := DecodeInverterEvents("evt1", 0); len(got) != 0 {
		t.Errorf("evt1=0 -> %v, want empty", got)
	}
	evt1 := DecodeInverterEvents("evt1", (1<<0)|(1<<10)|(1<<20))
	wantEvt1 := []string{"GROUND_FAULT", "AC_OVER_VOLT", "BIT_20"}
	if fmt.Sprint(evt1) != fmt.Sprint(wantEvt1) {
		t.Errorf("DecodeInverterEvents(evt1) = %v, want %v", evt1, wantEvt1)
	}

	vnd1 := DecodeInverterEvents("vendor1", (1<<0)|(1<<28))
	wantVnd1 := []string{"INSULATION_FAULT", "FAN_FAULT"}
	if fmt.Sprint(vnd1) != fmt.Sprint(wantVnd1) {
		t.Errorf("DecodeInverterEvents(vendor1) = %v, want %v", vnd1, wantVnd1)
	}

	vnd2 := DecodeInverterEvents("vendor2", (1<<7)|(1<<12))
	wantVnd2 := []string{"POWER_DERATING", "ARC_DETECTED"}
	if fmt.Sprint(vnd2) != fmt.Sprint(wantVnd2) {
		t.Errorf("DecodeInverterEvents(vendor2) = %v, want %v", vnd2, wantVnd2)
	}

	meter := DecodeMeterEvents((1 << 2) | (1 << 6) | (1 << 10))
	wantMeter := []string{"POWER_FAILURE", "OVER_VOLTAGE", "BIT_10"}
	if fmt.Sprint(meter) != fmt.Sprint(wantMeter) {
		t.Errorf("DecodeMeterEvents = %v, want %v", meter, wantMeter)
	}
}

// mockModbusHandler implements simonvetter/modbus.RequestHandler for real TCP socket tests.
type mockModbusHandler struct {
	reader *memReader
}

func (h *mockModbusHandler) HandleCoils(_ *modbus.CoilsRequest) ([]bool, error) {
	return nil, modbus.ErrIllegalFunction
}
func (h *mockModbusHandler) HandleDiscreteInputs(_ *modbus.DiscreteInputsRequest) ([]bool, error) {
	return nil, modbus.ErrIllegalFunction
}
func (h *mockModbusHandler) HandleInputRegisters(_ *modbus.InputRegistersRequest) ([]uint16, error) {
	return nil, modbus.ErrIllegalFunction
}
func (h *mockModbusHandler) HandleHoldingRegisters(req *modbus.HoldingRegistersRequest) ([]uint16, error) {
	if req.IsWrite {
		return nil, modbus.ErrIllegalFunction
	}
	regs, err := h.reader.ReadHoldingRegisters(req.UnitId, req.Addr, req.Quantity)
	if err != nil {
		if errors.Is(err, modbus.ErrGWTargetFailedToRespond) {
			return nil, modbus.ErrGWTargetFailedToRespond
		}
		return nil, modbus.ErrIllegalDataAddress
	}
	return regs, nil
}

func TestEndToEndTCPModbusServer(t *testing.T) {
	// Pick a free local port.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	handler := &mockModbusHandler{
		reader: &memReader{
			units: map[uint8]*memDevice{
				1:   buildGen24FloatInverter(40000),
				200: buildSmartMeterFloat(40000),
			},
		},
	}

	srv, err := modbus.NewServer(&modbus.ServerConfiguration{
		URL:        "tcp://" + addr,
		Timeout:    5 * time.Second,
		MaxClients: 4,
	}, handler)
	if err != nil {
		t.Fatalf("create mock modbus server: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("start mock modbus server: %v", err)
	}
	defer func() { _ = srv.Stop() }()

	client, err := New(Options{
		Addr:           addr,
		Timeout:        3 * time.Second,
		BaseAddress:    40000,
		InverterUnitID: 1,
		MeterUnitIDs:   []uint8{200},
	})
	if err != nil {
		t.Fatalf("new tcp client: %v", err)
	}
	defer func() { _ = client.Close() }()

	// First scrape discovers models; second scrape exercises cached model reads + chunking (Model 213 = 126 regs).
	for pass := 1; pass <= 2; pass++ {
		snap := client.Scrape(context.Background())
		if snap.InverterErr != nil {
			t.Fatalf("pass %d inverter scrape error: %v", pass, snap.InverterErr)
		}
		assertNear(t, "TCP Inverter W", snap.Inverter.Inverter.PowerActive, 4285.5, 0.1)
		assertNear(t, "TCP Storage SoC", snap.Inverter.Storage.StateOfChargeRatio, 0.684, 0.001)
		if len(snap.Meters) != 1 {
			t.Fatalf("pass %d expected 1 meter, got %d (errs: %v)", pass, len(snap.Meters), snap.MeterErrors)
		}
		assertNear(t, "TCP Meter W", snap.Meters[0].Meter.PowerActiveTotal, -1250.5, 0.1)
		assertNear(t, "TCP Meter TotWhExp", snap.Meters[0].Meter.EnergyExportWh, 8450000, 1.0)
	}
}
