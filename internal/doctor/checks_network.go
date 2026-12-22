package doctor

import (
	"context"
	"net/netip"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// networkGuide is the part of the install guide that shows how another device
// reaches Spork under WSL2.
const networkGuide = "https://github.com/bambash/spork/blob/main/docs/guide/install.md#reach-spork-under-wsl2-from-another-device"

// needsForward reports whether another device may reach Spork through an
// address that Linux does not hold. That is a listener that is not on
// loopback and that the config admits to the network. A list of further
// addresses in network.addresses already names such an address, so the
// check then has nothing to add.
func needsForward(cfg config.Config) bool {
	if len(cfg.Network.Addrs()) > 0 {
		return false
	}
	return reachedFromOthers(cfg.Gateway.Host, cfg.Gateway.LAN) || reachedFromOthers(cfg.Control.Host, cfg.Control.LAN)
}

// reachedFromOthers reports whether a listener on host, with the LAN setting
// lan, takes requests from other devices.
func reachedFromOthers(host string, lan bool) bool {
	addr, err := netip.ParseAddr(host)
	return lan && err == nil && !addr.IsLoopback()
}

// networkWSL2 says what another device needs to reach Spork under WSL2. The
// check cannot see Windows, so it never says whether a port is forwarded or
// whether the network is mirrored. It says what each network needs. Its
// finding is information, and it lowers no grade.
func networkWSL2(profile *profileSource) Check {
	return Check{
		ID: "network.wsl2", Title: "The network under WSL2", Group: GroupEnv,
		Run: func(ctx context.Context) Result {
			p, err := profile.get(ctx)
			wsl2, known := underWSL2(p)
			switch {
			case err != nil || !known:
				return Result{Status: apitypes.DoctorInfo,
					Summary: "Spork could not read the system, so it cannot tell whether it runs under WSL2."}
			case !wsl2:
				return Result{Status: apitypes.DoctorOK,
					Summary: "Spork does not run under WSL2, so WSL2 needs no forwarded port."}
			}
			return Result{Status: apitypes.DoctorInfo,
				Summary: "Under the default network of WSL2, another device needs a forwarded port on Windows.",
				Explanation: "Forward the port on Windows, and name the address of Windows in network.addresses. " +
					"With the mirrored network of WSL2, you need neither. Spork cannot tell which network WSL2 uses, " +
					"so this note also shows with the mirrored network. The guide shows the steps: " + networkGuide + "."}
		},
	}
}
