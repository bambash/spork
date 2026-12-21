package cli

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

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
	writeConfigFile(t, layout.Home, networkConfig)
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
		"On a browser warning page, compare the workbench certificate fingerprint.\n",
		"When you install the certificate authority on a device, compare the authority fingerprint.\n",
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

// networkConfig binds the workbench to every address, as network mode does.
const networkConfig = "[control]\nhost = \"0.0.0.0\"\nlan = true\n"

// notOnNetwork is the line of cert show for a workbench that is not on the network.
const notOnNetwork = "  The workbench is not on the network now.\n"

func TestCertShowNetworkRowsNeedANetworkAndARun(t *testing.T) {
	const row = "  Network      https://192.168.1.20:41234/\n"
	cases := map[string]struct {
		network, run, wantRow bool
	}{
		"network mode with a run file":          {network: true, run: true, wantRow: true},
		"loopback mode with an old certificate": {network: false, run: true},
		"no run file":                           {network: true, run: false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			layout, _ := certHome(t)
			if tc.network {
				writeConfigFile(t, layout.Home, networkConfig)
			}
			if tc.run {
				writeStaleRun(t, layout, "127.0.0.1:41234")
			}
			code, out, errOut := run(t, "cert", "show")
			if code != ExitOK {
				t.Fatalf("exit code = %d; stderr %q", code, errOut)
			}
			if got := strings.Contains(out, row); got != tc.wantRow {
				t.Errorf("the Network row is present = %v, want %v; output %q", got, tc.wantRow, out)
			}
			if got := strings.Contains(out, notOnNetwork); got == tc.wantRow {
				t.Errorf("the not-on-network line is present = %v, want %v; output %q", got, !tc.wantRow, out)
			}
		})
	}
}

// dirFiles reads the files of a folder, by name.
func dirFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = string(data)
	}
	return out
}

const sporkFileRefusal = "The path is inside the folder of Spork's own certificates. Pick a path in another folder. Nothing was written."

func TestCertExportRefusesTheFolderOfItsOwnCertificates(t *testing.T) {
	layout, _ := certHome(t)
	for _, name := range []string{"ca.pem", "workbench.pem", "new-name.crt"} {
		for _, force := range []bool{false, true} {
			args := []string{"cert", "export"}
			if force {
				args = append(args, "--force")
			}
			args = append(args, filepath.Join(layout.RunDir(), name))
			t.Run(strings.Join(args, " "), func(t *testing.T) {
				before := dirFiles(t, layout.RunDir())
				code, out, errOut := run(t, args...)
				if code != ExitError {
					t.Errorf("exit code = %d, want %d", code, ExitError)
				}
				if !strings.Contains(errOut, sporkFileRefusal) || !strings.Contains(errOut, "[is_spork_file]") {
					t.Errorf("stderr = %q, want the refusal with its code", errOut)
				}
				if out != "" {
					t.Errorf("stdout = %q, want nothing", out)
				}
				if after := dirFiles(t, layout.RunDir()); !maps.Equal(before, after) {
					t.Error("a file of the folder of Spork changed")
				}
			})
		}
	}
}

