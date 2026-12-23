// Package config decides where Spork keeps its files and what its settings
// are: the home directory, the layout of the files under it, and the config
// file with its defaults and its validation.
//
// The config file never holds a secret. Do not add a setting for one.
package config

// Config is every setting of Spork. The config file holds it as TOML, one
// table for each section.
//
// A setting is a field of a section, and its key is the two toml tags joined
// by a dot, such as gateway.port. A field is an int, a bool, a string, a
// []string, or a struct of such fields whose key adds its own toml tag. The
// key list, Get, Set, Describe and the file writer read the
// fields from this struct. A new setting needs a field here and a value in
// Default. It needs an entry in limitsByKey when it has fixed choices or a
// range, and a rule in Validate when it depends on another setting.
type Config struct {
	Control Control `toml:"control" json:"control"`
	Gateway Gateway `toml:"gateway" json:"gateway"`
	Network Network `toml:"network" json:"network"`
	Models  Models  `toml:"models" json:"models"`
	Engines Engines `toml:"engines" json:"engines"`
	Updates Updates `toml:"updates" json:"updates"`
	Power   Power   `toml:"power" json:"power"`
	UI      UI      `toml:"ui" json:"ui"`
	Logs    Logs    `toml:"logs" json:"logs"`
	History History `toml:"history" json:"history"`
	Chat    Chat    `toml:"chat" json:"chat"`
}

// Control is the control listener, which serves the workbench and the admin
// API.
type Control struct {
	// Host is the IP address that the control listener binds: 127.0.0.1 for
	// this machine only, or 0.0.0.0 for every IPv4 address of the machine.
	// Any loopback address binds 127.0.0.1. The command line always reaches
	// the daemon at 127.0.0.1, so no other address is taken.
	Host string `toml:"host" json:"host"`
	// Port is the TCP port of the control listener.
	Port int `toml:"port" json:"port"`
	// LAN allows a Host that other machines can reach. It does not change
	// Host. The daemon binds such a Host only while a workbench password is
	// set, and holds 127.0.0.1 otherwise.
	LAN bool `toml:"lan" json:"lan"`
}

// Gateway is the listener that serves the OpenAI and Anthropic APIs.
type Gateway struct {
	// Host is the IP address that the gateway binds.
	Host string `toml:"host" json:"host"`
	// Port is the TCP port of the gateway.
	Port int `toml:"port" json:"port"`
	// LAN allows a Host that other machines can reach. It does not change
	// Host.
	LAN bool `toml:"lan" json:"lan"`
	// LoadOnDemand lets a request for a model that is not loaded load it. On
	// a fleet with one place the model that runs stops first, once no
	// gateway request for it is in flight. The daemon reads it at start.
	LoadOnDemand bool `toml:"load_on_demand" json:"load_on_demand"`
	// OnDemandEngines are the IDs of the engines whose models the gateway
	// loads on demand, each once: values of OnDemandEngineChoices. A request
	// for a model of another engine that is not loaded starts nothing and
	// unloads nothing. An empty list turns the load on demand off, as
	// LoadOnDemand false does. The daemon reads it at start, and the Settings
	// page changes it while the daemon runs.
	OnDemandEngines []string `toml:"on_demand_engines" json:"on_demand_engines"`
}

// Network holds the further addresses at which other devices reach this
// machine.
type Network struct {
	// Addresses are the addresses at which other devices reach this machine,
	// and that no interface of it holds: such as the address of Windows in
	// front of WSL2. Each is a private IPv4 address without a port, and each
	// is named once: at most MaxNetworkAddresses. The daemon reads them at
	// start. A listener on loopback ignores them. A request to one of them
	// never counts as a request of this machine.
	Addresses []string `toml:"addresses" json:"addresses"`
}

// Models names the folders that hold models.
type Models struct {
	// Dir is the folder that Spork manages and downloads into. It is empty
	// until the user chooses a folder.
	Dir string `toml:"dir" json:"dir"`
	// ExtraDirs are other folders that Spork reads models from.
	ExtraDirs []string `toml:"extra_dirs" json:"extra_dirs"`
}

// Engines holds the settings of the engine processes, of the engine copies
// that Spork did not install, and of the repository that each engine follows.
type Engines struct {
	// PortMin is the first port of the range for engine processes. Each
	// engine process takes one port of the range.
	PortMin int `toml:"port_min" json:"port_min"`
	// PortMax is the last port of the range.
	PortMax int `toml:"port_max" json:"port_max"`
	// Dirs are folders that hold a copy of an engine that Spork did not
	// install: the install root of the copy, or its bin folder. Spork looks
	// in them before the folders that the engine's own search finds.
	Dirs []string `toml:"dirs" json:"dirs"`
	// CublasDir is a folder that holds the cuBLAS libraries of Basalt on
	// Linux. Empty means the libraries of the install or of the system. It
	// has no effect on Windows.
	CublasDir string `toml:"cublas_dir" json:"cublas_dir"`
	// Repos names the repository that each engine follows for new versions
	// and installs. The installs read it at each call, so a change takes
	// effect without a restart.
	Repos EngineRepos `toml:"repos" json:"repos"`
}

// EngineRepos holds the repository setting of each engine that Spork can
// follow. The table names the engines by their IDs.
type EngineRepos struct {
	Basalt   EngineRepo `toml:"basalt" json:"basalt"`
	LlamaCpp EngineRepo `toml:"llamacpp" json:"llamacpp"`
	VLLM     EngineRepo `toml:"vllm" json:"vllm"`
}

