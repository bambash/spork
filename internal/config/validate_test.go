package config

import (
	"fmt"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// found is the part of a Problem that a test pins: the stable code and the
// setting.
type found struct {
	code string
	key  string
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		goos   string
		change func(c *Config)
		want   []found
		// says are parts that the messages must hold.
		says []string
	}{
		// Ports.
		{
			name:   "a port of zero",
			change: func(c *Config) { c.Control.Port = 0 },
			want:   []found{{CodePortOutOfRange, "control.port"}},
			says:   []string{"control.port is 0", "1 to 65535"},
		},
		{
			name:   "a port above the last one",
			change: func(c *Config) { c.Gateway.Port = 65536 },
			want:   []found{{CodePortOutOfRange, "gateway.port"}},
			says:   []string{"gateway.port is 65536"},
		},
		{
			name:   "a negative port",
			change: func(c *Config) { c.Engines.PortMax = -1 },
			want:   []found{{CodePortOutOfRange, "engines.port_max"}},
			says:   []string{"engines.port_max is -1"},
		},
		{
			name:   "the first and the last port are good",
			change: func(c *Config) { c.Control.Port, c.Gateway.Port = 1, 65535 },
		},
		{
			name: "every port out of range gives one problem each and no other",
			change: func(c *Config) {
				c.Control.Port, c.Gateway.Port, c.Engines.PortMin, c.Engines.PortMax = 0, 0, 70000, 0
			},
			want: []found{
				{CodePortOutOfRange, "control.port"},
				{CodePortOutOfRange, "gateway.port"},
				{CodePortOutOfRange, "engines.port_min"},
				{CodePortOutOfRange, "engines.port_max"},
			},
		},
		{
			name:   "control and gateway on one port",
			change: func(c *Config) { c.Control.Port = c.Gateway.Port },
			want:   []found{{CodePortsEqual, "gateway.port"}},
			says:   []string{"control.port and gateway.port are both 7775"},
		},
		// A listener on the default port of HTTP has that one problem. The
		// rules that compare ports pass over it.
		{
			name:   "both listeners on port 80 give one problem each and no other",
			change: func(c *Config) { c.Control.Port, c.Gateway.Port = 80, 80 },
			want: []found{
				{CodePortHTTPDefault, "control.port"},
				{CodePortHTTPDefault, "gateway.port"},
			},
			says: []string{"control.port is 80", "gateway.port is 80"},
		},
		{
			name: "a listener on port 80 is not compared with the engine range",
			change: func(c *Config) {
				c.Engines.PortMin, c.Engines.PortMax, c.Gateway.Port = 70, 90, 80
			},
			want: []found{{CodePortHTTPDefault, "gateway.port"}},
		},
		{
			name:   "the engine range can hold port 80",
			change: func(c *Config) { c.Engines.PortMin, c.Engines.PortMax = 80, 90 },
		},
		// The engine port range.
		{
			name:   "the engine range is reversed",
			change: func(c *Config) { c.Engines.PortMin, c.Engines.PortMax = 7799, 7781 },
			want:   []found{{CodePortRangeInvalid, "engines.port_min"}},
			says:   []string{"engines.port_min is 7799", "engines.port_max is 7781"},
		},
		{
			name:   "an engine range of one port is good",
			change: func(c *Config) { c.Engines.PortMin, c.Engines.PortMax = 7781, 7781 },
		},
		// A listener inside the range is a problem of the listener's port.
		{
			name:   "the engine range holds the control port",
			change: func(c *Config) { c.Control.Port = 7790 },
			want:   []found{{CodePortRangeInvalid, "control.port"}},
			says:   []string{"The engine port range, 7781 to 7799, holds control.port (7790). Move the range or the port."},
		},
		{
			name:   "the engine range starts at the gateway port",
			change: func(c *Config) { c.Gateway.Port = 7781 },
			want:   []found{{CodePortRangeInvalid, "gateway.port"}},
			says:   []string{"The engine port range, 7781 to 7799, holds gateway.port (7781). Move the range or the port."},
		},
		{
			name:   "the engine range ends at the control port",
			change: func(c *Config) { c.Engines.PortMin, c.Engines.PortMax = 7777, 7780; c.Control.Port = 7780 },
			want:   []found{{CodePortRangeInvalid, "control.port"}},
			says:   []string{"control.port (7780)"},
		},
		{
			name:   "the engine range holds both listeners",
			change: func(c *Config) { c.Engines.PortMin, c.Control.Port = 7770, 7776 },
			want: []found{
				{CodePortRangeInvalid, "control.port"},
				{CodePortRangeInvalid, "gateway.port"},
			},
			says: []string{"7770 to 7799, holds control.port (7776)", "7770 to 7799, holds gateway.port (7775)"},
		},
		{
			name: "both listeners on one port inside the range",
			change: func(c *Config) {
				c.Control.Port, c.Gateway.Port = 7790, 7790
			},
			want: []found{
				{CodePortRangeInvalid, "control.port"},
				{CodePortsEqual, "gateway.port"},
				{CodePortRangeInvalid, "gateway.port"},
			},
		},
		{
			name: "a reversed range holds nothing",
			change: func(c *Config) {
				c.Engines.PortMin, c.Engines.PortMax = 7780, 7770
			},
			want: []found{{CodePortRangeInvalid, "engines.port_min"}},
		},
		{
			name: "a listener is not compared with a range that is out of range",
			change: func(c *Config) {
				c.Engines.PortMin, c.Engines.PortMax = 0, 7799
			},
			want: []found{{CodePortOutOfRange, "engines.port_min"}},
		},
		{
			name:   "the engine range ends just below the listeners",
			change: func(c *Config) { c.Engines.PortMin, c.Engines.PortMax = 7700, 7774 },
		},
		// The control host and its LAN switch.
		{
			name:   "the control listener on every address with its switch",
			change: func(c *Config) { c.Control.Host, c.Control.LAN = "0.0.0.0", true },
		},
		{
			name:   "the control listener on every address without its switch",
			change: func(c *Config) { c.Control.Host = "0.0.0.0" },
			want:   []found{{CodeLANRequiredForHost, "control.host"}},
			says:   []string{"control.host is 0.0.0.0", "control.lan"},
		},
		{
			name:   "another loopback address for the control listener",
			change: func(c *Config) { c.Control.Host = "127.0.0.2" },
		},
		{
			name:   "the control switch alone",
			change: func(c *Config) { c.Control.LAN = true },
		},
		{
			name:   "one address of the network for the control listener",
			change: func(c *Config) { c.Control.Host, c.Control.LAN = "192.168.7.20", true },
			want:   []found{{CodeInvalidHost, "control.host"}},
			says:   []string{`control.host is "192.168.7.20"`, "0.0.0.0"},
		},
		{
			name:   "a name for the control listener",
			change: func(c *Config) { c.Control.Host = "localhost" },
			want:   []found{{CodeInvalidHost, "control.host"}},
		},
		{
			name:   "an IPv6 address for the control listener",
			change: func(c *Config) { c.Control.Host, c.Control.LAN = "::", true },
			want:   []found{{CodeInvalidHost, "control.host"}},
		},
		{
			name:   "no control host",
			change: func(c *Config) { c.Control.Host = "" },
			want:   []found{{CodeInvalidHost, "control.host"}},
		},
		// The gateway host and the LAN switch.
		{
			name:   "every address without the LAN switch",
			change: func(c *Config) { c.Gateway.Host = "0.0.0.0" },
			want:   []found{{CodeLANRequiredForHost, "gateway.host"}},
			says:   []string{"gateway.host is 0.0.0.0", "gateway.lan"},
		},
		{
			name:   "an address of the network without the LAN switch",
			change: func(c *Config) { c.Gateway.Host = "192.168.7.20" },
			want:   []found{{CodeLANRequiredForHost, "gateway.host"}},
		},
		{
			name:   "every IPv6 address without the LAN switch",
			change: func(c *Config) { c.Gateway.Host = "::" },
			want:   []found{{CodeLANRequiredForHost, "gateway.host"}},
		},
		{
			name:   "every address with the LAN switch",
			change: func(c *Config) { c.Gateway.Host, c.Gateway.LAN = "0.0.0.0", true },
		},
		{
			name:   "an address of the network with the LAN switch",
			change: func(c *Config) { c.Gateway.Host, c.Gateway.LAN = "192.168.7.20", true },
		},
		{
			name:   "another loopback address",
			change: func(c *Config) { c.Gateway.Host = "127.8.9.10" },
			want:   []found{{CodeInvalidHost, "gateway.host"}},
			says:   []string{"gateway.host is 127.8.9.10", "loopback address that the gateway does not hold", "127.0.0.1"},
		},
		{
			name:   "another loopback address with the LAN switch",
			change: func(c *Config) { c.Gateway.Host, c.Gateway.LAN = "127.0.0.2", true },
			want:   []found{{CodeInvalidHost, "gateway.host"}},
		},
		{
			name:   "another loopback address in its IPv6 form",
			change: func(c *Config) { c.Gateway.Host, c.Gateway.LAN = "::ffff:127.0.0.2", true },
			want:   []found{{CodeInvalidHost, "gateway.host"}},
		},
		{
			name:   "the IPv6 loopback address with a zone",
			change: func(c *Config) { c.Gateway.Host, c.Gateway.LAN = "::1%eth0", true },
			want:   []found{{CodeInvalidHost, "gateway.host"}},
			says:   []string{"has a zone"},
		},
		{
			name:   "a link-local address with a zone and the LAN switch",
			change: func(c *Config) { c.Gateway.Host, c.Gateway.LAN = "fe80::1%eth0", true },
			want:   []found{{CodeInvalidHost, "gateway.host"}},
			says:   []string{`gateway.host is "fe80::1%eth0"`, "has a zone", "127.0.0.1", "0.0.0.0"},
		},
		{
			name:   "a link-local address with a zone without the LAN switch",
			change: func(c *Config) { c.Gateway.Host = "fe80::1%eth0" },
			want:   []found{{CodeInvalidHost, "gateway.host"}},
			says:   []string{"has a zone"},
		},
		{
			name:   "an IPv4 address in its IPv6 form with a zone",
			change: func(c *Config) { c.Gateway.Host, c.Gateway.LAN = "::ffff:192.0.2.10%eth0", true },
			want:   []found{{CodeInvalidHost, "gateway.host"}},
			says:   []string{"has a zone"},
		},
		{
			name:   "a zone with a line break",
			change: func(c *Config) { c.Gateway.Host, c.Gateway.LAN = "fe80::1%a\nb", true },
			want:   []found{{CodeInvalidHost, "gateway.host"}},
			says:   []string{"has a zone", `\n`},
		},
		{
			name:   "the IPv6 loopback address",
			change: func(c *Config) { c.Gateway.Host = "::1" },
		},
		{
			name:   "the IPv4 loopback address in its IPv6 form",
			change: func(c *Config) { c.Gateway.Host = "::ffff:127.0.0.1" },
		},
		{
			name:   "an address of the network in its IPv6 form without the LAN switch",
			change: func(c *Config) { c.Gateway.Host = "::ffff:192.168.7.20" },
			want:   []found{{CodeLANRequiredForHost, "gateway.host"}},
		},
		{
			name:   "loopback with the LAN switch on",
			change: func(c *Config) { c.Gateway.LAN = true },
		},
		{
			name:   "a host name",
			change: func(c *Config) { c.Gateway.Host = "localhost" },
			want:   []found{{CodeInvalidHost, "gateway.host"}},
			says:   []string{`gateway.host is "localhost"`, "IP address"},
		},
		{
			name:   "a host name with the LAN switch",
			change: func(c *Config) { c.Gateway.Host, c.Gateway.LAN = "kitchen.example", true },
			want:   []found{{CodeInvalidHost, "gateway.host"}},
		},
		{
			name:   "an empty host",
			change: func(c *Config) { c.Gateway.Host = "" },
			want:   []found{{CodeInvalidHost, "gateway.host"}},
		},
		{
			name:   "an address with a port",
			change: func(c *Config) { c.Gateway.Host = "127.0.0.1:7775" },
			want:   []found{{CodeInvalidHost, "gateway.host"}},
		},
		{
			name:   "an IPv6 address in brackets",
			change: func(c *Config) { c.Gateway.Host = "[::1]" },
			want:   []found{{CodeInvalidHost, "gateway.host"}},
		},
		// Choices.
		{
			name:   "a lid policy that does not exist",
			change: func(c *Config) { c.Power.LidPolicy = "sleep" },
			want:   []found{{CodeInvalidChoice, "power.lid_policy"}},
			says:   []string{`power.lid_policy is "sleep"`, "warn, unload, ignore"},
		},
		{
			name:   "a lid policy in other letter case",
			change: func(c *Config) { c.Power.LidPolicy = "Warn" },
			want:   []found{{CodeInvalidChoice, "power.lid_policy"}},
		},
		{
			name:   "an empty theme",
			change: func(c *Config) { c.UI.Theme = "" },
			want:   []found{{CodeInvalidChoice, "ui.theme"}},
			says:   []string{`ui.theme is ""`, "system, linen, cast-iron"},
		},
		{
			name:   "a theme with an underscore",
			change: func(c *Config) { c.UI.Theme = "cast_iron" },
			want:   []found{{CodeInvalidChoice, "ui.theme"}},
		},
		{
			name:   "every lid policy and theme that exists",
			change: func(c *Config) { c.Power.LidPolicy, c.UI.Theme = LidIgnore, ThemeCastIron },
		},
		{
			name:   "the other lid policy and theme",
			change: func(c *Config) { c.Power.LidPolicy, c.UI.Theme = LidUnload, ThemeLinen },
		},
		{
			name:   "an engine that the load on demand does not take",
			change: func(c *Config) { c.Gateway.OnDemandEngines = []string{"basalt", "fake"} },
			want:   []found{{CodeInvalidChoice, "gateway.on_demand_engines"}},
			says:   []string{`Entry 2 of gateway.on_demand_engines is "fake"`, "basalt, llamacpp, vllm"},
		},
		{
			name:   "an engine named twice",
			change: func(c *Config) { c.Gateway.OnDemandEngines = []string{"vllm", "basalt", "vllm"} },
			want:   []found{{CodeRepeatedEntry, "gateway.on_demand_engines"}},
			says:   []string{`Entry 3 of gateway.on_demand_engines is "vllm"`, "Name each value once."},
		},
		// network.addresses.
		{
			name:   "a further address of the private ranges and the link-local range",
			change: func(c *Config) { c.Network.Addresses = []string{"192.168.1.20", "10.0.0.5", "169.254.3.4"} },
		},
		{
			name:   "a further address with both listeners on loopback",
			change: func(c *Config) { c.Network.Addresses = []string{"172.16.9.9"} },
		},
		{
			name:   "a host name as a further address",
			change: func(c *Config) { c.Network.Addresses = []string{"pc.example"} },
			want:   []found{{CodeInvalidAddress, "network.addresses"}},
			says:   []string{`Entry 1 of network.addresses is "pc.example"`, "192.168.1.20", "169.254.0.0/16"},
		},
		{
			name:   "a public address as a further address",
			change: func(c *Config) { c.Network.Addresses = []string{"192.168.1.20", "8.8.8.8"} },
			want:   []found{{CodeInvalidAddress, "network.addresses"}},
			says:   []string{`Entry 2 of network.addresses is "8.8.8.8"`},
		},
		{
			name:   "a loopback address as a further address",
			change: func(c *Config) { c.Network.Addresses = []string{"127.0.0.1"} },
			want:   []found{{CodeInvalidAddress, "network.addresses"}},
		},
		{
			name:   "a wildcard as a further address",
			change: func(c *Config) { c.Network.Addresses = []string{"*"} },
			want:   []found{{CodeInvalidAddress, "network.addresses"}},
		},
		{
			name:   "a port in a further address",
			change: func(c *Config) { c.Network.Addresses = []string{"192.168.1.20:7775"} },
			want:   []found{{CodeInvalidAddress, "network.addresses"}},
		},
		{
			name:   "an IPv6 address as a further address",
			change: func(c *Config) { c.Network.Addresses = []string{"fd00::1"} },
			want:   []found{{CodeInvalidAddress, "network.addresses"}},
		},
		{
			name:   "a further address named twice",
			change: func(c *Config) { c.Network.Addresses = []string{"192.168.1.20", "192.168.1.20"} },
			want:   []found{{CodeRepeatedEntry, "network.addresses"}},
			says:   []string{`Entry 2 of network.addresses is "192.168.1.20", which is in the list already.`},
		},
		{
			name: "eight further addresses",
			change: func(c *Config) {
				c.Network.Addresses = []string{"192.168.1.1", "192.168.1.2", "192.168.1.3", "192.168.1.4",
					"192.168.1.5", "192.168.1.6", "192.168.1.7", "192.168.1.8"}
			},
		},
		{
			name: "nine further addresses give one problem",
			change: func(c *Config) {
				c.Network.Addresses = []string{"192.168.1.1", "192.168.1.2", "192.168.1.3", "192.168.1.4",
					"192.168.1.5", "192.168.1.6", "192.168.1.7", "192.168.1.8", "8.8.8.8"}
			},
			want: []found{{CodeTooManyEntries, "network.addresses"}},
			says: []string{"network.addresses has 9 entries. Use at most 8."},
		},
		{
			name:   "every engine that the load on demand takes",
			change: func(c *Config) { c.Gateway.OnDemandEngines = []string{"vllm", "llamacpp", "basalt"} },
		},
		{
			name:   "no engine",
			change: func(c *Config) { c.Gateway.OnDemandEngines = []string{} },
		},
		// Models folders.
		{
			name:   "a relative models folder",
			change: func(c *Config) { c.Models.Dir = "models" },
			want:   []found{{CodePathNotAbsolute, "models.dir"}},
			says:   []string{`models.dir is "models"`, "full path"},
		},
		{
			name:   "a models folder under the home sign",
			change: func(c *Config) { c.Models.Dir = "~/models" },
			want:   []found{{CodePathNotAbsolute, "models.dir"}},
		},
		{
			name: "a full Windows path on Windows",
			goos: "windows",
			change: func(c *Config) {
				c.Models.Dir, c.Models.ExtraDirs = `D:\Pantry`, []string{`\\pantry\share\models`, `E:/more`}
			},
		},
		{
			name:   "a path of another system on Windows",
			goos:   "windows",
			change: func(c *Config) { c.Models.Dir = "/srv/models" },
			want:   []found{{CodePathNotAbsolute, "models.dir"}},
		},
		{
			name:   "a Windows path with no drive",
			goos:   "windows",
			change: func(c *Config) { c.Models.Dir = `\Pantry` },
			want:   []found{{CodePathNotAbsolute, "models.dir"}},
		},
		{
			name:   "the message shows a Windows path as the user wrote it",
			goos:   "windows",
			change: func(c *Config) { c.Models.Dir = `Pantry\Models` },
			want:   []found{{CodePathNotAbsolute, "models.dir"}},
			says:   []string{`models.dir is "Pantry\Models"`},
		},
		{
			name:   "a full path on Linux",
			goos:   "linux",
			change: func(c *Config) { c.Models.Dir, c.Models.ExtraDirs = "/srv/models", []string{"/mnt/more"} },
		},
		{
			name:   "a Windows path on Linux",
			goos:   "linux",
			change: func(c *Config) { c.Models.Dir = `D:\Pantry` },
			want:   []found{{CodePathNotAbsolute, "models.dir"}},
		},
		{
			name:   "one extra folder is relative",
			goos:   "linux",
			change: func(c *Config) { c.Models.ExtraDirs = []string{"/srv/one", "two", "/srv/three"} },
			want:   []found{{CodePathNotAbsolute, "models.extra_dirs"}},
			says:   []string{"Entry 2 of models.extra_dirs", `"two"`},
		},
		{
			name:   "an extra folder is empty",
			goos:   "linux",
			change: func(c *Config) { c.Models.ExtraDirs = []string{""} },
			want:   []found{{CodePathNotAbsolute, "models.extra_dirs"}},
			says:   []string{"Entry 1 of models.extra_dirs"},
		},
		{
			// What TOML makes of "D:\new" in double quotes.
			name:   "a models folder with a line break",
			goos:   "windows",
			change: func(c *Config) { c.Models.Dir = "D:\new" },
			want:   []found{{CodeInvalidPath, "models.dir"}},
			says:   []string{"models.dir holds a control character", "single quotes"},
		},
		{
			name:   "a relative engine folder",
			goos:   "linux",
			change: func(c *Config) { c.Engines.Dirs = []string{"/srv/basalt", "basalt"} },
			want:   []found{{CodePathNotAbsolute, "engines.dirs"}},
			says:   []string{"Entry 2 of engines.dirs", `"basalt"`},
		},
		{
			name:   "full engine folders",
			goos:   "linux",
			change: func(c *Config) { c.Engines.Dirs = []string{"/srv/basalt"} },
		},
		{
			name:   "a relative cuBLAS folder",
			goos:   "linux",
			change: func(c *Config) { c.Engines.CublasDir = "cublas" },
			want:   []found{{CodePathNotAbsolute, "engines.cublas_dir"}},
			says:   []string{"engines.cublas_dir is \"cublas\""},
		},
		{
			name:   "a cuBLAS folder with a control character",
			goos:   "linux",
			change: func(c *Config) { c.Engines.CublasDir = "/opt/\tcublas" },
			want:   []found{{CodeInvalidPath, "engines.cublas_dir"}},
			says:   []string{"engines.cublas_dir holds a control character"},
		},
		{
			name:   "a cuBLAS folder with a colon on Linux",
			goos:   "linux",
			change: func(c *Config) { c.Engines.CublasDir = "/opt/a:b" },
			want:   []found{{CodeInvalidPath, "engines.cublas_dir"}},
			says:   []string{"engines.cublas_dir holds a colon, a semicolon or a dollar sign"},
		},
		{
			name:   "a cuBLAS folder with a dollar sign on Linux",
			goos:   "linux",
			change: func(c *Config) { c.Engines.CublasDir = "/opt/$LIB" },
			want:   []found{{CodeInvalidPath, "engines.cublas_dir"}},
			says:   []string{"engines.cublas_dir holds a colon, a semicolon or a dollar sign"},
		},
		{
			name:   "a full cuBLAS folder on Linux",
			goos:   "linux",
			change: func(c *Config) { c.Engines.CublasDir = "/opt/cublas" },
		},
		{
			name:   "a cuBLAS folder with a drive letter on Windows",
			goos:   "windows",
			change: func(c *Config) { c.Engines.CublasDir = `D:\cublas` },
		},
		{
			name:   "an extra folder with a tab",
			goos:   "windows",
			change: func(c *Config) { c.Models.ExtraDirs = []string{`D:\Pantry`, "D:\tmp"} },
			want:   []found{{CodeInvalidPath, "models.extra_dirs"}},
			says:   []string{"Entry 2 of models.extra_dirs holds a control character"},
		},
		// Numbers.
		{
			name:   "a log size of zero",
			change: func(c *Config) { c.Logs.MaxSizeMB = 0 },
			want:   []found{{CodeOutOfRange, "logs.max_size_mb"}},
			says:   []string{"logs.max_size_mb is 0", "1 or more"},
		},
		{
			name:   "a negative count of log files",
			change: func(c *Config) { c.Logs.MaxFiles = -3 },
			want:   []found{{CodeOutOfRange, "logs.max_files"}},
			says:   []string{"logs.max_files is -3"},
		},
		{
			name:   "no days of history",
			change: func(c *Config) { c.History.RetentionDays = 0 },
			want:   []found{{CodeOutOfRange, "history.retention_days"}},
			says:   []string{"history.retention_days is 0", "1 to 36500"},
		},
		{
			name:   "more days of history than a duration can hold",
			change: func(c *Config) { c.History.RetentionDays = 999999 },
			want:   []found{{CodeOutOfRange, "history.retention_days"}},
			says:   []string{"history.retention_days is 999999"},
		},
		{
			name: "the least and the most that the numbers take",
			change: func(c *Config) {
				c.Logs.MaxSizeMB, c.Logs.MaxFiles, c.History.RetentionDays = 1, 1, 36500
			},
		},
		{
			name:   "history off does not excuse a bad number",
			change: func(c *Config) { c.History.Enabled, c.History.RetentionDays = false, -1 },
			want:   []found{{CodeOutOfRange, "history.retention_days"}},
		},
		// Several at once, in the order of the settings.
		{
			name: "problems come in the order of the settings",
			goos: "linux",
			change: func(c *Config) {
				c.History.RetentionDays = 0
				c.UI.Theme = "neon"
				c.Models.Dir = "models"
				c.Gateway.Host = "0.0.0.0"
				c.Control.Port = 0
			},
			want: []found{
				{CodePortOutOfRange, "control.port"},
				{CodeLANRequiredForHost, "gateway.host"},
				{CodePathNotAbsolute, "models.dir"},
				{CodeInvalidChoice, "ui.theme"},
				{CodeOutOfRange, "history.retention_days"},
			},
		},
	}
	keys := Keys()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			systems := []string{tt.goos}
			if tt.goos == "" {
				systems = []string{"windows", "linux"}
			}
			for _, goos := range systems {
				cfg := Default()
				tt.change(&cfg)
				problems := cfg.validate(goos)

				var got []found
				var messages []string
				for _, p := range problems {
					got = append(got, found{p.Code, p.Key})
					messages = append(messages, p.Message)
					if !slices.Contains(keys, p.Key) {
						t.Errorf("on %s: the problem names %q, which is not a setting", goos, p.Key)
					}
					if !strings.HasSuffix(p.Message, ".") || strings.ContainsAny(p.Message, "\r\n") {
						t.Errorf("on %s: the message is not whole sentences on one line: %q", goos, p.Message)
					}
					if p.Error() != p.Message {
						t.Errorf("on %s: Error() = %q, want the message", goos, p.Error())
					}
				}
				if !slices.Equal(got, tt.want) {
					t.Errorf("on %s: problems = %v, want %v\n%s", goos, got, tt.want, strings.Join(messages, "\n"))
				}
				all := strings.Join(messages, "\n")
				for _, part := range tt.says {
					if !strings.Contains(all, part) {
						t.Errorf("on %s: no message holds %q:\n%s", goos, part, all)
					}
				}
			}
		})
	}
}

