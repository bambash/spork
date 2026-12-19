package httpguard

import "testing"

// The lists of a server that listens on 127.0.0.1 with the port 7776 and on
// nothing else.
var (
	oneHost   = []string{"127.0.0.1:7776"}
	oneOrigin = []string{"http://127.0.0.1:7776"}
)

func TestAllowedHost(t *testing.T) {
	tests := []struct {
		name    string
		host    string
		allowed []string
		want    bool
	}{
		{"the address of the server", "127.0.0.1:7776", oneHost, true},
		{"a host of a longer list", "spork.example:7775", []string{"127.0.0.1:7775", "spork.example:7775"}, true},
		{"a name in capitals", "SPORK.EXAMPLE:7775", []string{"spork.example:7775"}, true},
		{"a name in mixed case in the list", "spork.example:7775", []string{"Spork.Example:7775"}, true},

		{"DNS rebinding: the name of a web page that resolves to loopback", "attacker.example:7776", oneHost, false},
		{"DNS rebinding: a name that starts like the address", "127.0.0.1.attacker.example:7776", oneHost, false},
		{"DNS rebinding: a name that ends like the address", "attacker.example.127.0.0.1:7776", oneHost, false},
		{"DNS rebinding: a name with the default port", "attacker.example", oneHost, false},
		// These names lead to the loopback addresses of the machine, but not
		// always to the socket of the server.
		{"another program on the IPv6 loopback address: localhost", "localhost:7776", oneHost, false},
		{"another program on the IPv6 loopback address: the address", "[::1]:7776", oneHost, false},
		{"another program on the IPv6 loopback address: written out", "[0:0:0:0:0:0:0:1]:7776", oneHost, false},
		{"a name under localhost", "attacker.localhost:7776", oneHost, false},
		{"the address on another port", "127.0.0.1:7777", oneHost, false},
		{"a port that only starts like the right one", "127.0.0.1:77760", oneHost, false},
		{"a port that only ends like the right one", "127.0.0.1:17776", oneHost, false},
		{"the port with a zero in front", "127.0.0.1:07776", oneHost, false},
		{"the address without the port", "127.0.0.1", oneHost, false},
		{"the address with a colon and no port", "127.0.0.1:", oneHost, false},
		{"another loopback address", "127.0.0.2:7776", oneHost, false},
		{"the wildcard address", "0.0.0.0:7776", oneHost, false},
		{"an address of the local network", "192.168.1.20:7776", oneHost, false},
		{"the address with a dot at the end", "127.0.0.1.:7776", oneHost, false},
		{"a user name in front of the host", "attacker@127.0.0.1:7776", oneHost, false},
		{"a path after the host", "127.0.0.1:7776/", oneHost, false},
		{"a space in front of the host", " 127.0.0.1:7776", oneHost, false},
		{"a space after the host", "127.0.0.1:7776 ", oneHost, false},
		{"two hosts", "127.0.0.1:7776, attacker.example", oneHost, false},
		{"only the port", ":7776", oneHost, false},
		{"no host", "", oneHost, false},
		{"no host and a list that holds an empty value", "", []string{""}, false},
		{"a letter that only looks like an ASCII letter", "\u212aitchen.example:7775", []string{"kitchen.example:7775"}, false},
		{"a host and an empty list", "127.0.0.1:7776", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := AllowedHost(tt.host, tt.allowed); got != tt.want {
				t.Errorf("AllowedHost(%q, %q) = %v, want %v", tt.host, tt.allowed, got, tt.want)
			}
		})
	}
}

