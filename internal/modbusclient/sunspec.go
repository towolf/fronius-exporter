package modbusclient

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
)

const (
	sunSpecMarkerHi uint16 = 0x5375 // "Su"
	sunSpecMarkerLo uint16 = 0x6E53 // "nS"
	sunSpecEndModel uint16 = 0xFFFF

	maxSunSpecModels = 64
	maxAddressSpan   = 4096

	// sunSpecEpochUnix is 2000-01-01T00:00:00Z in Unix epoch seconds (SunSpec Tms epoch).
	sunSpecEpochUnix int64 = 946684800
)

// ErrModelMapChanged indicates that a cached SunSpec model header no longer matches
// the device's live register map and the model table must be re-discovered.
var ErrModelMapChanged = errors.New("sunspec model map changed")

// RegisterReader abstracts reading Modbus holding registers for testability.
type RegisterReader interface {
	ReadHoldingRegisters(unitID uint8, addr uint16, quantity uint16) ([]uint16, error)
}

// ModelBlock describes a single discovered SunSpec model in a device's register map.
type ModelBlock struct {
	ID     uint16 // SunSpec model identifier (e.g., 1, 113, 124, 160, 213)
	Addr   uint16 // 0-based holding register address of the model header (ID)
	Length uint16 // Payload length in 16-bit registers (excluding the 2-register header)
}

// DiscoverModels walks the SunSpec model chain on unitID starting at baseAddr (typically 40000).
func DiscoverModels(reader RegisterReader, unitID uint8, baseAddr uint16) ([]ModelBlock, error) {
	marker, err := reader.ReadHoldingRegisters(unitID, baseAddr, 2)
	if err != nil {
		return nil, fmt.Errorf("read SunSpec marker at %d (unit %d): %w", baseAddr, unitID, err)
	}
	if len(marker) < 2 || marker[0] != sunSpecMarkerHi || marker[1] != sunSpecMarkerLo {
		return nil, fmt.Errorf("invalid SunSpec marker at %d (unit %d): got 0x%04X 0x%04X, want 0x5375 0x6E53",
			baseAddr, unitID, marker[0], marker[1])
	}

	var blocks []ModelBlock
	addr := uint32(baseAddr) + 2
	maxAddr := uint32(baseAddr) + maxAddressSpan

	for i := 0; i < maxSunSpecModels; i++ {
		if addr > 0xFFFF || addr > maxAddr {
			return nil, fmt.Errorf("SunSpec model walk exceeded safe address limit at %d (unit %d)", addr, unitID)
		}
		hdr, err := reader.ReadHoldingRegisters(unitID, uint16(addr), 2)
		if err != nil {
			return nil, fmt.Errorf("read model header at %d (unit %d): %w", addr, unitID, err)
		}
		modelID := hdr[0]
		length := hdr[1]

		if modelID == sunSpecEndModel {
			break
		}
		if modelID == 0 {
			return nil, fmt.Errorf("unexpected SunSpec model ID 0 at %d (unit %d)", addr, unitID)
		}

		blocks = append(blocks, ModelBlock{
			ID:     modelID,
			Addr:   uint16(addr),
			Length: length,
		})

		addr += 2 + uint32(length)
	}

	return blocks, nil
}

// ReadModelBlock reads a model's 2-register header plus payload and verifies the header still matches.
// The returned slice is 0-indexed at the model's ID register (so offsets match official SunSpec specs:
// [0]=ID, [1]=L, [2]=first data register).
func ReadModelBlock(reader RegisterReader, unitID uint8, block ModelBlock) ([]uint16, error) {
	total := uint32(block.Length) + 2
	if total > 0xFFFF {
		return nil, fmt.Errorf("model %d length %d overflows uint16", block.ID, block.Length)
	}
	regs, err := reader.ReadHoldingRegisters(unitID, block.Addr, uint16(total))
	if err != nil {
		return nil, err
	}
	if len(regs) < int(total) {
		return nil, fmt.Errorf("short read for model %d: got %d registers, want %d", block.ID, len(regs), total)
	}
	if regs[0] != block.ID || regs[1] != block.Length {
		return nil, fmt.Errorf("%w: at %d expected model %d len %d, got model %d len %d",
			ErrModelMapChanged, block.Addr, block.ID, block.Length, regs[0], regs[1])
	}
	return regs, nil
}

func sunSpecString(regs []uint16) string {
	buf := make([]byte, 0, len(regs)*2)
	for _, r := range regs {
		hi := byte(r >> 8)
		lo := byte(r & 0xFF)
		if hi == 0 {
			break
		}
		buf = append(buf, hi)
		if lo == 0 {
			break
		}
		buf = append(buf, lo)
	}
	return strings.TrimSpace(string(buf))
}

