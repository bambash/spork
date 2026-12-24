package apitypes

import "time"

// GatewaySettings is the answer of GET and PUT /api/v1/settings/gateway:
// the gateway settings in the config file, and where the gateway listens
// now. The two differ when the file was changed and the daemon has not
// bound it yet.
type GatewaySettings struct {
	// Host is gateway.host in the config file: an IP address.
	Host string `json:"host"`
	// Port is gateway.port in the config file.
	Port int `json:"port"`
	// LAN is gateway.lan in the config file. A save sets it: true when Host
	// is not a loopback address.
	LAN bool `json:"lan"`
	// BoundAddr is the address of the first gateway listener now, as
	// host:port. It is empty when the gateway listens on nothing.
	BoundAddr string `json:"bound_addr"`
	// ClientURLs are the base URLs that a client of the OpenAI or the
	// Anthropic API uses, such as http://127.0.0.1:7775/v1. On every
	// address there is one for 127.0.0.1 and one for each address of the
	// machine. The list is empty when the gateway listens on nothing.
	ClientURLs []string `json:"client_urls"`
	// OnDemandEngines is gateway.on_demand_engines in the config file: the
	// IDs of the engines whose models the gateway loads on demand. Empty
	// means that the gateway loads no model on demand.
	OnDemandEngines []string `json:"on_demand_engines"`
	// OnDemandChoices are the engines that OnDemandEngines can hold, in the
	// order of the engines of Spork, with the names that people read. It is
	// empty in demo mode, where the gateway loads the models of the fake
	// engine on demand by itself.
	OnDemandChoices []GatewayEngine `json:"on_demand_choices"`
	// LANFallback says that Host is an address that other machines can
	// reach, but no API key existed when the daemon started, so the gateway
	// listens on 127.0.0.1. Create a key and save the address again.
	LANFallback bool `json:"lan_fallback,omitempty"`
}

// GatewayEngine is an engine whose models the gateway can load on demand.
type GatewayEngine struct {
	// ID is the engine ID, such as "basalt".
	ID string `json:"id"`
	// Name is the name that people read, such as "Basalt".
	Name string `json:"name"`
}

// GatewaySettingsRequest is the body of PUT /api/v1/settings/gateway. The
// daemon sets gateway.lan from the host. A host that other machines can
// reach needs an API key: without one the answer is 400 with the code
// key_required and the field host.
type GatewaySettingsRequest struct {
	// Host is the IP address to bind: 127.0.0.1 for this machine only,
	// 0.0.0.0 for every address of the machine, or one address of the
	// machine.
	Host string `json:"host"`
	// Port is the TCP port, from 1 to 65535.
	Port int `json:"port"`
	// OnDemandEngines, when present, replaces gateway.on_demand_engines: the
	// IDs of the engines whose models the gateway loads on demand, each once.
	// An empty list turns the load on demand off. Absent keeps the saved
	// list. The running gateway follows a new list at once. A list that the
	// rules refuse gets 400 with the field on_demand_engines.
	OnDemandEngines *[]string `json:"on_demand_engines,omitempty" tstype:"string[]"`
}

// The values of the detail "field" of an error of PUT
// /api/v1/settings/gateway. Each names the field of the request that the
// error is about.
const (
	GatewayFieldHost            = "host"
	GatewayFieldPort            = "port"
	GatewayFieldOnDemandEngines = "on_demand_engines"
)

// ModelFolders is the answer of GET and PUT /api/v1/settings/models: the
// folders that the model library scans, as the config file holds them.
type ModelFolders struct {
	// Dir is models.dir: the main model folder, which Spork manages. It is
	// empty until the user chooses one.
	Dir string `json:"dir"`
	// ExtraDirs is models.extra_dirs: the other folders that Spork reads
	// models from.
	ExtraDirs []string `json:"extra_dirs"`
}

// ModelFoldersRequest is the body of PUT /api/v1/settings/models. It holds
// the whole list: a folder that it leaves out is removed. The library scans
// the new folders at the next list of the models.
type ModelFoldersRequest struct {
	// Dir is the main model folder as a full path, or empty for none.
	Dir string `json:"dir" openapi:"optional"`
	// ExtraDirs are the other model folders as full paths.
	ExtraDirs []string `json:"extra_dirs" openapi:"optional"`
}

// The codes of PUT /api/v1/settings/models, beside the codes of the config
// rules for a folder, such as path_not_absolute and invalid_path.
const (
	// CodeFolderNotFound: a folder that the request adds does not exist, or
	// it is a file. The status is 400.
	CodeFolderNotFound = "folder_not_found"
	// CodeFolderRepeated: the request names one folder twice. The status is
	// 400.
	CodeFolderRepeated = "folder_repeated"
)

