package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/config"
)

// newConfigCmd builds "spork config". Its commands read and write the config
// file and never talk to the daemon, so they work when Spork does not run and
// when a broken setting keeps it from starting.
func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Show and change the settings",
		Long: "Spork keeps its settings in the file config.toml in its home folder.\n" +
			"These commands read and write that file. They do not need a running Spork.\n\n" +
			"Spork does not read the power.* and ui.* settings yet. The power.* settings\n" +
			"are kept for the sleep guard, the throttle guard and the lid policy, which\n" +
			"are not built. The workbench keeps its theme and plain speech in the browser.",
		// Without this check a mistyped command name would print the help
		// and exit with success.
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageError{fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath())}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(newConfigPathCmd(), newConfigShowCmd(), newConfigGetCmd(), newConfigSetCmd())
	return cmd
}

func newConfigPathCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "path",
		Short: "Print the path of the config file",
		Long: "Print the path of the config file. The file does not have to exist.\n" +
			"Without it every setting has its default.",
		Args: configArgs(0, 0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			layout, err := resolveLayout()
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), layout.ConfigFile())
			return err
		},
	}
}

func newConfigShowCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Print every setting and its value",
		Long: "Print every setting and its value, one on each line. A setting that holds\n" +
			"a list has one line for each entry.\n\n" +
			"The config file holds only the settings that differ from the defaults.\n" +
			"This command prints them all.",
		Args: configArgs(0, 0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfigWithPath()
			if err != nil {
				return err
			}
			if asJSON {
				err = writeJSON(cmd.OutOrStdout(), cfg)
			} else {
				err = writeSettings(cmd.OutOrStdout(), cfg, config.Keys())
			}
			if err != nil {
				return err
			}
			// A file that was edited by hand can hold values that Spork
			// cannot run with. They go to the error stream, so the output
			// above stays whole for a script.
			writeProblems(cmd.ErrOrStderr(), cfg.Validate())
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

func newConfigGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <key>",
		Short: "Print the value of one setting",
		Long: "Print the value of one setting and nothing else. A setting that holds a\n" +
			"list prints one entry on each line.\n\n" +
			"Run 'spork config show' to list the settings.",
		Example: "  spork config get gateway.port",
		Args:    configArgs(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfigWithPath()
			if err != nil {
				return err
			}
			value, err := config.Get(cfg, args[0])
			if err != nil {
				return withCode(err)
			}
			// An empty list is no lines, not one empty line.
			if value == "" && config.IsList(args[0]) {
				return nil
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), value)
			return err
		},
	}
}

func newConfigSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set <key> <value>...",
		Short: "Change one setting in the config file",
		Long: "Change one setting and write the config file. A value that Spork cannot run\n" +
			"with changes nothing.\n\n" +
			"A file that was edited by hand can hold a value that Spork cannot run with.\n" +
			"Correct that setting first, with this command or in the file. Until then\n" +
			"this command changes no other setting.\n\n" +
			"A setting that holds a list takes one value for each entry. An empty value\n" +
			"clears the list.\n\n" +
			"Run 'spork config show' to list the settings.",
		Example: "  spork config set gateway.port 9000\n" +
			"  spork config set history.retention_days 90\n" +
			"  spork config set models.extra_dirs <folder> <folder>\n" +
			"  spork config set models.extra_dirs \"\"",
		Args: configArgs(2, -1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key, values := args[0], args[1:]
			layout, err := resolveLayout()
			if err != nil {
				return err
			}
			cfg, stale, err := setConfig(cmd.Context(), layout, key, values)
			if err != nil {
				return withCode(err)
			}
			if err := writeSettings(cmd.OutOrStdout(), cfg, []string{key}); err != nil {
				return err
			}
			// After a repair the file can still hold another problem.
			writeProblems(cmd.ErrOrStderr(), stale)
			return nil
		},
	}
}

