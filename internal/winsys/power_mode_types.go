package winsys

// PowerMode is the power mode of Windows, which the Settings app shows under
// Power & battery. Windows lays it over the active power scheme.
type PowerMode int

const (
	// PowerModeOther is a mode that this package has no name for.
	PowerModeOther PowerMode = iota
	// PowerModeBestEfficiency is "Best power efficiency".
	PowerModeBestEfficiency
	// PowerModeBalanced is "Balanced".
	PowerModeBalanced
	// PowerModeBetterPerformance is "Better performance", a position of
	// the slider of older Windows versions.
	PowerModeBetterPerformance
	// PowerModeBestPerformance is "Best performance".
	PowerModeBestPerformance
)

// The GUIDs of the power mode overlays, in the text form of guid.String.
// Balanced has no overlay: Windows gives the GUID of zeros.
const (
	powerOverlayBestEfficiency    = "961cc777-2547-4f9d-8174-7d86181b8a7a"
	powerOverlayBalanced          = "00000000-0000-0000-0000-000000000000"
	powerOverlayBetterPerformance = "3af9b8d9-7c97-431d-ad78-34a8bfea439f"
	powerOverlayBestPerformance   = "ded574b5-45a0-4f42-8737-46345c09c238"
)

// powerModeFromOverlay names the mode of an overlay GUID.
func powerModeFromOverlay(overlay guid) PowerMode {
	switch overlay.String() {
	case powerOverlayBestEfficiency:
		return PowerModeBestEfficiency
	case powerOverlayBalanced:
		return PowerModeBalanced
	case powerOverlayBetterPerformance:
		return PowerModeBetterPerformance
	case powerOverlayBestPerformance:
		return PowerModeBestPerformance
	}
	return PowerModeOther
}

// String returns the name of the mode as the Settings app shows it.
func (m PowerMode) String() string {
	switch m {
	case PowerModeBestEfficiency:
		return "Best power efficiency"
	case PowerModeBalanced:
		return "Balanced"
	case PowerModeBetterPerformance:
		return "Better performance"
	case PowerModeBestPerformance:
		return "Best performance"
	}
	return "another mode"
}
