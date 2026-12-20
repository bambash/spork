package doctor

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/winsys"
)

// vcRuntimeDownload is the address of the installer of the Visual C++
// runtime for Arm64, from Microsoft.
const vcRuntimeDownload = "https://aka.ms/vs/17/release/vc_redist.arm64.exe"

// webView2Download is the address of the page of the WebView2 runtime, from
// Microsoft.
const webView2Download = "https://developer.microsoft.com/microsoft-edge/webview2/"

// runtimeVCRedist checks that the Visual C++ runtime for Arm64 is installed.
// Programs built with Visual C++ need it, and the Windows builds of the
// engines usually are. It reads what the installer recorded in the
// registry. It applies on Windows on Arm only, because only that needs the
// Arm64 runtime.
func runtimeVCRedist(profile *profileSource, read func() (winsys.VCRuntime, error)) Check {
	return Check{
		ID: "runtime.vcredist", Title: "The Visual C++ runtime is installed", Group: GroupRuntimes,
		Run: func(ctx context.Context) Result {
			p, err := profile.get(ctx)
			switch {
			case err != nil:
				return Result{Status: apitypes.DoctorInfo, Summary: "Spork could not read the machine profile, so it skips this check.",
					Explanation: seeIdentity}
			case p.Windows == nil:
				return Result{Status: apitypes.DoctorInfo, Summary: "This check is for Windows on Arm, and Spork could not read the version of Windows.",
					Explanation: absentText(p.WindowsAbsent)}
			case p.Windows.Architecture != machine.ArchARM64:
				return Result{Status: apitypes.DoctorInfo, Summary: "This check is for Windows on Arm, and this Windows runs on another processor."}
			case read == nil:
				return Result{Status: apitypes.DoctorWarn, Summary: "Spork has no reader of the Visual C++ runtime, so it cannot tell.",
					Explanation: "This is a fault in Spork."}
			}
			rt, err := read()
			switch {
			case errors.Is(err, winsys.ErrUnsupported):
				return Result{Status: apitypes.DoctorInfo, Summary: "This check reads the registry of Windows, and this system is not Windows."}
			case err != nil:
				return Result{Status: apitypes.DoctorWarn, Summary: "Spork could not read whether the Visual C++ runtime is installed.",
					Explanation: "Run the doctor again in a moment.",
					Evidence:    []apitypes.DoctorEvidence{{Label: "error", Value: err.Error()}}}
			}
			if rt.Installed != 1 {
				return Result{Status: apitypes.DoctorWarn, Summary: "The Visual C++ runtime for Arm64 is not installed.",
					Explanation: "Programs built with Visual C++ do not start without it, and the Windows builds of the engines usually are. " +
						"Download the installer from Microsoft at " + vcRuntimeDownload + ", run it, and run the doctor again.",
					Evidence: []apitypes.DoctorEvidence{{Label: "installed", Value: "no"}, {Label: "download", Value: vcRuntimeDownload}}}
			}
			version := strings.TrimPrefix(strings.TrimSpace(rt.Version), "v")
			if version == "" {
				version = "not given"
			}
			return Result{Status: apitypes.DoctorOK, Summary: fmt.Sprintf("The Visual C++ runtime for Arm64 is installed, version %s.", version),
				Evidence: []apitypes.DoctorEvidence{{Label: "installed", Value: "yes"}, {Label: "version", Value: version}}}
		},
	}
}

// runtimeWebView2 checks that the WebView2 runtime is installed. The window
// of the Spork app needs it; the workbench in a browser does not. It reads
// the versions that the installer recorded for the machine and for the
// user.
func runtimeWebView2(read func() (winsys.WebView2Runtime, error)) Check {
	return Check{
		ID: "runtime.webview2", Title: "The WebView2 runtime is installed", Group: GroupRuntimes,
		Run: func(context.Context) Result {
			if read == nil {
				return Result{Status: apitypes.DoctorWarn, Summary: "Spork has no reader of the WebView2 runtime, so it cannot tell.",
					Explanation: "This is a fault in Spork."}
			}
			rt, err := read()
			switch {
			case errors.Is(err, winsys.ErrUnsupported):
				return Result{Status: apitypes.DoctorInfo, Summary: "This check reads the registry of Windows, and this system is not Windows."}
			case err != nil:
				return Result{Status: apitypes.DoctorWarn, Summary: "Spork could not read whether the WebView2 runtime is installed.",
					Explanation: "Run the doctor again in a moment.",
					Evidence:    []apitypes.DoctorEvidence{{Label: "error", Value: err.Error()}}}
			}
			version := webView2Version(rt)
			if version == "" {
				return Result{Status: apitypes.DoctorWarn, Summary: "The WebView2 runtime is not installed.",
					Explanation: "The window of the Spork app shows the workbench with WebView2. The workbench in a browser works without it. " +
						"Windows 11 usually has the runtime. Get it from Microsoft at " + webView2Download + ".",
					Evidence: []apitypes.DoctorEvidence{{Label: "installed", Value: "no"}, {Label: "download", Value: webView2Download}}}
			}
			return Result{Status: apitypes.DoctorOK, Summary: fmt.Sprintf("The WebView2 runtime is installed, version %s.", version),
				Evidence: []apitypes.DoctorEvidence{{Label: "installed", Value: "yes"}, {Label: "version", Value: version}}}
		},
	}
}

// webView2Version returns the installed version of the WebView2 runtime,
// the one for the machine first, or empty when neither is installed. The
// installer leaves an empty version or "0.0.0.0" after an uninstall.
func webView2Version(rt winsys.WebView2Runtime) string {
	for _, v := range []string{rt.Machine, rt.User} {
		v = strings.TrimSpace(v)
		if v != "" && v != "0.0.0.0" {
			return v
		}
	}
	return ""
}