// setConfig sets key to values in the config file of layout. It returns the
// settings as the file holds them after the call, and the problems that the
// file had before and that stay. The file is written only when the value
// changes. With a home, the decision and the write run under the lock of the
// file, so a writer that runs at the same time cannot change the file in
// between.
func setConfig(ctx context.Context, layout config.Layout, key string, values []string) (config.Config, []config.Problem, error) {
	path := layout.ConfigFile()
	var stale []config.Problem
	// A changed value creates the folders of the home first. Only a value
	// that changes does, so a set that changes nothing creates nothing.
	decide := func(c *config.Config) error {
		s, changed, err := applySet(c, path, key, values)
		if err != nil {
			return err
		}
		stale = s
		if !changed {
			return config.ErrNoChange
		}
		return layout.Ensure()
	}
	if _, err := os.Stat(layout.Home); !os.IsNotExist(err) {
		cfg, err := config.Update(ctx, path, decide)
		return cfg, stale, err
	}
	// Without a home there is no file and no writer. The set is decided on
	// the defaults. A value that changes creates the home, and the write then
	// runs under the lock.
	cfg, err := config.Load(path)
	if err != nil {
		return config.Config{}, nil, err
	}
	if err := decide(&cfg); errors.Is(err, config.ErrNoChange) {
		return cfg, stale, nil
	} else if err != nil {
		return config.Config{}, nil, err
	}
	cfg, err = config.Update(ctx, path, decide)
	return cfg, stale, err
}

// applySet sets key to values in cfg and checks the result, as "spork config
// set" does. It returns the problems that the file had before the set and
// that stay (stale), and whether the value of key changed. An error means
// that the file must not change; path names the file in the message. The
// caller adds the code of the error.
func applySet(cfg *config.Config, path, key string, values []string) (stale []config.Problem, changed bool, err error) {
	before, err := config.Get(*cfg, key)
	if err != nil {
		return nil, false, err
	}
	// The usual cause is a path with a space and no quotes. Without this
	// check the second half of the path would be lost.
	if len(values) > 1 && !config.IsList(key) {
		return nil, false, usageError{fmt.Errorf("%s takes one value, and the command has %d; put quotes around a value that has spaces", key, len(values))}
	}
	// The file can hold a problem before this command runs, because a user
	// can edit it by hand.
	old := cfg.Validate()
	if err := config.Set(cfg, key, strings.Join(values, "\n")); err != nil {
		return nil, false, err
	}
	problems := cfg.Validate()
	// A fresh problem comes from the new value. A stale problem was in the
	// file and is about another setting.
	var fresh []config.Problem
	for _, p := range problems {
		if p.Key != key && slices.Contains(old, p) {
			stale = append(stale, p)
		} else {
			fresh = append(fresh, p)
		}
	}
	// A set that ends a problem of the file is written even when another
	// problem stays. Without this rule the command could not repair a file
	// with two wrong settings: the set of each one would fail on the other.
	repairs := slices.ContainsFunc(old, func(p config.Problem) bool {
		return !slices.Contains(problems, p)
	})
	if len(fresh) > 0 || (len(stale) > 0 && !repairs) {
		return nil, false, notChanged(path, fresh, stale)
	}
	after, err := config.Get(*cfg, key)
	if err != nil {
		return nil, false, err
	}
	return stale, after != before, nil
}

// configArgs checks the number of arguments of a config command. A wrong
// number is a usage error, so the command exits with ExitUsage. A most of -1
// means no upper limit.
func configArgs(least, most int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) >= least && (most < 0 || len(args) <= most) {
			return nil
		}
		usage := cmd.CommandPath() + strings.TrimPrefix(cmd.Use, cmd.Name())
		return usageError{fmt.Errorf("wrong number of arguments; usage: %s", usage)}
	}
}

// resolveLayout finds the home directory of this user from the environment.
func resolveLayout() (config.Layout, error) {
	home, err := config.ResolveHome(os.Getenv, runtime.GOOS)
	if err != nil {
		return config.Layout{}, withCode(err)
	}
	return config.Layout{Home: home}, nil
}

// loadConfigWithPath reads the config file of this user. A missing file gives
// the defaults. Its errors keep the path of the file, because a person who
// runs spork config show or get needs it to correct the file.
func loadConfigWithPath() (config.Config, error) {
	layout, err := resolveLayout()
	if err != nil {
		return config.Config{}, err
	}
	cfg, err := config.Load(layout.ConfigFile())
	if err != nil {
		return config.Config{}, withCode(err)
	}
	return cfg, nil
}