// A port reaches a Config in three ways: from the config file, through Set,
// and as a number that a program stores in the struct. Load and Set do not
// judge the number, so Validate gives every way the same answer.
func TestValidateRefusesAListenerOnPort80(t *testing.T) {
	ways := []struct {
		name string
		// config returns the defaults with the setting key changed to port.
		config func(t *testing.T, key string, port int) Config
	}{
		{"the config file", func(t *testing.T, key string, port int) Config {
			t.Helper()
			section, name, _ := strings.Cut(key, ".")
			cfg, err := Load(writeConfig(t, fmt.Sprintf("[%s]\n%s = %d\n", section, name, port)))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			return cfg
		}},
		{"Set", func(t *testing.T, key string, port int) Config {
			t.Helper()
			cfg := Default()
			if err := Set(&cfg, key, strconv.Itoa(port)); err != nil {
				t.Fatalf("Set: %v", err)
			}
			return cfg
		}},
		{"the struct", func(t *testing.T, key string, port int) Config {
			t.Helper()
			cfg := Default()
			if key == "control.port" {
				cfg.Control.Port = port
			} else {
				cfg.Gateway.Port = port
			}
			return cfg
		}},
	}
	tests := []struct {
		key  string
		port int
		// code is the code of the one problem, or empty for a port that is
		// good.
		code string
	}{
		{"control.port", 79, ""},
		{"control.port", 80, CodePortHTTPDefault},
		{"control.port", 81, ""},
		{"gateway.port", 79, ""},
		{"gateway.port", 80, CodePortHTTPDefault},
		{"gateway.port", 81, ""},
	}
	for _, tt := range tests {
		for _, way := range ways {
			t.Run(fmt.Sprintf("%s=%d from %s", tt.key, tt.port, way.name), func(t *testing.T) {
				cfg := way.config(t, tt.key, tt.port)
				if got, err := Get(cfg, tt.key); err != nil || got != strconv.Itoa(tt.port) {
					t.Fatalf("%s = %q, %v; want %d", tt.key, got, err, tt.port)
				}
				problems := cfg.Validate()
				if tt.code == "" {
					if len(problems) != 0 {
						t.Errorf("problems = %+v, want none", problems)
					}
					return
				}
				if len(problems) != 1 || problems[0].Code != tt.code || problems[0].Key != tt.key {
					t.Fatalf("problems = %+v, want one with the code %s and the key %s", problems, tt.code, tt.key)
				}
				want := tt.key + " is 80. Browsers and many other clients leave port 80 out of the address that they send, and Spork refuses a request whose address has no port. Use another port."
				if problems[0].Message != want {
					t.Errorf("message = %q\n   want %q", problems[0].Message, want)
				}
			})
		}
	}
}

