package cli

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/store"
	"github.com/bambash/spork/internal/tlscert"
)

// The codes of the refusals and the failures of spork cert.
const (
	// codeNoCertificate: Spork has not made the certificate authority yet.
	codeNoCertificate = "no_certificate"
	// codeFileExists: the file of spork cert export exists and --force is not given.
	codeFileExists = "file_exists"
	// codeIsFolder: the path of spork cert export is a folder.
	codeIsFolder = "is_folder"
	// codeIsKeyFile: the path of spork cert export is a key file of Spork.
	codeIsKeyFile = "is_key_file"
	// codeIsSporkFile: the path of spork cert export is in the folder of
	// the certificates of Spork.
	codeIsSporkFile = "is_spork_file"
	// codeUnreadable: a certificate file of Spork cannot be read.
	codeUnreadable = "certificate_unreadable"
)

// certFileMode is the mode of the exported file. It holds a public
// certificate, so other accounts may read it.
const certFileMode = 0o644

// certDeps are the parts of the cert command that tests replace.
type certDeps struct {
	// read reads the certificates. It is tlscert.Read.
	read func(tlscert.Files) (tlscert.Info, error)
	now  func() time.Time
}

func defaultCertDeps() *certDeps {
	return &certDeps{read: tlscert.Read, now: time.Now}
}

// certError is a refusal or a failure of spork cert with its stable code.
type certError struct {
	code, message string
}

func (e certError) Error() string { return e.message + " [" + e.code + "]" }

// certView is the output of spork cert show --json. Its keys are stable: every
// key is there in every case, and an absent value is empty.
type certView struct {
	// AuthorityFingerprint is the SHA-256 fingerprint of the certificate
	// authority, or empty.
	AuthorityFingerprint string `json:"authority_fingerprint"`
	// AuthorityNotAfter is the end of the validity of the authority as an
	// RFC 3339 time, or empty.
	AuthorityNotAfter string `json:"authority_not_after"`
	// Fingerprint is the SHA-256 fingerprint of the workbench certificate, or
	// empty.
	Fingerprint string `json:"fingerprint"`
	// NotAfter is the end of the validity of the workbench certificate as an
	// RFC 3339 time, or empty.
	NotAfter string `json:"not_after"`
	// Addresses are the addresses that the workbench certificate names.
	Addresses []string `json:"addresses"`
}

func newCertCmd(deps *certDeps) *cobra.Command {
	if deps == nil {
		deps = defaultCertDeps()
	}
	cmd := &cobra.Command{
		Use:   "cert",
		Short: "Show or export the certificate of the workbench",
		Long: "Show or export the certificate of the workbench. The certificate authority of\n" +
			"Spork signs the certificate of the workbench. Another device trusts the workbench\n" +
			"when it trusts the authority. These commands read the files in the home folder.\n" +
			"They need no daemon, and they never show or write a key.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(newCertShowCmd(deps), newCertExportCmd(deps))
	return cmd
}

func newCertShowCmd(deps *certDeps) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Show the fingerprints, the validity and the addresses of the certificates",
		Long: "Show the fingerprint of the certificate authority and of the workbench certificate,\n" +
			"the end of their validity, the addresses that the workbench certificate names and\n" +
			"the https addresses for other devices. On a browser warning, compare the workbench\n" +
			"certificate fingerprint. When you install the certificate authority on a device,\n" +
			"compare the authority fingerprint. With --json, print the same facts as JSON.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCertShow(deps, cmd.OutOrStdout(), asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

func newCertExportCmd(deps *certDeps) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "export <file>",
		Short: "Write the certificate authority to a file, to install on another device",
		Long: "Write the certificate of the authority to a file, in PEM form. The file holds the\n" +
			"public certificate only, never a key. Install it as a trusted root on another\n" +
			"device. An existing file stays, unless --force is given.",
		Args: configArgs(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCertExport(deps, cmd.OutOrStdout(), args[0], force)
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "replace the file if it exists")
	return cmd
}

// readCerts reads the certificates of the home. found is false when there is
// no certificate authority yet.
func readCerts(deps *certDeps, layout config.Layout) (info tlscert.Info, found bool, err error) {
	info, err = deps.read(tlscert.FilesOf(layout))
	if errors.Is(err, fs.ErrNotExist) {
		return tlscert.Info{}, false, nil
	}
	if err != nil {
		return tlscert.Info{}, false, unreadableError(err, layout)
	}
	return info, true, nil
}

