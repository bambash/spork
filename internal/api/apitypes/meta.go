package apitypes

// AppName is the value of Ping.App.
const AppName = "spork"

// PingChallengeParameter is the name of the query parameter of the ping
// route that carries a challenge: 32 random bytes in base64url without
// padding.
const PingChallengeParameter = "challenge"

// PingSessionParameter is the name of the query parameter of the ping route
// that names a session by its public ID. The workbench computes the ID from
// the session token that it gets at a sign-in, and keeps only the ID.
const PingSessionParameter = "session"

// Ping is the answer of GET /api/v1/ping. It says that the program on this
// port is Spork, and whether password sign-in is on, and nothing else about
// the daemon: the route needs no sign-in.
//
// A caller that sends a challenge gets a proof that the daemon knows a
// secret, before the caller sends that secret. The comment of the Go package
// github.com/bambash/spork/internal/api/proof defines the challenge, the proofs and the public
// ID of a session, byte for byte.
type Ping struct {
	// App is always AppName.
	App string `json:"app"`
	// Proof shows that the daemon knows the admin token, and does not show
	// the token. It is there only when the caller sent a challenge. It is an
	// HMAC over the challenge and the Host header of the request, in
	// base64url without padding, under a key that is derived from the admin
	// token. The Go client checks it on every new connection, before it
	// sends the admin token.
	Proof string `json:"proof,omitempty"`
	// SessionProof shows that the daemon knows the session that the caller
	// named. It is there only when the caller sent a challenge and the
	// public ID of a session that has not ended. It is the same HMAC under
	// a key that is derived from the session. The workbench checks it
	// before it sends its credential.
	SessionProof string `json:"session_proof,omitempty"`
	// Run is the challenge of this run of the daemon. It is there only with
	// SessionProof. The workbench signs it with the access key of its session.
	Run string `json:"run,omitempty"`
	// PasswordSignIn says that a workbench password is set, so a workbench
	// can sign in with POST /api/v1/auth/password. The sign-in page shows the
	// password field only then.
	PasswordSignIn bool `json:"password_sign_in,omitempty"`
}

// Meta is the answer of GET /api/v1/meta: what this daemon is and what it
// can do.
type Meta struct {
	// Version is the release version of the daemon, without a leading "v".
	Version string `json:"version"`
	// Commit is the source commit of the build. It is empty for a build that
	// does not record one.
	Commit string `json:"commit"`
	// Demo says that the daemon runs in demo mode, with the fake engine.
	Demo bool `json:"demo"`
	// ControlPort is the TCP port of the workbench and the admin API.
	ControlPort int `json:"control_port"`
	// GatewayPort is the TCP port of the gateway.
	GatewayPort int `json:"gateway_port"`
	// Home is the home directory of Spork on the machine of the daemon.
	Home string `json:"home"`
	// Features names the services that this daemon has, such as "daemon". A
	// route of a service that is not in the list answers with the code
	// CodeNotAvailable.
	Features []string `json:"features"`
	// SporkUpdate is the newest release of Spork that the daily check found
	// newer than this daemon, or null: none is known, the check is off, or
	// this build has no release version. It stays while its notice is in the
	// list, or was dismissed in the last 30 days.
	SporkUpdate *SporkUpdate `json:"spork_update" tstype:"SporkUpdate | null,required"`
	// NetworkURLs are the https addresses at which another device opens the
	// workbench now. Empty in loopback mode.
	NetworkURLs []string `json:"network_urls"`
	// CertificateFingerprint is the SHA-256 fingerprint of the certificate
	// authority of Spork, or empty in loopback mode.
	CertificateFingerprint string `json:"certificate_fingerprint"`
}
