package config

import (
	"fmt"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"unicode"
)

// Validate returns everything that is wrong with the values of c, in the
// order of the settings, and nil when Spork can run with c. Every Problem
// has a stable code and names a setting that the user can change.
//
// Validate reads c and nothing else: no disk, no network, no name lookup. A
// models folder must be a full path; it does not have to exist.
func (c Config) Validate() []Problem {
	return c.validate(runtime.GOOS)
}

// validate judges paths by the rules of goos, so a test can run the rules
// of every system on any system.
func (c Config) validate(goos string) []Problem {
	var problems []Problem
	add := func(code, key, format string, args ...any) {
		problems = append(problems, problemf(code, key, format, args...))
	}
	folder := func(key, name, dir string) {
		switch {
		case strings.ContainsFunc(dir, unicode.IsControl):
			// No folder name on Windows can hold a control character. One
			// gets into a path when the config file has the path in double
			// quotes, where TOML reads \t, \n and their like as escapes.
			add(CodeInvalidPath, key, "%s holds a control character, such as a tab or a line break. In the config file, a backslash in double quotes starts an escape: write a path in single quotes.", name)
		case !isAbs(goos, dir):
			add(CodePathNotAbsolute, key, "%s is %s, which is not a full path. Give the folder with its drive or its root.", name, quote(dir))
		}
	}

	// Find the numbers that their settings take before any rule runs. The
	// limits must hold the number, and a listener must not be on the default
	// port of HTTP. The rules that compare ports run only on such numbers,
	// so one wrong number gives one problem.
	all := describeAll()
	values := settings(&c)
	within := make(map[string]bool, len(all))
	for i, d := range all {
		if n, ok := values[i].value.Interface().(int); ok {
			within[d.Key] = d.holds(n) && !onHTTPDefaultPort(d.Key, n)
		}
	}
	first, last := c.Engines.PortMin, c.Engines.PortMax
	rangeOK := within["engines.port_min"] && within["engines.port_max"] && first <= last
	// A listener inside the engine range is a problem of the listener's
	// port: that is the setting a user changes to end it.
	listener := func(key string, value int) {
		if rangeOK && within[key] && value >= first && value <= last {
			add(CodePortRangeInvalid, key, "The engine port range, %d to %d, holds %s (%d). Move the range or the port.", first, last, key, value)
		}
	}

	for i, d := range all {
		// The choices and the limits come from the description, so Validate
		// enforces exactly what Describe reports. A listener on the default
		// port of HTTP is the one number that the limits hold and Validate
		// refuses.
		switch v := values[i].value.Interface().(type) {
		case int:
			switch {
			case onHTTPDefaultPort(d.Key, v):
				add(CodePortHTTPDefault, d.Key, "%s is %d. Browsers and many other clients leave port %d out of the address that they send, and Spork refuses a request whose address has no port. Use another port.", d.Key, v, v)
			case !within[d.Key]:
				problems = append(problems, d.outOfRange(v))
			}
		case string:
			if len(d.Choices) > 0 && !slices.Contains(d.Choices, v) {
				add(CodeInvalidChoice, d.Key, "%s is %s. Use one of: %s.", d.Key, quote(v), strings.Join(d.Choices, ", "))
			}
		case []string:
			// A list with choices takes each choice once at most.
			if len(d.Choices) > 0 {
				seen := map[string]bool{}
				for n, entry := range v {
					switch {
					case !slices.Contains(d.Choices, entry):
						add(CodeInvalidChoice, d.Key, "Entry %d of %s is %s. Use one of: %s.", n+1, d.Key, quote(entry), strings.Join(d.Choices, ", "))
					case seen[entry]:
						add(CodeRepeatedEntry, d.Key, "Entry %d of %s is %s, which is in the list already. Name each value once.", n+1, d.Key, quote(entry))
					}
					seen[entry] = true
				}
			}
		}

		// The rules that the description of one setting cannot hold.
		switch d.Key {
		case "control.host":
			// The control listener holds 127.0.0.1 or every IPv4 address. A
			// single address of the network is refused: the listener would not
			// hold 127.0.0.1, and the command line reaches the daemon there
			// only.
			addr, err := netip.ParseAddr(c.Control.Host)
			switch {
			case err != nil || !addr.Is4() || (!addr.IsLoopback() && !addr.IsUnspecified()):
				add(CodeInvalidHost, d.Key, "control.host is %s. Use 127.0.0.1 to serve this machine only, or 0.0.0.0 to serve every network address of this machine.", quote(c.Control.Host))
			case addr.IsUnspecified() && !c.Control.LAN:
				add(CodeLANRequiredForHost, d.Key, "control.host is 0.0.0.0, which other machines can reach, and control.lan is false. Set control.lan to true first, or use 127.0.0.1.")
			}

		case "control.port":
			listener(d.Key, c.Control.Port)
			// In network mode the workbench serves HTTPS on this port. A
			// browser leaves port 443 out of an https address, and Spork
			// refuses a request whose Host has no port, so 443 cannot work.
			if c.Control.LAN && c.Control.Port == httpsDefaultPort {
				add(CodePortHTTPSDefault, d.Key, "control.port is 443 and control.lan is true. Browsers leave port 443 out of an https address, and Spork refuses a request whose address has no port. Use another port.")
			}

		case "gateway.host":
			// The host must be an IP address, so that "is it loopback" has
			// one answer that needs no name lookup. A name such as localhost
			// resolves to whatever the machine's hosts file says.
			// A loopback address that the gateway does not hold, and an address
			// with a zone, are refused here, so that the file cannot hold them.
			// The rule must match the bind in gateway.Listen.
			if addr, err := netip.ParseAddr(c.Gateway.Host); err != nil {
				add(CodeInvalidHost, d.Key, "gateway.host is %s, which is not an IP address. Use 127.0.0.1 to serve this machine only.", quote(c.Gateway.Host))
			} else if addr.Zone() != "" {
				add(CodeInvalidHost, d.Key, "gateway.host is %s, which has a zone. The gateway holds no address with a zone. Use 127.0.0.1 to serve this machine only, or 0.0.0.0 to serve every IPv4 address of this machine.", quote(c.Gateway.Host))
			} else if addr.IsLoopback() && !heldLoopback(addr) {
				add(CodeInvalidHost, d.Key, "gateway.host is %s, a loopback address that the gateway does not hold. Use 127.0.0.1 to serve this machine only.", c.Gateway.Host)
			} else if !addr.IsLoopback() && !c.Gateway.LAN {
				add(CodeLANRequiredForHost, d.Key, "gateway.host is %s, which other machines can reach, and gateway.lan is false. Set gateway.lan to true first, or use 127.0.0.1.", c.Gateway.Host)
			}

		case "gateway.port":
			if within["control.port"] && within[d.Key] && c.Control.Port == c.Gateway.Port {
				add(CodePortsEqual, d.Key, "control.port and gateway.port are both %d. Give each listener its own port.", c.Gateway.Port)
			}
			listener(d.Key, c.Gateway.Port)

		case "network.addresses":
			// The list is checked as a whole first: a list that is too long
			// gets one problem, and its entries are not read.
			if len(c.Network.Addresses) > MaxNetworkAddresses {
				add(CodeTooManyEntries, d.Key, "network.addresses has %d entries. Use at most %d.", len(c.Network.Addresses), MaxNetworkAddresses)
				break
			}
			seen := map[netip.Addr]bool{}
			for n, entry := range c.Network.Addresses {
				addr, ok := networkAddress(entry)
				switch {
				case !ok:
					add(CodeInvalidAddress, d.Key, "Entry %d of network.addresses is %s. Use a private IPv4 address without a port, such as 192.168.1.20. The ranges are 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10, and 169.254.0.0/16.", n+1, quote(entry))
				case seen[addr]:
					add(CodeRepeatedEntry, d.Key, "Entry %d of network.addresses is %s, which is in the list already. Name each value once.", n+1, quote(entry))
				default:
					seen[addr] = true
				}
			}

		case "models.dir":
			if c.Models.Dir != "" {
				folder(d.Key, d.Key, c.Models.Dir)
			}

		case "models.extra_dirs":
			for n, dir := range c.Models.ExtraDirs {
				folder(d.Key, fmt.Sprintf("Entry %d of %s", n+1, d.Key), dir)
			}

		case "engines.port_min":
			if within[d.Key] && within["engines.port_max"] && first > last {
				add(CodePortRangeInvalid, d.Key, "The engine port range is empty: engines.port_min is %d and engines.port_max is %d. Make engines.port_max the larger one.", first, last)
			}

		case "engines.dirs":
			for n, dir := range c.Engines.Dirs {
				folder(d.Key, fmt.Sprintf("Entry %d of %s", n+1, d.Key), dir)
			}

		case "engines.cublas_dir":
			if dir := c.Engines.CublasDir; dir != "" {
				folder(d.Key, d.Key, dir)
				if goos == "linux" && strings.ContainsAny(dir, ":;$") {
					add(CodeInvalidPath, d.Key, "%s holds a colon, a semicolon or a dollar sign. The loader of Linux cannot take such a folder. Use a folder without these characters.", d.Key)
				}
			}

		default:
			// The repository of an engine. Empty means the default repository.
			if strings.HasPrefix(d.Key, "engines.repos.") {
				if text, ok := values[i].value.Interface().(string); ok {
					if p, bad := repositoryProblem(d.Key, text); bad {
						problems = append(problems, p)
					}
				}
			}
		}
	}

	return problems
}