// Validate judges paths by the rules of the system that runs it.
func TestValidateUsesTheRulesOfTheHost(t *testing.T) {
	cfg := Default()
	cfg.Models.Dir = t.TempDir()
	if problems := cfg.Validate(); len(problems) != 0 {
		t.Errorf("a full path of this system has problems: %+v", problems)
	}
	cfg.Models.Dir = "models"
	problems := cfg.Validate()
	if len(problems) != 1 || problems[0].Code != CodePathNotAbsolute {
		t.Errorf("a relative path gives %+v, want one %s", problems, CodePathNotAbsolute)
	}
}

// The codes are part of the contract with the API and with scripts. A change
// here is a breaking change.
func TestCodesAreStable(t *testing.T) {
	codes := map[string]string{
		CodePortOutOfRange:     "port_out_of_range",
		CodePortHTTPDefault:    "port_http_default",
		CodePortHTTPSDefault:   "port_https_default",
		CodePortsEqual:         "ports_equal",
		CodePortRangeInvalid:   "port_range_invalid",
		CodeInvalidChoice:      "invalid_choice",
		CodeRepeatedEntry:      "repeated_entry",
		CodeInvalidAddress:     "invalid_address",
		CodeTooManyEntries:     "too_many_entries",
		CodeInvalidHost:        "invalid_host",
		CodeLANRequiredForHost: "lan_required_for_host",
		CodePathNotAbsolute:    "path_not_absolute",
		CodeInvalidPath:        "invalid_path",
		CodeOutOfRange:         "out_of_range",
		CodeUnknownKey:         "unknown_key",
		CodeInvalidValue:       "invalid_value",
		CodeInvalidFile:        "invalid_file",
		CodeFileUnreadable:     "file_unreadable",
		CodeFileUnwritable:     "file_unwritable",
		CodeHomeNotResolved:    "home_not_resolved",
		CodeHomeUnwritable:     "home_unwritable",
	}
	for got, want := range codes {
		if got != want {
			t.Errorf("code = %q, want %q", got, want)
		}
	}
}

