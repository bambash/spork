package winsys

// PowerSource says where the machine takes its power from.
type PowerSource int

const (
	// PowerSourceUnknown means that Windows does not know the power source.
	PowerSourceUnknown PowerSource = iota
	// PowerSourceAC means that the machine runs on external power. A power
	// scheme holds its values for this source as the AC values.
	PowerSourceAC
	// PowerSourceBattery means that the machine runs on its battery. A power
	// scheme holds its values for this source as the DC values.
	PowerSourceBattery
)

// PowerStatus is the power state of the machine.
type PowerStatus struct {
	// Source is the power source that the machine uses now.
	Source PowerSource
	// BatteryPercent is the charge of the battery in percent of a full
	// charge, from 0 to 100. It is valid only when BatteryPercentKnown is
	// true.
	BatteryPercent int
	// BatteryPercentKnown is false when Windows does not know the charge.
	// That is the case on a machine without a battery.
	BatteryPercentKnown bool
	// BatterySaver is true when the battery saver of Windows is on.
	BatterySaver bool
}

// powerStatusFrom turns three bytes of the SYSTEM_POWER_STATUS structure
// into a PowerStatus: ACLineStatus, BatteryLifePercent and SystemStatusFlag.
// Windows uses 255 for a value that it does not know.
func powerStatusFrom(acLine, percent, saver byte) PowerStatus {
	status := PowerStatus{BatterySaver: saver == 1}
	switch acLine {
	case 0:
		status.Source = PowerSourceBattery
	case 1:
		status.Source = PowerSourceAC
	}
	if percent <= 100 {
		status.BatteryPercent = int(percent)
		status.BatteryPercentKnown = true
	}
	return status
}
