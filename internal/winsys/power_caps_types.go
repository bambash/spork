package winsys

// PowerCapabilities says which sleep states the machine has, as Windows
// reports them.
type PowerCapabilities struct {
	// ModernStandby is true when the machine has the S0 low power idle
	// model, which Windows calls Modern Standby.
	ModernStandby bool
	// SleepS3 is true when Windows supports the sleep state S3.
	SleepS3 bool
	// HibernateS4 is true when Windows supports the sleep state S4,
	// hibernation.
	HibernateS4 bool
	// HibernationFile is true when the hibernation file is present.
	HibernationFile bool
	// LidPresent is true when the machine has a lid switch.
	LidPresent bool
	// BatteriesPresent is true when the machine has a system battery.
	BatteriesPresent bool
}