func TestValidateRefusesABadEngineRepository(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Config)
		want   []found
	}{
		{
			name:   "a repository over plain HTTP",
			change: func(c *Config) { c.Engines.Repos.Basalt.Repo = "http://forge.example/a/b" },
			want:   []found{{CodeRepoNotHTTPS, "engines.repos.basalt.repo"}},
		},
		{
			name:   "an accepted repository that is not a repository",
			change: func(c *Config) { c.Engines.Repos.VLLM.Accepted = "nope" },
			want:   []found{{CodeRepoInvalid, "engines.repos.vllm.accepted"}},
		},
		{
			name: "a GitHub repository and empty values",
			change: func(c *Config) {
				c.Engines.Repos.LlamaCpp.Repo = "someone/llama.cpp"
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Default()
			tt.change(&cfg)
			problems := cfg.validate("linux")
			if len(problems) != len(tt.want) {
				t.Fatalf("problems = %+v, want %d", problems, len(tt.want))
			}
			for i, p := range problems {
				if p.Code != tt.want[i].code || p.Key != tt.want[i].key {
					t.Errorf("problem %d = {%s %s}, want {%s %s}", i, p.Code, p.Key, tt.want[i].code, tt.want[i].key)
				}
				if !strings.HasSuffix(p.Message, ".") || strings.Contains(p.Message, "\n") {
					t.Errorf("message %q is not one line that ends with a period", p.Message)
				}
			}
		})
	}
}