// unreadableError says which certificate file is not usable, by its base name,
// and what the next start does about it. It quotes no content and no folder.
func unreadableError(err error, layout config.Layout) error {
	var fe *tlscert.FileError
	if !errors.As(err, &fe) {
		return certError{codeUnreadable, "Spork cannot read its certificate."}
	}
	switch fe.Name {
	case filepath.Base(layout.CAFile()):
		return certError{codeUnreadable, "Spork cannot read its certificate: " + fe.Name + " is not usable. " +
			"The next start with the workbench on the network replaces it, and devices must then trust the new certificate."}
	case filepath.Base(layout.WorkbenchCertFile()):
		return certError{codeUnreadable, "Spork cannot read its certificate: " + fe.Name + " is not usable. " +
			"The next start with the workbench on the network makes a new one."}
	}
	return certError{codeUnreadable, "Spork cannot read its certificate: " + fe.Name + " is not usable."}
}

// authorityNotAfter returns the end of the validity of the certificate of the
// authority. The PEM is public, so the command may read it.
func authorityNotAfter(certPEM []byte) (time.Time, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return time.Time{}, errors.New("the certificate authority is not PEM")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse the certificate authority: %w", err)
	}
	return c.NotAfter, nil
}

// viewOf builds the view of the certificates for JSON.
func viewOf(info tlscert.Info) (certView, error) {
	authEnd, err := authorityNotAfter(info.AuthorityPEM)
	if err != nil {
		return certView{}, err
	}
	v := certView{
		AuthorityFingerprint: info.AuthorityFingerprint,
		AuthorityNotAfter:    authEnd.UTC().Format(time.RFC3339),
		Fingerprint:          info.Fingerprint,
		Addresses:            []string{},
	}
	if !info.NotAfter.IsZero() {
		v.NotAfter = info.NotAfter.UTC().Format(time.RFC3339)
	}
	for _, a := range info.Addresses {
		v.Addresses = append(v.Addresses, a.String())
	}
	return v, nil
}

func runCertShow(deps *certDeps, out io.Writer, asJSON bool) error {
	layout, err := resolveLayout()
	if err != nil {
		return err
	}
	info, found, err := readCerts(deps, layout)
	if err != nil {
		return err
	}
	if asJSON {
		v := certView{Addresses: []string{}}
		if found {
			if v, err = viewOf(info); err != nil {
				return certError{codeUnreadable, "Spork cannot read its certificate: " + err.Error()}
			}
		}
		return writeJSON(out, v)
	}
	if !found {
		_, err := fmt.Fprintln(out, "Spork has no certificate yet. It makes one at the next start with the workbench on the network.")
		return err
	}
	authEnd, err := authorityNotAfter(info.AuthorityPEM)
	if err != nil {
		return certError{codeUnreadable, "Spork cannot read its certificate: " + err.Error()}
	}
	now := deps.now()
	fmt.Fprintln(out, "Certificate authority of Spork")
	writeCertRow(out, "Fingerprint", info.AuthorityFingerprint)
	writeCertRow(out, "Valid until", untilText(authEnd, now))
	fmt.Fprintln(out, "Workbench certificate")
	if info.Fingerprint == "" {
		fmt.Fprintln(out, "  None yet. Spork makes it at the next start with the workbench on the network.")
	} else {
		writeCertRow(out, "Fingerprint", info.Fingerprint)
		writeCertRow(out, "Valid until", untilText(info.NotAfter, now))
		writeCertRow(out, "Addresses", addressList(info.Addresses))
		urls := networkURLs(layout, info.Addresses)
		if len(urls) == 0 {
			fmt.Fprintln(out, "  The workbench is not on the network now.")
		}
		for i, u := range urls {
			label := ""
			if i == 0 {
				label = "Network"
			}
			writeCertRow(out, label, u)
		}
	}
	if _, err := fmt.Fprintln(out, "On a browser warning page, compare the workbench certificate fingerprint."); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "When you install the certificate authority on a device, compare the authority fingerprint.")
	return err
}

// writeCertRow writes one row of spork cert show. An empty label continues
// the rows above it.
func writeCertRow(w io.Writer, label, value string) {
	fmt.Fprintf(w, "  %-12s %s\n", label, value)
}

// untilText is the end of a validity for people, with the word "ended" when
// it has passed.
func untilText(end, now time.Time) string {
	text := end.UTC().Format("2006-01-02")
	if end.Before(now) {
		text += " (ended)"
	}
	return text
}

