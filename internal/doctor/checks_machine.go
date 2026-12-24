package doctor

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/units"
)

// profileMaxAge is how long the checks share one read of the machine
// profile. The checks of a run start together, so one read serves the run,
// and the next run reads again.
const profileMaxAge = 5 * time.Second

// errNoProfile is the error of a profile source without a reader.
var errNoProfile = errors.New("the doctor has no reader of the machine profile")

// seeIdentity points from a skipped check to the finding that says why.
const seeIdentity = "The finding of the check machine.identity says why."

// profileSource reads the machine profile for the checks. A read runs the
// NVIDIA tool, so the checks of one run share one read: the first check
// reads, and the others wait for its result.
type profileSource struct {
	read func(ctx context.Context) (machine.Profile, error)
	now  func() time.Time

	// mu guards the fields below and makes one read run at a time.
	mu      sync.Mutex
	have    bool
	at      time.Time
	profile machine.Profile
}

// newProfileSource returns a source that reads with read. A nil read makes
// every get fail with errNoProfile. A nil now means time.Now.
func newProfileSource(read func(ctx context.Context) (machine.Profile, error), now func() time.Time) *profileSource {
	if now == nil {
		now = time.Now
	}
	return &profileSource{read: read, now: now}
}

// get returns the profile. It reads the profile again when the last read is
// older than profileMaxAge. A failed read is not kept, so the next check
// tries again.
func (s *profileSource) get(ctx context.Context) (machine.Profile, error) {
	if s.read == nil {
		return machine.Profile{}, errNoProfile
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.have && s.now().Sub(s.at) < profileMaxAge {
		return s.profile, nil
	}
	p, err := s.read(ctx)
	if err != nil {
		return machine.Profile{}, err
	}
	s.profile, s.at, s.have = p, s.now(), true
	return p, nil
}

// onlyOnSpark returns the result of a check that applies to an RTX Spark
// only, and true, when the profile does not show one. It returns false when
// the check applies; the profile then has a GPU. The finding of
// machine.identity says why the machine is not one, so the other checks give
// information and do not lower the grade a second time.
func onlyOnSpark(p machine.Profile, err error) (Result, bool) {
	if err != nil {
		return Result{Status: apitypes.DoctorInfo, Summary: "Spork could not read the machine profile, so it skips this check.",
			Explanation: seeIdentity}, true
	}
	switch p.Verdict.Kind {
	case machine.VerdictSpark, machine.VerdictSparkUntested, machine.VerdictSparkWSL2:
		if p.GPU != nil {
			return Result{}, false
		}
	case machine.VerdictNotSpark, machine.VerdictRTXLinux:
		return Result{Status: apitypes.DoctorInfo, Summary: "This check is for an RTX Spark, and this machine is not one.",
			Explanation: seeIdentity}, true
	}
	return Result{Status: apitypes.DoctorInfo, Summary: "Spork cannot tell whether this machine is an RTX Spark, so it skips this check.",
		Explanation: seeIdentity}, true
}

// machineIdentity reports the verdict of the machine profile: whether this
// is an RTX Spark, and whether Spork is tested on the device. On a machine
// that is not an RTX Spark it is the one finding that lowers the grade: the
// checks that need one skip with information. linux says that the system is
// Linux, which has no Windows row in the evidence.
func machineIdentity(profile *profileSource, linux bool) Check {
	title := "The machine is an RTX Spark"
	if linux {
		title = "The kind of machine"
	}
	return Check{
		ID: "machine.identity", Title: title, Group: GroupMachine,
		Run: func(ctx context.Context) Result {
			p, err := profile.get(ctx)
			if err != nil {
				return Result{Status: apitypes.DoctorWarn, Summary: "Spork could not read the machine profile.",
					Explanation: "The memory, driver and runtime checks need it, so they are skipped. Run the doctor again in a moment.",
					Evidence:    []apitypes.DoctorEvidence{{Label: "error", Value: err.Error()}}}
			}
			r := Result{Evidence: identityEvidence(p, linux), Explanation: p.Verdict.Reason}
			switch p.Verdict.Kind {
			case machine.VerdictSpark:
				r.Status, r.Summary = apitypes.DoctorOK, "This is an RTX Spark, on a device that Spork is tested on."
			case machine.VerdictSparkUntested:
				r.Status, r.Summary = apitypes.DoctorInfo, "This is an RTX Spark, on a device that Spork is not tested on yet."
				r.Explanation += " Spork runs the same. The field notes were measured on another device, so a number in a finding may not fit this one."
			case machine.VerdictSparkWSL2:
				r.Status, r.Summary = apitypes.DoctorInfo, "This is an RTX Spark under WSL2."
				r.Explanation += " WSL2 does not show Linux the model of the device, so Spork cannot say whether it is tested on it. Basalt is the only engine that Spork installs here."
			case machine.VerdictRTXLinux:
				r.Status, r.Summary = apitypes.DoctorInfo, "This is a Linux machine with an NVIDIA RTX GPU."
				r.Explanation += " It is not an RTX Spark, so the checks for an RTX Spark are skipped. Basalt needs a Blackwell GPU there. Basalt is the only engine that Spork installs on Linux."
			case machine.VerdictNotSpark:
				r.Status, r.Summary = apitypes.DoctorWarn, "This machine is not an RTX Spark."
				r.Explanation += " Spork is made for the RTX Spark. It runs here, but the memory, driver and runtime checks do not apply, and Spork makes no promise about this machine."
			default:
				r.Status, r.Summary = apitypes.DoctorWarn, "Spork cannot tell whether this machine is an RTX Spark."
				r.Explanation += " The memory, driver and runtime checks need the answer, so they are skipped."
			}
			return r
		},
	}
}

// identityEvidence returns the facts behind the verdict: the device, the
// version of Windows and the GPU. Each is a product name or a version. The
// profile holds no serial number, user name or host name. On Linux the
// profile has no version of Windows, so the row is left out there.
func identityEvidence(p machine.Profile, linux bool) []apitypes.DoctorEvidence {
	const notRead = "not read"
	device, windows, gpu := notRead, notRead, notRead
	if p.Device != nil {
		device = strings.TrimSpace(p.Device.Maker + " " + p.Device.Model)
		if device == "" {
			device = "no name in the firmware"
		}
	}
	if p.Windows != nil {
		windows = fmt.Sprintf("%s build %d, %s", p.Windows.Version, p.Windows.Build, p.Windows.Architecture)
	}
	if p.GPU != nil {
		gpu = p.GPU.Name
		if gpu == "" {
			gpu = "no name from the driver"
		}
	}
	evidence := []apitypes.DoctorEvidence{{Label: "device", Value: device}}
	if !linux {
		evidence = append(evidence, apitypes.DoctorEvidence{Label: "windows", Value: windows})
	}
	evidence = append(evidence, apitypes.DoctorEvidence{Label: "gpu", Value: gpu})
	return append(evidence, keptGPUEvidence(p)...)
}

// keptGPUEvidence returns the row that says how old the GPU facts are, when the
// NVIDIA tool did not answer in time and the profile holds the facts of an
// earlier read (D1560). It returns nil for the facts of this read.
func keptGPUEvidence(p machine.Profile) []apitypes.DoctorEvidence {
	if p.DevicesReadAt == nil {
		return nil
	}
	return []apitypes.DoctorEvidence{{Label: "GPU facts",
		Value: ageText(p.ReadAt.Sub(*p.DevicesReadAt)) + " old, because the NVIDIA tool did not answer in time"}}
}

// ageText writes an age in its largest whole unit: minutes, hours or days. An
// age below one minute, also a negative one, is "less than a minute": two reads
// that overlap can give a negative age, and the text never shows a minus sign.
func ageText(age time.Duration) string {
	if age < time.Minute {
		return "less than a minute"
	}
	count, unit := int(age/time.Minute), "minute"
	switch {
	case age >= 48*time.Hour:
		count, unit = int(age/(24*time.Hour)), "day"
	case age >= time.Hour:
		count, unit = int(age/time.Hour), "hour"
	}
	if count != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", count, unit)
}

// absentText returns the reason why a part of the profile is missing.
func absentText(a *machine.Absent) string {
	if a == nil {
		return "The profile does not say why."
	}
	return a.Message
}

// sizeText writes a count of bytes as the workbench writes a size.
func sizeText(n int64) string {
	if s, ok := units.Bytes(n); ok {
		return s.String()
	}
	return fmt.Sprintf("%d bytes", n)
}

// clampBytes turns a count of bytes of Windows into an int64. No real count
// is larger than the largest int64.
func clampBytes(n uint64) int64 {
	if n > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(n)
}

// yesNo writes a yes or a no.
func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
