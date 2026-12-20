package doctor

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/winsys"
)

// wifiNote is the field note of device.wifi: the Wi-Fi adapter of an RTX
// Spark can stop with code 10 after many standby cycles.
const wifiNote = "FN-14"

// wifiExplanation says what to do about a problem code that is not 10.
const wifiExplanation = "Windows records a problem code for the adapter, and the adapter may not work. " +
	"Device Manager shows the same code on the adapter, with what Windows knows about it. Spork changes no device."

// wifiRestart says what to do about code 10 (FN-14).
const wifiRestart = "Code 10 means that Windows cannot start the adapter. " +
	"The Wi-Fi adapter of an RTX Spark can stop with code 10 after many standby cycles. Restart Windows to bring it back. "

// deviceWifi reports a network adapter that Windows records with a problem
// (FN-14). It reads the present adapters, physical and virtual, and changes
// nothing: it restarts, enables or disables no device.
//
// A disabled adapter (code 22) is not a problem: the user or a program
// turned it off. An adapter without a network connection has no problem
// code at all.
func deviceWifi(read func() ([]winsys.NetAdapter, error)) Check {
	return Check{
		ID: "device.wifi", Title: "The network adapters work", Group: GroupMachine,
		Run: func(context.Context) Result {
			if read == nil {
				return Result{Status: apitypes.DoctorInfo, Summary: "Spork has no reader of the network adapters here, so it cannot tell."}
			}
			adapters, err := read()
			switch {
			case errors.Is(err, winsys.ErrUnsupported):
				return Result{Status: apitypes.DoctorInfo, Summary: "This check reads the devices of Windows, and this system is not Windows."}
			case err != nil:
				return Result{Status: apitypes.DoctorInfo, Summary: "Spork could not read the network adapters of Windows, so it cannot tell.",
					Evidence: errorEvidence(err)}
			}
			return wifiResult(adapters)
		},
	}
}

// wifiResult grades the adapters of device.wifi. It warns for every adapter
// with a problem code other than winsys.ProblemDisabled, in the order that
// Windows gives. A disabled adapter appears in the evidence only.
func wifiResult(adapters []winsys.NetAdapter) Result {
	evidence := []apitypes.DoctorEvidence{{Label: "adapters present", Value: strconv.Itoa(len(adapters))}}
	var problems []string
	failedStart := false
	for _, a := range adapters {
		if !a.HasProblem {
			continue
		}
		name := adapterName(a)
		if a.ProblemCode == winsys.ProblemDisabled {
			evidence = append(evidence, apitypes.DoctorEvidence{Label: name, Value: "disabled (code 22)"})
			continue
		}
		problems = append(problems, fmt.Sprintf("%s (code %d)", name, a.ProblemCode))
		evidence = append(evidence, apitypes.DoctorEvidence{Label: name, Value: fmt.Sprintf("problem, code %d", a.ProblemCode)})
		if a.ProblemCode == winsys.ProblemFailedStart {
			failedStart = true
		}
	}
	if len(problems) == 0 {
		return Result{Status: apitypes.DoctorOK, Summary: "No network adapter reports a problem.", Evidence: evidence}
	}
	summary := "A network adapter reports a problem: " + problems[0] + "."
	if len(problems) > 1 {
		summary = fmt.Sprintf("%d network adapters report a problem: %s.", len(problems), strings.Join(problems, "; "))
	}
	explanation := wifiExplanation
	if failedStart {
		explanation = wifiRestart + wifiExplanation
	}
	return Result{Status: apitypes.DoctorWarn, Summary: summary, Explanation: explanation, Evidence: evidence, FieldNote: wifiNote}
}

// adapterName names an adapter in a finding: its description as Windows
// gives it, or a stand-in when Windows gives none.
func adapterName(a winsys.NetAdapter) string {
	if a.Description == "" {
		return "an adapter without a name"
	}
	return a.Description
}