// TestPort443IsRefusedOnTheNetwork: a browser leaves 443 out of an https
// address, so the workbench on the network may not listen there. On loopback
// the port is fine.
func TestPort443IsRefusedOnTheNetwork(t *testing.T) {
	cfg := Default()
	cfg.Control.Port = 443
	cfg.Control.LAN = true
	cfg.Control.Host = "0.0.0.0"
	found := false
	for _, p := range cfg.Validate() {
		if p.Code == CodePortHTTPSDefault && p.Key == "control.port" {
			found = true
		}
	}
	if !found {
		t.Errorf("control.port 443 with control.lan true: no %s problem", CodePortHTTPSDefault)
	}
	cfg.Control.LAN = false
	cfg.Control.Host = "127.0.0.1"
	for _, p := range cfg.Validate() {
		if p.Code == CodePortHTTPSDefault {
			t.Errorf("control.port 443 on loopback: unexpected problem %+v", p)
		}
	}
}

// TestHeldLoopback lists the addresses that the gateway holds and the ones
// it refuses. The gateway tests in internal/gateway state the same rule for
// Listen. The two tables stay apart, because this package does not import
// the gateway.
func TestHeldLoopback(t *testing.T) {
	tests := []struct {
		addr string
		held bool
	}{
		{"127.0.0.1", true},
		{"::1", true},
		{"::ffff:127.0.0.1", true},
		{"127.0.0.2", false},
		{"127.8.9.10", false},
		{"::ffff:127.0.0.2", false},
		{"::1%eth0", false},
		{"::ffff:127.0.0.1%eth0", false},
	}
	for _, tt := range tests {
		t.Run(tt.addr, func(t *testing.T) {
			addr, err := netip.ParseAddr(tt.addr)
			if err != nil {
				t.Fatal(err)
			}
			if got := heldLoopback(addr); got != tt.held {
				t.Errorf("heldLoopback(%s) = %v, want %v", tt.addr, got, tt.held)
			}
		})
	}
}

// TestLoadKeepsAnUnheldLoopbackHostForValidate: a file that holds a loopback
// address the gateway does not hold loads. Validate refuses the value with
// invalid_host, and Spork does not rewrite the file.
func TestLoadKeepsAnUnheldLoopbackHostForValidate(t *testing.T) {
	text := "[gateway]\nhost = \"127.0.0.2\"\n"
	path := writeConfig(t, text)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	found := false
	for _, p := range cfg.Validate() {
		if p.Code == CodeInvalidHost && p.Key == "gateway.host" {
			found = true
			if !strings.Contains(p.Message, "Use 127.0.0.1 to serve this machine only.") {
				t.Errorf("message %q has no remedy", p.Message)
			}
		}
	}
	if !found {
		t.Errorf("no %s problem for gateway.host 127.0.0.2", CodeInvalidHost)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != text {
		t.Errorf("Load and Validate changed the file to %q", after)
	}
}