// httpDefaultPort is the default port of HTTP. Browsers and many other
// clients leave it out of the Host header and out of the Origin header of a
// request. Each listener compares those headers with the address and the
// port that it holds, so a listener on this port would refuse the request.
const httpDefaultPort = 80

// httpsDefaultPort is the default port of HTTPS. A browser leaves it out of an
// https address, so the workbench on the network cannot be opened on it.
const httpsDefaultPort = 443

// onHTTPDefaultPort reports whether key is the port of a listener and value
// is the default port of HTTP. The rule is for the two listeners only: they
// are the ports on which Spork checks those headers.
func onHTTPDefaultPort(key string, value int) bool {
	return value == httpDefaultPort && (key == "control.port" || key == "gateway.port")
}

// heldLoopback reports whether the gateway holds the loopback address. It
// holds 127.0.0.1 and ::1 only, and an IPv4 address in its IPv6 form counts
// as the IPv4 address. A zone is part of the address, so ::1%eth0 is not
// held. This is the rule of gateway.Listen. The two tables stay apart,
// because this package does not import the gateway.
func heldLoopback(addr netip.Addr) bool {
	if addr.Zone() != "" {
		return false
	}
	a := addr.Unmap()
	return a == netip.AddrFrom4([4]byte{127, 0, 0, 1}) || a == netip.IPv6Loopback()
}
