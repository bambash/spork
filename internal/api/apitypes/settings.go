package apitypes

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
}

// GatewaySettingsRequest is the body of PUT /api/v1/settings/gateway. The
// daemon sets gateway.lan from the host.
type GatewaySettingsRequest struct {
	// Host is the IP address to bind: 127.0.0.1 for this machine only,
	// 0.0.0.0 for every address of the machine, or one address of the
	// machine.
	Host string `json:"host"`
	// Port is the TCP port, from 1 to 65535.
	Port int `json:"port"`
}

// The values of the detail "field" of an error of PUT
// /api/v1/settings/gateway. Each names the field of the request that the
// error is about.
const (
	GatewayFieldHost = "host"
	GatewayFieldPort = "port"
)
