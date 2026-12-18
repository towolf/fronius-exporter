package modbusclient

import "fmt"

// SunSpec Model 101-103 / 111-113 standard inverter event flags (Evt1, bits 0..15).
var sunSpecInverterEvt1Names = [32]string{
	0:  "GROUND_FAULT",
	1:  "DC_OVER_VOLT",
	2:  "AC_DISCONNECT",
	3:  "DC_DISCONNECT",
	4:  "GRID_DISCONNECT",
	5:  "CABINET_OPEN",
	6:  "MANUAL_SHUTDOWN",
	7:  "OVER_TEMP",
	8:  "OVER_FREQUENCY",
	9:  "UNDER_FREQUENCY",
	10: "AC_OVER_VOLT",
	11: "AC_UNDER_VOLT",
	12: "BLOWN_STRING_FUSE",
	13: "UNDER_TEMP",
	14: "MEMORY_LOSS",
	15: "HW_TEST_FAILURE",
}

// Fronius vendor inverter event flags (EvtVnd1, bits 0..31) per official Fronius Event Flags map.
var froniusEvtVnd1Names = [32]string{
	0:  "INSULATION_FAULT",
	1:  "GRID_ERROR",
	2:  "AC_OVERCURRENT",
	3:  "DC_OVERCURRENT",
	4:  "OVER_TEMP",
	5:  "POWER_LOW",
	6:  "DC_LOW",
	7:  "INTERMEDIATE_FAULT",
	8:  "FREQUENCY_HIGH",
	9:  "FREQUENCY_LOW",
	10: "AC_VOLTAGE_HIGH",
	11: "AC_VOLTAGE_LOW",
	12: "DIRECT_CURRENT",
	13: "RELAY_FAULT",
	14: "POWER_STAGE_FAULT",
	15: "CONTROL_FAULT",
	16: "GC_GRID_VOLT_ERR",
	17: "GC_GRID_FREQU_ERR",
	18: "ENERGY_TRANSFER_FAULT",
	19: "REF_POWER_SOURCE_AC",
	20: "ANTI_ISLANDING_FAULT",
	21: "FIXED_VOLTAGE_FAULT",
	22: "MEMORY_FAULT",
	23: "DISPLAY_FAULT",
	24: "COMMUNICATION_FAULT",
	25: "TEMP_SENSORS_FAULT",
	26: "DC_AC_BOARD_FAULT",
	27: "ENS_FAULT",
	28: "FAN_FAULT",
	29: "DEFECTIVE_FUSE",
	30: "OUTPUT_CHOKE_FAULT",
	31: "CONVERTER_RELAY_FAULT",
}

// Fronius vendor inverter event flags (EvtVnd2, bits 0..31) per official Fronius Event Flags map.
var froniusEvtVnd2Names = [32]string{
	0:  "NO_SOLARNET_COMM",
	1:  "INV_ADDRESS_FAULT",
	2:  "NO_FEED_IN_24H",
	3:  "PLUG_FAULT",
	4:  "PHASE_ALLOC_FAULT",
	5:  "GRID_CONDUCTOR_OPEN",
	6:  "SOFTWARE_ISSUE",
	7:  "POWER_DERATING",
	8:  "JUMPER_INCORRECT",
	9:  "INCOMPATIBLE_FEATURE",
	10: "VENTS_BLOCKED",
	11: "POWER_REDUCTION_ERROR",
	12: "ARC_DETECTED",
	13: "AFCI_SELF_TEST_FAILED",
	14: "CURRENT_SENSOR_ERROR",
	15: "DC_SWITCH_FAULT",
	16: "AFCI_DEFECTIVE",
	17: "AFCI_MANUAL_TEST_OK",
	18: "PS_PWR_SUPPLY_ISSUE",
	19: "AFCI_NO_COMM",
	20: "AFCI_MANUAL_TEST_FAILED",
	21: "AC_POLARITY_REVERSED",
	22: "FAULTY_AC_DEVICE",
	23: "FLASH_FAULT",
	24: "GENERAL_ERROR",
	25: "GROUNDING_ISSUE",
	26: "LIMITATION_FAULT",
	27: "OPEN_CONTACT",
	28: "OVERVOLTAGE_PROTECTION",
	29: "PROGRAM_STATUS",
	30: "SOLARNET_ISSUE",
	31: "SUPPLY_VOLTAGE_FAULT",
}

// Fronius vendor inverter event flags (EvtVnd3, bits 0..3) per official Fronius Event Flags map.
var froniusEvtVnd3Names = [32]string{
	0: "TIME_FAULT",
	1: "USB_FAULT",
	2: "DC_HIGH",
	3: "INIT_ERROR",
}

// SunSpec Model 201-204 / 211-214 standard AC meter event flags (Evt).
var sunSpecMeterEvtNames = [32]string{
	2: "POWER_FAILURE",
	3: "UNDER_VOLTAGE",
	4: "LOW_PF",
	5: "OVER_CURRENT",
	6: "OVER_VOLTAGE",
	7: "MISSING_SENSOR",
}

// DecodeInverterEvents expands a 32-bit SunSpec/Fronius inverter event bitmask into
// human-readable flag names for every set bit. Unknown set bits fall back to "BIT_<n>".
func DecodeInverterEvents(register string, mask uint32) []string {
	if mask == 0 {
		return nil
	}
	var names *[32]string
	switch register {
	case "evt1":
		names = &sunSpecInverterEvt1Names
	case "vendor1":
		names = &froniusEvtVnd1Names
	case "vendor2":
		names = &froniusEvtVnd2Names
	case "vendor3":
		names = &froniusEvtVnd3Names
	}
	return decodeBitmask32(mask, names)
}

// DecodeMeterEvents expands a 32-bit SunSpec AC meter event bitmask into human-readable
// flag names for every set bit. Unknown set bits fall back to "BIT_<n>".
func DecodeMeterEvents(mask uint32) []string {
	if mask == 0 {
		return nil
	}
	return decodeBitmask32(mask, &sunSpecMeterEvtNames)
}

func decodeBitmask32(mask uint32, names *[32]string) []string {
	var flags []string
	for bit := uint(0); bit < 32; bit++ {
		if mask&(1<<bit) == 0 {
			continue
		}
		var name string
		if names != nil {
			name = names[bit]
		}
		if name == "" {
			name = fmt.Sprintf("BIT_%d", bit)
		}
		flags = append(flags, name)
	}
	return flags
}
