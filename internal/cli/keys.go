package cli

import (
	"errors"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/gateway"
)

// openKeys opens the key store of this user's home and reads the config for
// the LAN rule. The command works on the file itself, so it works whether
// the daemon runs or not: a running daemon reads the file again at its next
// request. With prepare, it creates the folders of the home first.
func openKeys(prepare bool) (*gateway.Keys, config.Config, error) {
	layout, cfg, err := loadConfig()
	if err != nil {
		return nil, config.Config{}, err
	}
	if prepare {
		if err := layout.Ensure(); err != nil {
			return nil, config.Config{}, withCode(err)
		}
	}
	return gateway.NewKeys(gateway.KeysOptions{Dir: layout.StateDir()}), cfg, nil
}

// withKeyCode puts the stable code of a key error after its message.
func withKeyCode(err error) error {
	var ge *gateway.Error
	if errors.As(err, &ge) {
		return fmt.Errorf("%w [%s]", err, ge.Code)
	}
	return err
}

func newKeysCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "keys",
		Short: "List, create and revoke the API keys of the gateway",
		Long: "A program that calls the gateway sends an API key as Authorization: Bearer <key>\n" +
			"or as x-api-key: <key>. Once a key exists, every request needs one. An address\n" +
			"that other machines can reach needs at least one key.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(newKeysListCmd(), newKeysCreateCmd(), newKeysRevokeCmd())
	return cmd
}

func newKeysListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the API keys; their values are never shown again",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			keys, _, err := openKeys(false)
			if err != nil {
				return err
			}
			list, err := keys.List()
			if err != nil {
				return err
			}
			writeKeyList(cmd.OutOrStdout(), list)
			return nil
		},
	}
}

func newKeysCreateCmd() *cobra.Command {
	var scope string
	cmd := &cobra.Command{
		Use:   "create NAME",
		Short: "Create an API key and print its value once",
		Long: "Create an API key and print its value on standard output, alone on its line.\n" +
			"Spork keeps a hash of the key, so it cannot show the value again.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			keys, _, err := openKeys(true)
			if err != nil {
				return err
			}
			info, value, err := keys.Create(args[0], gateway.Scope(scope))
			if err != nil {
				return withKeyCode(err)
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Created the key %s (%s, scope %s). Copy it now: Spork does not show it again.\n",
				info.ID, info.Name, info.Scope)
			_, err = fmt.Fprintln(cmd.OutOrStdout(), value)
			return err
		},
	}
	cmd.Flags().StringVar(&scope, "scope", string(gateway.ScopeInference),
		"inference, or inference+models to also list the models and load one on demand")
	return cmd
}

func newKeysRevokeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "revoke ID",
		Short: "Revoke an API key; requests with it are refused at once",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			keys, cfg, err := openKeys(true)
			if err != nil {
				return err
			}
			info, err := keys.Revoke(args[0], gateway.IsLANHost(cfg.Gateway.Host))
			if err != nil {
				return withKeyCode(err)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Revoked the key %s (%s). Requests with it are refused at once.\n", info.ID, info.Name)
			return err
		},
	}
}

// writeKeyList prints the keys as a table for people.
func writeKeyList(w io.Writer, list []gateway.KeyInfo) {
	if len(list) == 0 {
		fmt.Fprintln(w, "No API key exists. Programs on this machine can use the gateway without a key.")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tSCOPE\tCREATED\tLAST USED")
	for _, k := range list {
		used := "never"
		if !k.LastUsed.IsZero() {
			used = k.LastUsed.Local().Format(time.DateTime)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", k.ID, k.Name, k.Scope, k.Created.Local().Format(time.DateTime), used)
	}
	_ = tw.Flush()
}
