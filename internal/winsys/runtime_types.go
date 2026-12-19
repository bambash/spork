package winsys

// VCRuntime holds what the installer of the Microsoft Visual C++ runtime
// recorded for one processor architecture.
type VCRuntime struct {
	// Installed is the value Installed of the key of the runtime: 1 when
	// the runtime is installed. It is 0 when the key or the value does not
	// exist.
	Installed uint64
	// Version is the value Version of the key, such as "v14.40.33810.00".
	// It is empty when the key or the value does not exist.
	Version string
}

// WebView2Runtime holds the versions of the WebView2 runtime that its
// installer recorded. A version is empty when the key or the value does not
// exist. The installer can leave "0.0.0.0" after an uninstall.
type WebView2Runtime struct {
	// Machine is the version of the installation for every user.
	Machine string
	// User is the version of the installation for the user of Spork.
	User string
}
