package cli

import (
	"encoding/json"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/tlscert"
)

// certHome points SPORK_HOME at a new temporary home and makes the
// certificates of the authority and of the workbench there, for one
// private address and the loopback address. It returns the layout and the
// certificate information that tlscert reads back.
func certHome(t *testing.T) (config.Layout, tlscert.Info) {
	t.Helper()
	layout := config.Layout{Home: configHome(t)}
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	addrs := []netip.Addr{netip.MustParseAddr("192.168.1.20")}
	_, err := tlscert.Open(tlscert.Options{
		Files: tlscert.FilesOf(layout),
		Addrs: func() ([]netip.Addr, error) { return addrs, nil },
		Log:   slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	info, err := tlscert.Read(tlscert.FilesOf(layout))
	if err != nil {
		t.Fatal(err)
	}
	return layout, info
}

// emptyCertHome points SPORK_HOME at a new temporary home with no
// certificates.
func emptyCertHome(t *testing.T) config.Layout {
	t.Helper()
	return config.Layout{Home: configHome(t)}
}

// certBlocks counts the PEM blocks of a text that are certificates.
func certBlocks(text string) int {
	return strings.Count(text, "-----BEGIN CERTIFICATE-----")
}

func TestCertShowPrintsBothFingerprints(t *testing.T) {
	layout, info := certHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")

	code, out, _ := run(t, "cert", "show")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d", code, ExitOK)
	}
	wantRows := []string{
		"Certificate authority of Spork\n",
		"  Fingerprint  " + info.AuthorityFingerprint + "\n",
		"Workbench certificate\n",
		"  Fingerprint  " + info.Fingerprint + "\n",
		"  Addresses    127.0.0.1, 192.168.1.20\n",
		"  Network      https://192.168.1.20:41234/\n",
		"Compare the fingerprint of the authority with the one that the browser of the other device shows.\n",
	}
	for _, want := range wantRows {
		if !strings.Contains(out, want) {
			t.Errorf("output = %q\nwant it to contain %q", out, want)
		}
	}
	if strings.Count(out, "Valid until") != 2 {
		t.Errorf("output = %q, want one Valid until row for each certificate", out)
	}
	if strings.Contains(out, "127.0.0.1:41234/") {
		t.Errorf("output = %q, want no URL for the loopback address", out)
	}
}

func TestCertShowWithoutAnAuthority(t *testing.T) {
	emptyCertHome(t)
	code, out, errOut := run(t, "cert", "show")
	if code != ExitOK {
		t.Errorf("exit code = %d, want %d; stderr %q", code, ExitOK, errOut)
	}
	want := "Spork has no certificate yet. It makes one at the next start with the workbench on the network.\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestCertShowJSONHasStableKeys(t *testing.T) {
	_, info := certHome(t)
	keys := []string{"addresses", "authority_fingerprint", "authority_not_after", "fingerprint", "not_after"}

	_, out, _ := run(t, "cert", "show", "--json")
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	if gotKeys := sortedKeys(got); !slices.Equal(gotKeys, keys) {
		t.Errorf("keys = %v, want %v", gotKeys, keys)
	}
	if got["authority_fingerprint"] != info.AuthorityFingerprint || got["fingerprint"] != info.Fingerprint {
		t.Errorf("fingerprints = %v, %v; want %v, %v", got["authority_fingerprint"], got["fingerprint"], info.AuthorityFingerprint, info.Fingerprint)
	}
	if got["addresses"] == nil || !slices.Equal(anyStrings(got["addresses"]), []string{"127.0.0.1", "192.168.1.20"}) {
		t.Errorf("addresses = %v, want the two addresses", got["addresses"])
	}

	emptyCertHome(t)
	_, out, _ = run(t, "cert", "show", "--json")
	got = nil
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	if gotKeys := sortedKeys(got); !slices.Equal(gotKeys, keys) {
		t.Errorf("without an authority: keys = %v, want %v", gotKeys, keys)
	}
	if got["addresses"] == nil || len(anyStrings(got["addresses"])) != 0 {
		t.Errorf("without an authority: addresses = %v, want an empty list", got["addresses"])
	}
	if got["authority_fingerprint"] != "" {
		t.Errorf("without an authority: authority_fingerprint = %v, want empty", got["authority_fingerprint"])
	}
}

func TestCertExportWritesThePublicCertificateOnly(t *testing.T) {
	_, info := certHome(t)
	file := filepath.Join(t.TempDir(), "spork-ca.crt")

	code, out, errOut := run(t, "cert", "export", file)
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d; stderr %q", code, ExitOK, errOut)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(info.AuthorityPEM) {
		t.Errorf("file = %q, want the PEM of the authority", data)
	}
	if strings.Contains(string(data), "PRIVATE KEY") {
		t.Error("the exported file holds a key")
	}
	if n := certBlocks(string(data)); n != 1 {
		t.Errorf("the exported file has %d certificate blocks, want 1", n)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		if mode := fi.Mode().Perm(); mode != 0o644 {
			t.Errorf("mode = %o, want 644", mode)
		}
	}
	if !strings.Contains(out, "Wrote the certificate of the authority to "+file+". It holds no key.\n") {
		t.Errorf("output = %q, want the line that names the file", out)
	}
	if !strings.Contains(out, "  Fingerprint  "+info.AuthorityFingerprint+"\n") {
		t.Errorf("output = %q, want the fingerprint of the authority", out)
	}
}

