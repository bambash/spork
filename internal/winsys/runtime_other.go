//go:build !windows

package winsys

// VCRuntimeARM64 returns ErrUnsupported.
func VCRuntimeARM64() (VCRuntime, error) {
	return VCRuntime{}, ErrUnsupported
}

// WebView2 returns ErrUnsupported.
func WebView2() (WebView2Runtime, error) {
	return WebView2Runtime{}, ErrUnsupported
}