func TestAllowedOrigin(t *testing.T) {
	tests := []struct {
		name    string
		origin  string
		allowed []string
		want    bool
	}{
		{"the workbench of the server", "http://127.0.0.1:7776", oneOrigin, true},
		{"the origin in capitals", "HTTP://127.0.0.1:7776", oneOrigin, true},
		{"an origin of a longer list", "https://spork.example", []string{"http://127.0.0.1:7775", "https://spork.example"}, true},

		{"cross-site POST: a web page", "https://attacker.example", oneOrigin, false},
		{"cross-site POST: a web page with the port of the server", "http://attacker.example:7776", oneOrigin, false},
		{"cross-site POST: a sandboxed frame (Origin: null)", "null", oneOrigin, false},
		{"a sandboxed frame and a list that holds null", "null", []string{"null"}, false},
		{"another local app on another port of the address", "http://127.0.0.1:5173", oneOrigin, false},
		{"another local app on the default port", "http://127.0.0.1", oneOrigin, false},
		{"a page under localhost with the port of the server", "http://localhost:7776", oneOrigin, false},
		{"a page under the IPv6 loopback address", "http://[::1]:7776", oneOrigin, false},
		{"the right address with https", "https://127.0.0.1:7776", oneOrigin, false},
		{"the right address with another scheme", "ftp://127.0.0.1:7776", oneOrigin, false},
		{"the right address without a scheme", "127.0.0.1:7776", oneOrigin, false},
		{"an origin that starts like the right one", "http://127.0.0.1:7776.attacker.example", oneOrigin, false},
		{"an origin with a user name", "http://127.0.0.1:7776@attacker.example", oneOrigin, false},
		{"an origin with a path", "http://127.0.0.1:7776/", oneOrigin, false},
		{"two origins", "http://127.0.0.1:7776 https://attacker.example", oneOrigin, false},
		{"no origin", "", oneOrigin, false},
		{"no origin and a list that holds an empty value", "", []string{""}, false},
		{"an origin and an empty list", "http://127.0.0.1:7776", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := AllowedOrigin(tt.origin, tt.allowed); got != tt.want {
				t.Errorf("AllowedOrigin(%q, %q) = %v, want %v", tt.origin, tt.allowed, got, tt.want)
			}
		})
	}
}

func TestCrossOriginFetch(t *testing.T) {
	tests := []struct {
		name      string
		fetchSite string
		want      bool
	}{
		{"a page of the server itself", "same-origin", false},
		{"the address typed into the browser", "none", false},
		{"a program, or a browser without fetch metadata", "", false},

		{"cross-site request from a web page", "cross-site", true},
		{"another local app on another port of the host", "same-site", true},
		{"a value that no browser sends today", "elsewhere", true},
		{"the right value in capitals", "Same-Origin", true},
		{"the right value with a space", "same-origin ", true},
		{"two values", "same-origin, cross-site", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CrossOriginFetch(tt.fetchSite); got != tt.want {
				t.Errorf("CrossOriginFetch(%q) = %v, want %v", tt.fetchSite, got, tt.want)
			}
		})
	}
}

func TestJSONContentType(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		want        bool
	}{
		{"JSON", "application/json", true},
		{"JSON with a charset", "application/json; charset=utf-8", true},
		{"JSON with the type in capitals", "Application/JSON", true},
		{"JSON with spaces around it", " application/json ", true},

		// An HTML form can send these three types to any site without a
		// preflight.
		{"a form post with text/plain", "text/plain", false},
		{"a form post with text/plain and a charset", "text/plain; charset=utf-8", false},
		{"a form post with URL encoding", "application/x-www-form-urlencoded", false},
		{"a form post with multipart", "multipart/form-data; boundary=x", false},

		{"no content type", "", false},
		{"a type that starts like JSON", "application/jsonp", false},
		{"a JSON patch", "application/json-patch+json", false},
		{"a type with a JSON suffix", "application/problem+json", false},
		{"JSON as text", "text/json", false},
		{"text/plain that names JSON as a parameter", "text/plain; application/json", false},
		{"two types in one header", "text/plain, application/json", false},
		{"JSON and a second type", "application/json, text/plain", false},
		{"a broken content type", "application/", false},
		{"JSON with a broken parameter", "application/json; charset", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := JSONContentType(tt.contentType); got != tt.want {
				t.Errorf("JSONContentType(%q) = %v, want %v", tt.contentType, got, tt.want)
			}
		})
	}
}