func TestCertExportRefusesAnExistingFile(t *testing.T) {
	certHome(t)
	file := filepath.Join(t.TempDir(), "spork-ca.crt")
	if err := os.WriteFile(file, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, _, errOut := run(t, "cert", "export", file)
	if code != ExitUsage {
		t.Errorf("exit code = %d, want %d", code, ExitUsage)
	}
	if !strings.Contains(errOut, "The file exists. Add --force to replace it.") || !strings.Contains(errOut, "[file_exists]") {
		t.Errorf("stderr = %q, want the refusal with its code", errOut)
	}
	if data, _ := os.ReadFile(file); string(data) != "keep me" {
		t.Errorf("file = %q, want it unchanged", data)
	}
}

func TestCertExportReplacesAFileWithForce(t *testing.T) {
	_, info := certHome(t)
	file := filepath.Join(t.TempDir(), "spork-ca.crt")
	if err := os.WriteFile(file, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	if code, _, errOut := run(t, "cert", "export", "--force", file); code != ExitOK {
		t.Fatalf("exit code = %d, want %d; stderr %q", code, ExitOK, errOut)
	}
	if data, _ := os.ReadFile(file); string(data) != string(info.AuthorityPEM) {
		t.Errorf("file = %q, want the PEM of the authority", data)
	}
}

func TestCertExportWithoutAnAuthority(t *testing.T) {
	emptyCertHome(t)
	file := filepath.Join(t.TempDir(), "spork-ca.crt")

	code, _, errOut := run(t, "cert", "export", file)
	if code != ExitError {
		t.Errorf("exit code = %d, want %d", code, ExitError)
	}
	if !strings.Contains(errOut, "[no_certificate]") {
		t.Errorf("stderr = %q, want the code no_certificate", errOut)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("the file exists after a refusal: %v", err)
	}
}

func TestCertExportRefusesAFolder(t *testing.T) {
	certHome(t)
	dir := t.TempDir()

	for _, args := range [][]string{{"cert", "export", dir}, {"cert", "export", "--force", dir}} {
		code, _, errOut := run(t, args...)
		if code != ExitError {
			t.Errorf("%v: exit code = %d, want %d", args, code, ExitError)
		}
		if !strings.Contains(errOut, "[is_folder]") {
			t.Errorf("%v: stderr = %q, want the code is_folder", args, errOut)
		}
	}
}

func TestCertExportNeverOverwritesAKeyFile(t *testing.T) {
	layout, _ := certHome(t)
	before, err := os.ReadFile(layout.CAKeyFile())
	if err != nil {
		t.Fatal(err)
	}

	code, _, errOut := run(t, "cert", "export", "--force", layout.CAKeyFile())
	if code != ExitError {
		t.Errorf("exit code = %d, want %d", code, ExitError)
	}
	if !strings.Contains(errOut, "[is_key_file]") {
		t.Errorf("stderr = %q, want the code is_key_file", errOut)
	}
	if after, _ := os.ReadFile(layout.CAKeyFile()); string(after) != string(before) {
		t.Error("the key file changed")
	}
}

// TestCertOutputsHoldNoKey checks every output of the cert commands, and the
// exported file, for key text.
func TestCertOutputsHoldNoKey(t *testing.T) {
	certHome(t)
	file := filepath.Join(t.TempDir(), "spork-ca.crt")

	_, show, _ := run(t, "cert", "show")
	_, showJSON, _ := run(t, "cert", "show", "--json")
	_, export, _ := run(t, "cert", "export", file)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"show": show, "show --json": showJSON, "export": export, "the exported file": string(data)} {
		if strings.Contains(text, "PRIVATE KEY") {
			t.Errorf("%s holds key text", name)
		}
	}
	if n := certBlocks(string(data)); n != 1 {
		t.Errorf("the exported file has %d certificate blocks, want 1", n)
	}
}

func sortedKeys(m map[string]any) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// anyStrings converts a JSON array to strings. It returns nil for another
// value.
func anyStrings(v any) []string {
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, item := range items {
		s, _ := item.(string)
		out = append(out, s)
	}
	return out
}