// loadConfig reads the config file of this user, as loadConfigWithPath does.
// Its errors name the config file without its path (D1635-2).
func loadConfig() (config.Layout, config.Config, error) {
	layout, err := resolveLayout()
	if err != nil {
		return config.Layout{}, config.Config{}, err
	}
	path := layout.ConfigFile()
	cfg, err := config.Load(path)
	if err != nil {
		return config.Layout{}, config.Config{}, withCode(hidePath(err, path))
	}
	return layout, cfg, nil
}

// hiddenPathError is an error with a text that holds no path.
type hiddenPathError struct {
	text string
	err  error
}

func (e *hiddenPathError) Error() string { return e.text }
func (e *hiddenPathError) Unwrap() error { return e.err }

// hidePath words an error of the config file without its path. errors.As
// still finds the config problem under it.
func hidePath(err error, path string) error {
	text := err.Error()
	if rest, ok := strings.CutPrefix(text, path+": "); ok {
		text = "The config file is not valid: " + rest
	} else {
		text = strings.ReplaceAll(text, "the config file "+path, "the config file")
	}
	return &hiddenPathError{text: strings.TrimSuffix(text, ".") + ". Find the file with spork config path.", err: err}
}

// withCode puts the stable code of a config problem after its message, so a
// user can search for it and a report can name it.
func withCode(err error) error {
	var p config.Problem
	if errors.As(err, &p) {
		return fmt.Errorf("%w [%s]", err, p.Code)
	}
	return err
}

// writeProblems prints the problems of the settings, one on each line, in
// the form of an error of this program.
func writeProblems(w io.Writer, problems []config.Problem) {
	for _, p := range problems {
		fmt.Fprintf(w, "spork: problem: %s [%s]\n", p.Message, p.Code)
	}
}

// notChanged is the error of a set that changes nothing. The fresh problems
// come from the new value. The stale problems were in the file at path
// before the command ran, and the error says how to correct them.
func notChanged(path string, fresh, stale []config.Problem) error {
	count := func(n int, one, many string) string {
		if n == 1 {
			return one
		}
		return fmt.Sprintf(many, n)
	}
	var b strings.Builder
	list := func(problems []config.Problem) {
		for _, p := range problems {
			fmt.Fprintf(&b, "\n  %s [%s]", p.Message, p.Code)
		}
	}
	b.WriteString("the config file was not changed, because ")
	if len(fresh) > 0 {
		b.WriteString(count(len(fresh), "the settings would have a problem:", "the settings would have %d problems:"))
		list(fresh)
		if len(stale) > 0 {
			b.WriteString(count(len(stale), "\nThe file also has a problem already:", "\nThe file also has %d problems already:"))
		}
	} else {
		b.WriteString(count(len(stale), "it already has a problem:", "it already has %d problems:"))
	}
	list(stale)
	if len(stale) > 0 {
		var keys []string
		for _, p := range stale {
			if !slices.Contains(keys, p.Key) {
				keys = append(keys, p.Key)
			}
		}
		if len(keys) == 1 {
			fmt.Fprintf(&b, "\nCorrect %s first: run 'spork config set %s <value>', or edit %s.", keys[0], keys[0], path)
		} else {
			last := len(keys) - 1
			fmt.Fprintf(&b, "\nCorrect %s and %s first: run 'spork config set <key> <value>' for each, or edit %s.", strings.Join(keys[:last], ", "), keys[last], path)
		}
	}
	return errors.New(b.String())
}

// writeSettings prints "key = value" for each key. A list has one line for
// each entry, and one line with no value when it is empty.
func writeSettings(w io.Writer, cfg config.Config, keys []string) error {
	for _, key := range keys {
		value, err := config.Get(cfg, key)
		if err != nil {
			return err
		}
		lines := []string{value}
		if config.IsList(key) {
			lines = strings.Split(value, "\n")
		}
		for _, line := range lines {
			// An empty value must not leave a space at the end of the line.
			if line != "" {
				line = " " + line
			}
			if _, err := fmt.Fprintf(w, "%s =%s\n", key, line); err != nil {
				return err
			}
		}
	}
	return nil
}
