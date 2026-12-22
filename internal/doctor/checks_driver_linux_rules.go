package doctor

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
)

// linuxDriver is a driver version of Linux: branch, minor and patch. Under
// WSL2 the tool gives the version of the host, which has two fields and no
// patch number, so the patch is 0 there.
type linuxDriver [3]int

// minLinuxDriver is the oldest Linux driver of CUDA 13.0.2, which the Linux
// archive of Basalt is built with (basaltPlatformGuide).
func minLinuxDriver() linuxDriver { return linuxDriver{580, 95, 5} }

// loopFixed is the first driver of the branch 615 without the fault that makes
// a reply loop (basaltPlatformGuide).
func loopFixed() linuxDriver { return linuxDriver{615, 71, 9} }

// parseLinuxDriver reads a driver version of Linux with two or three fields of
// digits, such as "580.95.05" or "610.88". It reports false for any other
// text.
func parseLinuxDriver(text string) (linuxDriver, bool) {
	fields := strings.Split(strings.TrimSpace(text), ".")
	if len(fields) != 2 && len(fields) != 3 {
		return linuxDriver{}, false
	}
	var d linuxDriver
	for i, field := range fields {
		if field == "" || strings.Trim(field, "0123456789") != "" {
			return linuxDriver{}, false
		}
		n, err := strconv.Atoi(field)
		if err != nil {
			return linuxDriver{}, false
		}
		d[i] = n
	}
	return d, true
}

// before reports whether d is an older driver than other.
func (d linuxDriver) before(other linuxDriver) bool {
	return slices.Compare(d[:], other[:]) < 0
}

// linuxDriverResult judges the driver of Linux, in this order: a version that
// cannot be read; a branch below R580; without WSL2, a driver before
// 580.95.05; without WSL2, a driver of branch 615 before 615.71.09; else ok.
// Under WSL2 the rules for the minor numbers do not apply, because the driver
// there is the one of the host, and no source names a number for it. Linux
// without WSL2 is not measured against a newest driver.
func linuxDriverResult(version string, wsl2, known bool) Result {
	wsl2 = wsl2 && known
	shown := strings.TrimSpace(version)
	if shown == "" {
		shown = "not given"
	}
	r := Result{FieldNote: "FN-49", Evidence: []apitypes.DoctorEvidence{
		{Label: "driver", Value: shown},
		{Label: "oldest branch for Basalt", Value: "R580"},
		{Label: "WSL2", Value: wsl2Text(wsl2, known)},
	}}
	how := "Install a newer NVIDIA driver from your distribution or from NVIDIA, then restart the machine."
	if wsl2 {
		how = "Under WSL2 the driver is the one of the host. Install a newer NVIDIA driver on the host, then restart the host. Do not install an NVIDIA driver for Linux inside WSL2."
	}
	d, ok := parseLinuxDriver(version)
	switch {
	case !ok:
		r.Status, r.Summary = apitypes.DoctorWarn, "Spork cannot read the version of the NVIDIA driver."
		r.Explanation = fmt.Sprintf("The NVIDIA tool gave the driver version %q. Spork needs a version such as 580.95.05 to compare it. %s", strings.TrimSpace(version), how)
	case d[0] < 580:
		r.Status = apitypes.DoctorFail
		r.Summary = fmt.Sprintf("The NVIDIA driver %s is older than the branch R580.", shown)
		r.Explanation = "Basalt needs the driver branch R580 or newer on Linux. " + how
	case !wsl2 && d.before(minLinuxDriver()):
		r.Status = apitypes.DoctorWarn
		r.Summary = fmt.Sprintf("The NVIDIA driver %s is older than 580.95.05.", shown)
		r.Explanation = "Basalt is built with CUDA 13.0.2, and 580.95.05 is the oldest Linux driver for it. " + how
	case !wsl2 && d[0] == 615 && d.before(loopFixed()):
		r.Status = apitypes.DoctorWarn
		r.Summary = fmt.Sprintf("The NVIDIA driver %s makes the replies of Basalt loop.", shown)
		r.Explanation = fmt.Sprintf("On Linux, the drivers of the branch 615 before 615.71.09 have this fault. The platform guide of Basalt names it: %s. %s", basaltPlatformGuide, how)
	default:
		r.Status = apitypes.DoctorOK
		r.Summary = fmt.Sprintf("The NVIDIA driver %s is new enough for Basalt.", shown)
	}
	return r
}