// EngineRepo is the repository setting of one engine.
type EngineRepo struct {
	// Repo is the repository whose releases Spork follows and installs:
	// owner/name for GitHub, or https://host/owner/name for another forge
	// with the release API of Gitea and Forgejo. Empty means the default
	// repository of the engine.
	Repo string `toml:"repo" json:"repo"`
	// Accepted is the repository from which the owner accepted installs that
	// Spork cannot verify. It counts only while it is the repository that
	// Spork follows, so a change of Repo asks again. Only the admin token or
	// a session of this machine sets it.
	Accepted string `toml:"accepted" json:"accepted"`
}

// Updates controls the look for new versions.
type Updates struct {
	// Check turns the daily look for new versions on or off: the release feeds
	// of the repositories of the engines that Spork can install, and the
	// release list of Spork in a release build. The look runs 2 minutes after
	// the start and then once a day. With it off, no request leaves the
	// machine for it. The daemon reads it at each check.
	Check bool `toml:"check" json:"check"`
}

// Power holds the settings of the guards that keep the machine fit to serve
// a model: the sleep guard, the throttle guard and the lid policy. The guards
// are not built yet, so nothing reads these settings. They keep their keys,
// because the config file is read strictly: a removed key would stop Spork on
// every file that sets it.
type Power struct {
	// SleepGuard is for the sleep guard, which keeps the system awake while a
	// model is loaded.
	SleepGuard bool `toml:"sleep_guard" json:"sleep_guard"`
	// ThrottleGuard is for the throttle guard, which keeps Windows from
	// throttling the engine processes.
	ThrottleGuard bool `toml:"throttle_guard" json:"throttle_guard"`
	// LidPolicy is for the lid policy, which says what happens when the lid
	// closes while a model is loaded: LidWarn, LidUnload or LidIgnore.
	LidPolicy string `toml:"lid_policy" json:"lid_policy"`
}

// The choices for Power.LidPolicy.
const (
	LidWarn   = "warn"
	LidUnload = "unload"
	LidIgnore = "ignore"
)

// The engine IDs that Gateway.OnDemandEngines takes. They are the IDs of the
// engines in package engine. This package sits below that one and cannot
// import it, so a test of the daemon checks that the two agree. The fake
// engine is not among them: in demo mode the daemon adds it by itself.
const (
	EngineBasalt   = "basalt"
	EngineLlamaCpp = "llamacpp"
	EngineVLLM     = "vllm"
)

// OnDemandEngineChoices returns the engine IDs that gateway.on_demand_engines
// takes, in the order of the engines of Spork. Every call returns a new
// slice.
func OnDemandEngineChoices() []string {
	return []string{EngineBasalt, EngineLlamaCpp, EngineVLLM}
}

// UI is the look and the voice of the workbench. Nothing reads these settings
// yet: the workbench keeps its theme and plain speech in the browser. They
// keep their keys for the same reason as Power.
type UI struct {
	// Theme is ThemeSystem, ThemeLinen or ThemeCastIron.
	Theme string `toml:"theme" json:"theme"`
	// PlainSpeech shows the literal string in place of every flavoured one.
	PlainSpeech bool `toml:"plain_speech" json:"plain_speech"`
}

// The choices for UI.Theme. ThemeSystem follows the system setting,
// ThemeLinen is the light theme and ThemeCastIron is the dark theme.
const (
	ThemeSystem   = "system"
	ThemeLinen    = "linen"
	ThemeCastIron = "cast-iron"
)

// Logs limits the log files.
type Logs struct {
	// MaxSizeMB is the size, in megabytes, at which a log file is rotated.
	MaxSizeMB int `toml:"max_size_mb" json:"max_size_mb"`
	// MaxFiles is the number of rotated files that are kept for each log.
	MaxFiles int `toml:"max_files" json:"max_files"`
}

// History controls the request log and the usage history.
type History struct {
	// Enabled turns the history on or off.
	Enabled bool `toml:"enabled" json:"enabled"`
	// RetentionDays is the number of days that a history entry is kept.
	RetentionDays int `toml:"retention_days" json:"retention_days"`
}

// Chat controls the conversations of the workbench Chat.
type Chat struct {
	// KeepHistory keeps the conversations in the history folder. With it off,
	// Spork saves none and lists none, and it deletes none. The daemon reads
	// it at each call.
	KeepHistory bool `toml:"keep_history" json:"keep_history"`
}

// Default returns the settings of a machine that has no config file.
//
// Models.Dir has no default: nothing in Spork assumes a drive or a personal
// folder, so the user chooses the folder at first run.
func Default() Config {
	return Config{
		Control: Control{Host: "127.0.0.1", Port: 8765, LAN: false},
		Gateway: Gateway{Host: "127.0.0.1", Port: 7775, LAN: false, LoadOnDemand: true, OnDemandEngines: []string{EngineBasalt}},
		Network: Network{Addresses: []string{}},
		Models:  Models{Dir: "", ExtraDirs: []string{}},
		Engines: Engines{PortMin: 7781, PortMax: 7799, Dirs: []string{}},
		Updates: Updates{Check: true},
		Power:   Power{SleepGuard: true, ThrottleGuard: true, LidPolicy: LidWarn},
		UI:      UI{Theme: ThemeSystem, PlainSpeech: false},
		Logs:    Logs{MaxSizeMB: 10, MaxFiles: 5},
		History: History{Enabled: true, RetentionDays: 400},
		Chat:    Chat{KeepHistory: true},
	}
}