// addressList joins the addresses with commas.
func addressList(addrs []netip.Addr) string {
	if len(addrs) == 0 {
		return "none"
	}
	names := make([]string, len(addrs))
	for i, a := range addrs {
		names[i] = a.String()
	}
	return strings.Join(names, ", ")
}

// networkURLs returns the https addresses at which another device opens the
// workbench now: one for each address that the certificate names and that is
// not a loopback address. It returns none unless the settings bind every
// address and the run file names the port of a running daemon. The port comes
// from the run file only.
func networkURLs(layout config.Layout, addrs []netip.Addr) []string {
	cfg, err := config.Load(layout.ConfigFile())
	if err != nil {
		return nil
	}
	if addr, err := netip.ParseAddr(cfg.Control.Host); err != nil || !addr.IsUnspecified() || !cfg.Control.LAN {
		return nil
	}
	info, err := client.ReadRunInfo(layout)
	if err != nil {
		return nil
	}
	_, port, err := net.SplitHostPort(info.ControlAddr)
	if err != nil || port == "" {
		return nil
	}
	var out []string
	for _, a := range addrs {
		if a.IsLoopback() {
			continue
		}
		out = append(out, "https://"+net.JoinHostPort(a.String(), port)+"/")
	}
	return out
}

func runCertExport(deps *certDeps, out io.Writer, file string, force bool) error {
	layout, err := resolveLayout()
	if err != nil {
		return err
	}
	info, found, err := readCerts(deps, layout)
	if err != nil {
		return err
	}
	if !found {
		return certError{codeNoCertificate, "Spork has no certificate yet. It makes one at the next start with the workbench on the network. Nothing was written."}
	}
	if err := refuseTarget(file, force, layout); err != nil {
		return err
	}
	if err := store.WriteFileAtomic(file, info.AuthorityPEM, certFileMode); err != nil {
		return fmt.Errorf("write the certificate of the authority: %w", err)
	}
	fmt.Fprintf(out, "Wrote the certificate of the authority to %s. It holds no key.\n", file)
	writeCertRow(out, "Fingerprint", info.AuthorityFingerprint)
	authEnd, err := authorityNotAfter(info.AuthorityPEM)
	if err != nil {
		return certError{codeUnreadable, "Spork cannot read its certificate."}
	}
	if authEnd.Before(deps.now()) {
		fmt.Fprintf(out, "This certificate ended on %s.\n", authEnd.UTC().Format("2006-01-02"))
	}
	_, err = fmt.Fprintln(out, "Install it as a trusted root on the other device, then compare the fingerprint with the one that spork cert show prints.")
	return err
}

// refuseTarget checks the path of spork cert export. It refuses a key file of
// Spork, a path inside the folder of the certificates of Spork, a folder, and
// an existing file unless force is given. The first two refusals hold with
// --force too.
func refuseTarget(file string, force bool, layout config.Layout) error {
	for _, key := range []string{layout.CAKeyFile(), layout.WorkbenchKeyFile()} {
		keyInfo, err := os.Stat(key)
		if err != nil {
			continue
		}
		if target, err := os.Stat(file); err == nil && os.SameFile(keyInfo, target) {
			return exitWithError{ExitError, certError{codeIsKeyFile, "The path is a key file of Spork. Pick another name. Nothing was written."}}
		}
	}
	if inFolder(file, layout.RunDir()) {
		return exitWithError{ExitError, certError{codeIsSporkFile, "The path is inside the folder of Spork's own certificates. Pick a path in another folder. Nothing was written."}}
	}
	info, err := os.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check the file: %w", err)
	}
	if info.IsDir() {
		return exitWithError{ExitError, certError{codeIsFolder, "The path is a folder. Pick a file name. Nothing was written."}}
	}
	if !force {
		return exitWithError{ExitUsage, certError{codeFileExists, "The file exists. Add --force to replace it."}}
	}
	return nil
}

// inFolder reports whether the folder that holds file is dir. Both are compared
// as files, so a link to the folder and another spelling of its name match. A
// folder that does not exist holds nothing, so the write fails as it would
// without this check.
func inFolder(file, dir string) bool {
	dirInfo, err := os.Stat(dir)
	if err != nil {
		return false
	}
	parentInfo, err := os.Stat(filepath.Dir(file))
	if err != nil {
		return false
	}
	return os.SameFile(dirInfo, parentInfo)
}
