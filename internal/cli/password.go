package cli

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/password"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/winsys"
)

// The codes of the refusals of spork password.
const (
	// codeTerminalNeeded: the command cannot ask without showing the
	// password, and --stdin was not given.
	codeTerminalNeeded = "terminal_needed"
	// codePasswordMismatch: the two answers differ.
	codePasswordMismatch = "password_mismatch"
	// codePasswordInvalid: the password breaks a rule.
	codePasswordInvalid = "password_invalid"
)

// passwordDeps are the parts of the password command that tests replace.
type passwordDeps struct {
	layout func() (config.Layout, error)
	// isTerminal reports whether the input is a terminal that a person
	// types into.
	isTerminal func(io.Reader) bool
	// readHidden reads one line from the terminal without showing it.
	readHidden func(in io.Reader) (string, error)
	random     io.Reader
	iterations int
}

func defaultPasswordDeps() *passwordDeps {
	return &passwordDeps{
		layout: func() (config.Layout, error) {
			layout, _, err := loadConfig()
			return layout, err
		},
		isTerminal: isTerminal,
		readHidden: readHiddenLine,
		random:     rand.Reader,
		iterations: password.Iterations,
	}
}

// passwordError is a refusal with its stable code. It never holds the
// password.
type passwordError struct {
	code, message string
}

func (e passwordError) Error() string { return e.message + " [" + e.code + "]" }

func newPasswordCmd(deps *passwordDeps) *cobra.Command {
	if deps == nil {
		deps = defaultPasswordDeps()
	}
	cmd := &cobra.Command{
		Use:   "password",
		Short: "Set or clear the workbench password for sign-in from other devices",
		Long: "Other devices on the network sign in to the workbench with this password. Spork\n" +
			"keeps a salted hash of it, never the password. Setting or clearing it ends every\n" +
			"session that was made from another device. The workbench listens on the network\n" +
			"only with control.host = 0.0.0.0, control.lan = true and a password, from the\n" +
			"next start of Spork. The connection is not encrypted: use it on a network you trust.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(newPasswordSetCmd(deps), newPasswordClearCmd(deps))
	return cmd
}

func newPasswordSetCmd(deps *passwordDeps) *cobra.Command {
	var fromStdin bool
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Set the workbench password; it asks twice and shows nothing",
		Long: "Set the workbench password. In a terminal it asks twice and shows nothing of\n" +
			"what you type. With --stdin it reads one line from standard input, for a script.\n" +
			"It never takes the password as an argument: the process list shows arguments.\n" +
			"A password has at least 12 characters and at most 256 bytes.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runPasswordSet(deps, fromStdin, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&fromStdin, "stdin", false, "read the password from one line of standard input")
	return cmd
}

func runPasswordSet(deps *passwordDeps, fromStdin bool, in io.Reader, out, prompts io.Writer) error {
	var pw string
	if fromStdin {
		line, err := readLine(in)
		if err != nil {
			return fmt.Errorf("read the password from standard input: %w", err)
		}
		pw = line
	} else {
		if !deps.isTerminal(in) {
			return passwordError{codeTerminalNeeded, "The input is not a terminal, so spork password set cannot ask without showing the password. " +
				"Pipe it in with --stdin. Nothing was changed."}
		}
		first, err := askHidden(deps, in, prompts, "Workbench password: ")
		if err != nil {
			return err
		}
		second, err := askHidden(deps, in, prompts, "Type it again: ")
		if err != nil {
			return err
		}
		if first != second {
			return passwordError{codePasswordMismatch, "The two passwords differ. Nothing was changed."}
		}
		pw = first
	}
	if err := password.Check(pw); err != nil {
		return passwordError{codePasswordInvalid, err.Error() + " Nothing was changed."}
	}
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	if err := layout.Ensure(); err != nil {
		return withCode(err)
	}
	record, err := password.Hash(pw, deps.iterations, deps.random)
	if err != nil {
		return err
	}
	if err := password.Write(layout.WorkbenchPasswordFile(), record); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "The workbench password is set. Every session that was made from another device has ended.\n"+
		"Spork listens on the network from its next start when control.host is 0.0.0.0 and control.lan is true.")
	return err
}

// askHidden writes the prompt and reads one line without showing it.
func askHidden(deps *passwordDeps, in io.Reader, prompts io.Writer, prompt string) (string, error) {
	fmt.Fprint(prompts, prompt)
	line, err := deps.readHidden(in)
	// The line break that the person typed was not shown either.
	fmt.Fprintln(prompts)
	if errors.Is(err, winsys.ErrUnsupported) {
		return "", passwordError{codeTerminalNeeded, "This system gives Spork no way to hide what you type. " +
			"Pipe the password in with --stdin. Nothing was changed."}
	}
	if err != nil {
		return "", fmt.Errorf("read the password: %w", err)
	}
	return line, nil
}

// readLine reads one line of at most password.MaxBytes bytes and returns it
// without its line break. Spaces stay: they can be a part of a password. A
// longer line comes back cut, longer than MaxBytes, and the rules refuse it.
func readLine(in io.Reader) (string, error) {
	r := bufio.NewReader(io.LimitReader(in, password.MaxBytes+2))
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimSuffix(line, "\n")
	return strings.TrimSuffix(line, "\r"), nil
}

// readHiddenLine reads one line from the console with its echo off. The
// echo comes back on also when the read fails. When the person presses
// Ctrl+C during the read, the echo comes back and the process ends with
// status 130.
func readHiddenLine(in io.Reader) (string, error) {
	f, ok := in.(*os.File)
	if !ok {
		return "", winsys.ErrUnsupported
	}
	echoOff, err := winsys.ConsoleEchoOff(f.Fd())
	if err != nil {
		return "", err
	}
	restore := onceError(echoOff)

	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	done := make(chan struct{})
	go func() {
		select {
		case <-interrupted:
			_ = restore()
			os.Exit(exitInterrupted)
		case <-done:
		}
	}()
	defer func() {
		signal.Stop(interrupted)
		close(done)
	}()

	line, readErr := readLine(f)
	if err := restore(); err != nil && readErr == nil {
		readErr = err
	}
	return line, readErr
}

// onceError returns a function that calls f the first time only, and returns
// the error of that first call on every call. The echo of a console is then
// turned back on once, whichever path asks first.
func onceError(f func() error) func() error {
	var once sync.Once
	var err error
	return func() error {
		once.Do(func() { err = f() })
		return err
	}
}

func newPasswordClearCmd(deps *passwordDeps) *cobra.Command {
	return &cobra.Command{
		Use:   "clear",
		Short: "Clear the workbench password; sign-in from other devices is then off",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			layout, err := deps.layout()
			if err != nil {
				return err
			}
			if err := password.Clear(layout.WorkbenchPasswordFile()); err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "The workbench password is cleared. Sign-in from other devices is off, and every session "+
				"that was made from another device has ended. From its next start Spork keeps the workbench on this machine.")
			return err
		},
	}
}