// The values of the detail "field" of an error of PUT
// /api/v1/settings/models. Each names the field of the request that the
// error is about.
const (
	ModelFoldersFieldDir       = "dir"
	ModelFoldersFieldExtraDirs = "extra_dirs"
)

// ControlSettings is the answer of GET and PUT /api/v1/settings/control: the
// workbench address in the config file, and where the control listener
// listens now. A change takes effect at the next start of the daemon.
type ControlSettings struct {
	// Host is control.host in the config file: 127.0.0.1 or 0.0.0.0.
	Host string `json:"host"`
	// Port is control.port in the config file.
	Port int `json:"port"`
	// LAN is control.lan in the config file. A save sets it: true when Host
	// is not a loopback address.
	LAN bool `json:"lan"`
	// BoundAddr is where the control listener listens now, as host:port,
	// such as 127.0.0.1:8765 or 0.0.0.0:8765.
	BoundAddr string `json:"bound_addr"`
	// WorkbenchURLs are the addresses at which a browser opens the
	// workbench now: http://127.0.0.1:<port>/, and on every address one for
	// each IPv4 address of the machine.
	WorkbenchURLs []string `json:"workbench_urls"`
	// LANFallback says that the config file names every address, but the
	// workbench does not serve the network as the settings say. It is true
	// exactly when LANFallbackReason is set. Set a password and start Spork
	// again, or see the reason.
	LANFallback bool `json:"lan_fallback,omitempty"`
	// LANFallbackReason says why the workbench does not serve the network as
	// the settings say: no_password, or certificate. It is empty without a
	// fallback. With no_password the listener holds 127.0.0.1; with
	// certificate it holds every address, and it refuses other machines.
	LANFallbackReason string `json:"lan_fallback_reason,omitempty"`
	// Certificate is the certificate of the workbench on the network, or
	// null in loopback mode.
	Certificate *WorkbenchCertificate `json:"certificate" tstype:"WorkbenchCertificate | null,required"`
	// PasswordSet says that a workbench password is set.
	PasswordSet bool `json:"password_set"`
	// CanChange says that the caller may change the address and the
	// password: the admin token, a session of this machine, or a session
	// made over HTTPS.
	CanChange bool `json:"can_change"`
	// Addresses is network.addresses in the config file: the further
	// addresses at which other devices reach this machine. It is empty when
	// none is saved, and never null. A change takes effect at the next start.
	Addresses []string `json:"addresses"`
}

// The values of ControlSettings.LANFallbackReason.
const (
	// LANFallbackNoPassword: no workbench password was set at the start.
	LANFallbackNoPassword = "no_password"
	// LANFallbackCertificate: Spork could not make or read the certificate of
	// the workbench at the start. The listener keeps every address, serves this
	// machine over plain HTTP, and refuses the other machines with
	// https_required until the certificate can be read.
	LANFallbackCertificate = "certificate"
)

// WorkbenchCertificate is the certificate that the workbench sends to other
// devices. It holds no key.
type WorkbenchCertificate struct {
	// Fingerprint is the SHA-256 fingerprint of the certificate that the
	// workbench sends now, as upper-case hex pairs joined by colons.
	Fingerprint string `json:"fingerprint"`
	// AuthorityFingerprint is the SHA-256 fingerprint of the certificate
	// authority of Spork, which signed it. It stays the same when the
	// certificate is issued again.
	AuthorityFingerprint string `json:"authority_fingerprint"`
	// AuthorityPEM is the certificate of the authority in PEM, for a device
	// to trust. It is public.
	AuthorityPEM string `json:"authority_pem"`
	// NotAfter is the end of the certificate that the workbench sends.
	NotAfter time.Time `json:"not_after"`
	// Addresses are the IP addresses that the certificate names.
	Addresses []string `json:"addresses"`
}

// ControlSettingsRequest is the body of PUT /api/v1/settings/control. The
// daemon sets control.lan from the host. Only the admin token and a session
// of this machine may send it; a session of the network gets 403 with the
// code local_session_required.
type ControlSettingsRequest struct {
	// Host is 127.0.0.1 for this machine only, or 0.0.0.0 for every IPv4
	// address of the machine.
	Host string `json:"host"`
	// Port is the TCP port, from 1 to 65535.
	Port int `json:"port"`
	// Addresses, when present, replaces network.addresses: the further
	// private IPv4 addresses at which other devices reach this machine, each
	// once. An empty list removes them. Absent keeps the saved list. A list
	// that the rules refuse gets 400 with the field addresses, and nothing
	// is saved.
	Addresses *[]string `json:"addresses,omitempty" tstype:"string[]"`
}

// The values of the detail "field" of an error of PUT
// /api/v1/settings/control.
const (
	ControlFieldHost      = "host"
	ControlFieldPort      = "port"
	ControlFieldAddresses = "addresses"
)