func sunSpecFloat32(regs []uint16, off int) *float64 {
	if off+1 >= len(regs) {
		return nil
	}
	bits := uint32(regs[off])<<16 | uint32(regs[off+1])
	// SunSpec float32 unimplemented sentinel is IEEE-754 NaN (0x7FC00000 or any NaN/Inf).
	f := float64(math.Float32frombits(bits))
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return &f
}

func sunSpecSF(regs []uint16, off int) (int, bool) {
	if off >= len(regs) {
		return 0, false
	}
	raw := regs[off]
	if raw == 0x8000 {
		return 0, false
	}
	sf := int(int16(raw))
	if sf < -10 || sf > 10 {
		return 0, false
	}
	return sf, true
}

func sunSpecUint16(regs []uint16, off int) (uint16, bool) {
	if off >= len(regs) {
		return 0, false
	}
	raw := regs[off]
	if raw == 0xFFFF {
		return 0, false
	}
	return raw, true
}

func sunSpecUint16Scaled(regs []uint16, off int, sf int, sfOK bool) *float64 {
	if !sfOK {
		return nil
	}
	raw, ok := sunSpecUint16(regs, off)
	if !ok {
		return nil
	}
	v := float64(raw) * math.Pow10(sf)
	return &v
}

func sunSpecInt16(regs []uint16, off int) (int16, bool) {
	if off >= len(regs) {
		return 0, false
	}
	raw := regs[off]
	if raw == 0x8000 {
		return 0, false
	}
	return int16(raw), true
}

func sunSpecInt16Float(regs []uint16, off int) *float64 {
	raw, ok := sunSpecInt16(regs, off)
	if !ok {
		return nil
	}
	v := float64(raw)
	return &v
}

func sunSpecInt16Scaled(regs []uint16, off int, sf int, sfOK bool) *float64 {
	if !sfOK {
		return nil
	}
	raw, ok := sunSpecInt16(regs, off)
	if !ok {
		return nil
	}
	v := float64(raw) * math.Pow10(sf)
	return &v
}

func sunSpecEnum16(regs []uint16, off int) *uint16 {
	v, ok := sunSpecUint16(regs, off)
	if !ok {
		return nil
	}
	return &v
}

func sunSpecBitfield16(regs []uint16, off int) *uint16 {
	v, ok := sunSpecUint16(regs, off)
	if !ok {
		return nil
	}
	return &v
}

func sunSpecUint32(regs []uint16, off int) (uint32, bool) {
	if off+1 >= len(regs) {
		return 0, false
	}
	v := uint32(regs[off])<<16 | uint32(regs[off+1])
	if v == 0xFFFFFFFF {
		return 0, false
	}
	return v, true
}

func sunSpecBitfield32(regs []uint16, off int) *uint32 {
	v, ok := sunSpecUint32(regs, off)
	if !ok {
		return nil
	}
	return &v
}

func sunSpecAcc32Scaled(regs []uint16, off int, sf int, sfOK bool) *float64 {
	if !sfOK {
		return nil
	}
	raw, ok := sunSpecUint32(regs, off)
	// Per SunSpec specification (and Fronius GEN24 Modbus manual), 0 is the
	// "Not Implemented" sentinel for acc32 accumulators.
	if !ok || raw == 0 {
		return nil
	}
	v := float64(raw) * math.Pow10(sf)
	return &v
}

func sunSpecAcc64(regs []uint16, off int) *float64 {
	if off+3 >= len(regs) {
		return nil
	}
	var buf [8]byte
	binary.BigEndian.PutUint16(buf[0:2], regs[off])
	binary.BigEndian.PutUint16(buf[2:4], regs[off+1])
	binary.BigEndian.PutUint16(buf[4:6], regs[off+2])
	binary.BigEndian.PutUint16(buf[6:8], regs[off+3])
	raw := binary.BigEndian.Uint64(buf[:])
	// Per SunSpec specification (and Fronius GEN24 Modbus manual), 0 is the
	// "Not Implemented" sentinel for acc64 accumulators (also guard 0xFFFFFFFFFFFFFFFF).
	if raw == 0 || raw == 0xFFFFFFFFFFFFFFFF {
		return nil
	}
	v := float64(raw)
	return &v
}

func sunSpecTimestampUnix(regs []uint16, off int) *int64 {
	tms, ok := sunSpecUint32(regs, off)
	if !ok || tms == 0 {
		return nil
	}
	unix := int64(tms) + sunSpecEpochUnix
	return &unix
}

// normalizePowerFactor converts percentage power factors (e.g., 99.5 -> 0.995) to a [-1, 1] ratio.
func normalizePowerFactor(v *float64) *float64 {
	if v == nil {
		return nil
	}
	f := *v
	if math.Abs(f) > 1.0 && math.Abs(f) <= 100.0 {
		f /= 100.0
	}
	return &f
}

// percentToRatio converts a 0..100 percentage into a 0..1 ratio.
func percentToRatio(v *float64) *float64 {
	if v == nil {
		return nil
	}
	f := *v / 100.0
	return &f
}
