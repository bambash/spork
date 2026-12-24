package doctor

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/machine"
)

// minDriverBranch is the oldest NVIDIA driver branch with which CUDA works
// on Windows on Arm (docs/field-notes.md, FN-32).
const minDriverBranch = 616

// newestKnownDriver is the newest NVIDIA driver that the field notes were
// measured with: the driver of the reference machine in docs/field-notes.md.
const newestKnownDriver = "621.12"

// driverVersion checks the NVIDIA driver against the oldest branch with
// which CUDA works on Windows on Arm, and against the newest driver that the
// field notes were measured with. On Linux with an RTX GPU it applies the
// rules of Linux instead. It reads the version from the machine profile and
// runs no program of its own.
func driverVersion(profile *profileSource) Check {
	return Check{
		ID: "driver.version", Title: "The NVIDIA driver supports CUDA", Group: GroupMachine,
		Run: func(ctx context.Context) Result {
			p, err := profile.get(ctx)
			if err == nil && onRTXLinux(p) {
				wsl2, known := underWSL2(p)
				r := linuxDriverResult(p.GPU.DriverVersion, wsl2, known)
				r.Evidence = append(r.Evidence, keptGPUEvidence(p)...)
				return r
			}
			if skip, skipped := onlyOnSpark(p, err); skipped {
				return skip
			}
			install, update := driverSteps(p.Verdict.Kind == machine.VerdictSparkWSL2)
			version := strings.TrimSpace(p.GPU.DriverVersion)
			shown := version
			if shown == "" {
				shown = "not given"
			}
			r := Result{FieldNote: "FN-32", Evidence: []apitypes.DoctorEvidence{
				{Label: "driver", Value: shown},
				{Label: "oldest branch for CUDA", Value: fmt.Sprintf("R%d", minDriverBranch)},
				{Label: "newest tested", Value: newestKnownDriver},
			}}
			r.Evidence = append(r.Evidence, keptGPUEvidence(p)...)
			branch, minor, ok := parseDriver(version)
			if !ok {
				r.Status, r.Summary = apitypes.DoctorWarn, "Spork cannot read the version of the NVIDIA driver."
				r.Explanation = fmt.Sprintf("The NVIDIA tool gave the driver version %q. Spork needs a version such as %s to compare it. %s", version, newestKnownDriver, update)
				return r
			}
			newestBranch, newestMinor, _ := parseDriver(newestKnownDriver)
			switch {
			case branch < minDriverBranch:
				r.Status = apitypes.DoctorFail
				r.Summary = fmt.Sprintf("The NVIDIA driver %s is older than the branch R%d.", version, minDriverBranch)
				r.Explanation = fmt.Sprintf("Windows on Arm needs the driver branch R%d or newer for CUDA, so the engines do not start. %s", minDriverBranch, install)
			case branch > newestBranch || (branch == newestBranch && minor > newestMinor):
				r.Status = apitypes.DoctorInfo
				r.Summary = fmt.Sprintf("The NVIDIA driver %s is newer than the newest driver that Spork is tested with, %s.", version, newestKnownDriver)
				r.Explanation = "A newer driver usually works. If an engine fails after a driver update, give the driver version when you report it."
			default:
				r.Status = apitypes.DoctorOK
				r.Summary = fmt.Sprintf("The NVIDIA driver %s supports CUDA on Windows on Arm.", version)
			}
			return r
		},
	}
}

// driverSteps returns the words that tell a person how to get a newer driver:
// install, for a driver that is too old, and update, for a version that Spork
// cannot read. Under WSL2 the driver is the one of Windows on Arm (D1573), so
// the words name Windows and never a driver inside Linux.
func driverSteps(wsl2 bool) (install, update string) {
	if wsl2 {
		return "Under WSL2 the driver is the one of Windows. On Windows, install the newest driver for this device from the NVIDIA app or from the maker of the device, then restart Windows. Do not install an NVIDIA driver for Linux inside WSL2.",
			"Under WSL2 the driver is the one of Windows. Update it on Windows, then run the doctor again. Do not install an NVIDIA driver for Linux inside WSL2."
	}
	return "Install the newest driver for this device from the NVIDIA app or from the maker of the device, then restart Windows.",
		"Update the NVIDIA driver, then run the doctor again."
}

// parseDriver reads an NVIDIA driver version such as "621.12": the branch,
// a dot and the minor number. It reports false for any other text.
func parseDriver(text string) (branch, minor int, ok bool) {
	b, m, found := strings.Cut(strings.TrimSpace(text), ".")
	if !found {
		return 0, 0, false
	}
	branch, errB := strconv.Atoi(b)
	minor, errM := strconv.Atoi(m)
	if errB != nil || errM != nil || branch < 0 || minor < 0 {
		return 0, 0, false
	}
	return branch, minor, true
}
