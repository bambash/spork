// Package httpguard holds the checks that a Spork server on a loopback
// address makes on the headers of a request before it trusts the request.
//
// Loopback is not private. Every browser tab on the machine can send a
// request to 127.0.0.1, and a web page can point a DNS name of its own at
// 127.0.0.1. A browser still tells the truth in headers that a page cannot
// set: Host, Origin and Sec-Fetch-Site. A page of another site also cannot
// send a JSON body without asking the server first.
//
// Each function takes the value of one header and returns an answer. The
// server passes the hosts and the origins that it allows: each listener has
// its own list. The package keeps no state, writes no log and no answer, and
// imports nothing from Spork. The server that calls it decides what to
// answer, so the admin API and the gateway share the checks and keep their
// own error answers.
//
// OverTLS tells a request over TLS from one over plain HTTP.
package httpguard

import (
	"mime"
)

// AllowedHost reports whether host, the value of the Host header, is one of
// the allowed hosts. A host is a name or an address with its port, such as
// "127.0.0.1:8765", and the comparison ignores the case of ASCII letters.
// An empty value is never allowed.
//
// The check stops DNS rebinding: a web page makes a name of its own resolve
// to 127.0.0.1, and the browser then treats the server as a part of that
// page. The browser still sends the name of the page in the Host header.
//
// The list must name only addresses that the server itself listens on. A
// name such as localhost can lead a browser to another program: a program
// that listens on the IPv6 loopback address with the same port, while the
// server listens on 127.0.0.1 only.
func AllowedHost(host string, allowed []string) bool {
	return host != "" && contains(allowed, host)
}

// AllowedOrigin reports whether origin, the value of the Origin header, is
// one of the allowed origins. An origin is a scheme, a host and a port, such
// as "http://127.0.0.1:8765", and the comparison ignores the case of ASCII
// letters.
//
// Another port of the same machine is another origin. So is the same host
// with https. The value "null", which a sandboxed frame sends, is never
// allowed.
//
// An empty value is not an origin either, and the answer is false. A browser
// sends no Origin header with some requests, and a program sends none at
// all, so the caller decides what a request without the header may do.
func AllowedOrigin(origin string, allowed []string) bool {
	return origin != "" && origin != "null" && contains(allowed, origin)
}

// contains reports whether the list holds the value, when the case of ASCII
// letters does not count. Every other byte must be the same, so a letter
// that only looks like an ASCII letter matches nothing.
func contains(list []string, value string) bool {
	for _, entry := range list {
		if equalFoldASCII(entry, value) {
			return true
		}
	}
	return false
}

// equalFoldASCII reports whether a and b are equal when the case of ASCII
// letters does not count.
func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		if lowerASCII(a[i]) != lowerASCII(b[i]) {
			return false
		}
	}
	return true
}

// lowerASCII returns the lower-case form of an ASCII capital letter, and any
// other byte as it is.
func lowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// CrossOriginFetch reports whether fetchSite, the value of the
// Sec-Fetch-Site header, says that the request comes from another origin
// than the server. A browser adds the header to every request, and a page
// cannot set or change it.
//
//   - "same-origin": a page of the server itself sent the request. The
//     answer is false.
//   - "none": the user typed the address or opened a bookmark. The answer
//     is false.
//   - No value: the sender is a program, or a browser that does not know the
//     header. The answer is false, and the other checks and the credentials
//     decide.
//   - "same-site": a page on another port of the same host sent the
//     request. The answer is true.
//   - "cross-site": a page of another site sent the request. The answer is
//     true.
//   - Any other value: the answer is true, because the server cannot know
//     what a later browser means by it.
func CrossOriginFetch(fetchSite string) bool {
	switch fetchSite {
	case "", "same-origin", "none":
		return false
	default:
		return true
	}
}

// JSONContentType reports whether contentType, the value of the
// Content-Type header, is application/json, with or without parameters such
// as a charset.
//
// The check stops a form of another site. An HTML form can send three types
// to any server without asking: application/x-www-form-urlencoded,
// multipart/form-data and text/plain. Before a page of another origin may
// send JSON, the browser asks the server with a preflight request, and a
// server that answers no CORS header has said no.
func JSONContentType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	return err == nil && mediaType == "application/json"
}