func TestCertExportRefusesAPathThroughALinkToTheFolder(t *testing.T) {
	layout, _ := certHome(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(layout.RunDir(), link); err != nil {
		t.Skipf("this system cannot make a symbolic link here: %v", err)
	}
	for _, name := range []string{"ca.pem", "new-name.crt"} {
		for _, force := range []bool{false, true} {
			args := []string{"cert", "export"}
			if force {
				args = append(args, "--force")
			}
			args = append(args, filepath.Join(link, name))
			before := dirFiles(t, layout.RunDir())
			code, _, errOut := run(t, args...)
			if code != ExitError || !strings.Contains(errOut, "[is_spork_file]") {
				t.Errorf("%v: exit code %d, stderr %q; want the refusal", args, code, errOut)
			}
			if after := dirFiles(t, layout.RunDir()); !maps.Equal(before, after) {
				t.Errorf("%v: a file of the folder of Spork changed", args)
			}
		}
	}
}

func TestCertExportRefusesEveryKeyPath(t *testing.T) {
	layout, _ := certHome(t)
	outside := t.TempDir()
	caKey, wbKey := layout.CAKeyFile(), layout.WorkbenchKeyFile()
	cases := map[string]func() (string, error){
		"the authority key": func() (string, error) { return caKey, nil },
		"the workbench key": func() (string, error) { return wbKey, nil },
		"a symbolic link to the authority key": func() (string, error) {
			p := filepath.Join(outside, "ca-link.key")
			return p, os.Symlink(caKey, p)
		},
		"a hard link to the authority key": func() (string, error) {
			p := filepath.Join(outside, "ca-hard.key")
			return p, os.Link(caKey, p)
		},
		"a symbolic link to the workbench key": func() (string, error) {
			p := filepath.Join(outside, "wb-link.key")
			return p, os.Symlink(wbKey, p)
		},
		"a hard link to the workbench key": func() (string, error) {
			p := filepath.Join(outside, "wb-hard.key")
			return p, os.Link(wbKey, p)
		},
	}
	for name, make := range cases {
		t.Run(name, func(t *testing.T) {
			target, err := make()
			if err != nil {
				t.Skipf("this system cannot make it: %v", err)
			}
			keysBefore := []string{readText(t, caKey), readText(t, wbKey)}
			code, _, errOut := run(t, "cert", "export", "--force", target)
			if code != ExitError || !strings.Contains(errOut, "[is_key_file]") {
				t.Errorf("exit code %d, stderr %q; want the refusal with is_key_file", code, errOut)
			}
			if keysAfter := []string{readText(t, caKey), readText(t, wbKey)}; !slices.Equal(keysBefore, keysAfter) {
				t.Error("a key file changed")
			}
		})
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCertUnusableFilesAreNamed(t *testing.T) {
	cases := map[string]struct {
		file   string
		mutate func(data []byte) []byte
		want   string
	}{
		"the authority holds junk": {"ca.pem", func([]byte) []byte { return []byte("junk") },
			"ca.pem is not usable. The next start with the workbench on the network replaces it, and devices must then trust the new certificate."},
		"the workbench certificate holds junk": {"workbench.pem", func([]byte) []byte { return []byte("junk") },
			"workbench.pem is not usable. The next start with the workbench on the network makes a new one."},
		"the authority holds two blocks": {"ca.pem", func(d []byte) []byte { return append(append([]byte{}, d...), d...) },
			"ca.pem is not usable. The next start with the workbench on the network replaces it, and devices must then trust the new certificate."},
		"the workbench certificate holds two blocks": {"workbench.pem", func(d []byte) []byte { return append(append([]byte{}, d...), d...) },
			"workbench.pem is not usable. The next start with the workbench on the network makes a new one."},
	}
	for name, tc := range cases {
		for _, command := range []string{"show", "show --json", "export"} {
			t.Run(name+" / "+command, func(t *testing.T) {
				layout, _ := certHome(t)
				path := filepath.Join(layout.RunDir(), tc.file)
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, tc.mutate(data), 0o600); err != nil {
					t.Fatal(err)
				}
				args := strings.Fields(command)
				args = append([]string{"cert"}, args...)
				if command == "export" {
					args = append(args, filepath.Join(t.TempDir(), "out.crt"))
				}
				code, out, errOut := run(t, args...)
				if code != ExitError {
					t.Errorf("exit code = %d, want %d", code, ExitError)
				}
				if !strings.Contains(errOut, "Spork cannot read its certificate: "+tc.want) || !strings.Contains(errOut, "[certificate_unreadable]") {
					t.Errorf("stderr = %q, want the named file and its code", errOut)
				}
				if out != "" {
					t.Errorf("stdout = %q, want nothing", out)
				}
				if strings.Contains(errOut, "junk") || strings.Contains(errOut, layout.Home) {
					t.Errorf("stderr = %q, want no content and no folder", errOut)
				}
			})
		}
	}
}

func TestCertEndedCertificatesAreMarked(t *testing.T) {
	layout, info := certHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	authEnd, err := authorityNotAfter(info.AuthorityPEM)
	if err != nil {
		t.Fatal(err)
	}
	dateText := authEnd.UTC().Format("2006-01-02")

	live := &certDeps{read: tlscert.Read, now: func() time.Time { return info.NotAfter.Add(-time.Hour) }}
	var out bytes.Buffer
	if err := runCertShow(live, &out, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "(ended)") {
		t.Errorf("before the end: output %q holds the ended mark", out.String())
	}

	ended := &certDeps{read: tlscert.Read, now: func() time.Time { return authEnd.Add(24 * time.Hour) }}
	out.Reset()
	if err := runCertShow(ended, &out, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "  Valid until  "+dateText+" (ended)\n") {
		t.Errorf("after the end: output %q, want the authority marked ended", out.String())
	}
	if !strings.Contains(out.String(), "(ended)\n  Addresses") {
		t.Errorf("after the end: output %q, want the workbench certificate marked ended", out.String())
	}

	file := filepath.Join(t.TempDir(), "spork-ca.crt")
	out.Reset()
	if err := runCertExport(ended, &out, file, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "This certificate ended on "+dateText+".\n") {
		t.Errorf("export output %q, want the ended line", out.String())
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("an ended authority is not written: %v", err)
	}

	out.Reset()
	if err := runCertExport(live, &out, filepath.Join(t.TempDir(), "live.crt"), false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "ended") {
		t.Errorf("live export output %q holds the ended line", out.String())
	}
}
