package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/units"
)

// The codes of the refusals of spork models rm that come from the command
// itself. The refusals of the daemon keep the codes of the delete routes.
const (
	// codeModelAmbiguous: the name fits more than one model. Pass the ID.
	codeModelAmbiguous = "model_ambiguous"
	// codeConfirmNeeded: the input is not a terminal, so the command cannot
	// ask, and --yes was not given.
	codeConfirmNeeded = "confirm_needed"
	// codeNotRunning: the daemon does not run, and only the daemon deletes.
	codeNotRunning = "not_running"
	// codePreviewMismatch: the daemon answered with the preview of another model.
	codePreviewMismatch = "preview_mismatch"
)

// confirmWord is the word that a person types to confirm a delete.
const confirmWord = "delete"

// modelsAPI is what the models command asks of the daemon. *client.Client
// has these methods.
type modelsAPI interface {
	Do(ctx context.Context, method, path string, in, out any) error
	Close()
}

// modelsDeps are the parts of the models command that tests replace.
type modelsDeps struct {
	layout func() (config.Layout, error)
	api    func(config.Layout) (modelsAPI, error)
	// isTerminal reports whether the input is a terminal that a person
	// types into.
	isTerminal func(io.Reader) bool
}

// modelsError is a refusal for the user with its stable code. Its message
// keeps its capital letter and its full stop. detail follows the code, on
// lines of its own.
type modelsError struct {
	code, message, detail string
}

func (e modelsError) Error() string { return e.message + " [" + e.code + "]" + e.detail }

// defaultModelsDeps returns the real dependencies.
func defaultModelsDeps() *modelsDeps {
	return &modelsDeps{
		layout: func() (config.Layout, error) {
			layout, _, err := loadConfig()
			return layout, err
		},
		api: func(layout config.Layout) (modelsAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		isTerminal: isTerminal,
	}
}

// isTerminal reports whether r is a terminal or a console. A pipe, a file,
// the null device and a reader that is not a file are not.
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0 && isConsole(f)
}

func newModelsCmd(deps *modelsDeps) *cobra.Command {
	if deps == nil {
		deps = defaultModelsDeps()
	}
	cmd := &cobra.Command{
		Use:   "models",
		Short: "Manage the models of the model folders",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(newModelsListCmd(nil))
	cmd.AddCommand(newModelsRmCmd(deps))
	return cmd
}

func newModelsRmCmd(deps *modelsDeps) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "rm MODEL",
		Short: "Delete a model of the main models folder, after a preview",
		Long: "Delete the files of a model of the main models folder. " + modelArgNames + ", when no other\n" +
			"model has that name.\n\n" +
			"The command prints every path that the delete removes, and the size. On a\n" +
			"terminal it then asks you to type \"delete\". Without a terminal it needs --yes.\n" +
			"The running Spork deletes the files; this command deletes nothing itself.\n" +
			"A delete is final: there is no recycle bin and no undo.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			return runModelsRm(ctx, deps, args[0], yes, cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "delete without a question, for scripts; the preview is still printed")
	return cmd
}

// runModelsRm finds the model, prints the preview of its delete, asks, and
// deletes through the daemon with the token of the preview.
func runModelsRm(ctx context.Context, deps *modelsDeps, arg string, yes bool, in io.Reader, out io.Writer) error {
	// The question needs a person. The check comes first, so a script
	// without --yes learns it before any request.
	if !yes && !deps.isTerminal(in) {
		return modelsError{code: codeConfirmNeeded,
			message: "The input is not a terminal, so spork models rm cannot ask. Pass --yes to delete without a question. Nothing was deleted."}
	}
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	list, err := bounded(ctx, func(c context.Context) (apitypes.ModelsResponse, error) {
		var out apitypes.ModelsResponse
		err := api.Do(c, http.MethodGet, "/api/v1/models", nil, &out)
		return out, err
	})
	if err != nil {
		return rmError(err)
	}
	model, err := findModel(list.Models, arg)
	if err != nil {
		return err
	}
	route := "/api/v1/library/" + url.PathEscape(model.ID) + "/delete"
	preview, err := bounded(ctx, func(c context.Context) (apitypes.ModelDeletePreview, error) {
		var out apitypes.ModelDeletePreview
		err := api.Do(c, http.MethodPost, route+"/preview", nil, &out)
		return out, err
	})
	if err != nil {
		return rmError(err)
	}
	if preview.Model != model.ID {
		return modelsError{code: codePreviewMismatch, message: fmt.Sprintf(
			"Spork answered with the preview of another model (%s) than the one asked for (%s). Nothing was deleted.", preview.Model, model.ID)}
	}
	writeDeletePreview(out, preview)
	if !yes {
		fmt.Fprintf(out, "Type %q to delete these files, or press Enter to keep them: ", confirmWord)
		answer, _ := bufio.NewReader(in).ReadString('\n')
		if strings.TrimSpace(answer) != confirmWord {
			_, err := fmt.Fprintln(out, "Nothing was deleted.")
			return err
		}
	}
	// A cut does not stop the delete in the daemon. The daemon goes on with it,
	// but a file that is held is then not retried, and the download may stay in
	// the list. The limit is long, so that a delete which is still retrying is
	// not cut. A delete that runs out of it may still finish.
	dctx, cancel := context.WithTimeout(ctx, modelDeleteTimeout)
	defer cancel()
	var res apitypes.ModelDeleteResult
	if err := api.Do(dctx, http.MethodPost, route, apitypes.ModelDeleteRequest{Token: preview.Token}, &res); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return serveError{exit: exitNoAnswer, code: codeNoAnswer,
				message: "Spork did not answer in time. The delete may still run. See spork models list."}
		}
		return rmError(err)
	}
	_, err = fmt.Fprintf(out, "Deleted %d paths. %s of disk space is free again.\n", len(res.Deleted), bytesText(res.FreedBytes))
	return err
}

// modelDeleteTimeout bounds the delete of a model. It is long on purpose: when
// the request ends, the daemon stops waiting between retries of a held file,
// and a deleted download can stay in the download list.
const modelDeleteTimeout = 2 * time.Minute

// rmError turns an error of a read or a preview of spork models rm into its
// error. Neither one deletes, so a call that runs out of its time says that
// nothing was deleted. A refusal of the daemon keeps its code, and every other
// error is worded as in the other commands. The delete has its own time limit
// and its own words, so it does not come here for a deadline.
func rmError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return serveError{exit: exitNoAnswer, code: codeNoAnswer,
			message: "Spork did not answer in time. Nothing was deleted."}
	}
	var ce *client.Error
	if errors.As(err, &ce) && ce.Code != "" {
		return daemonRefusal(err)
	}
	return apiError(err)
}

// findModel returns the model whose ID is arg. Otherwise it returns the one
// model that has arg as its display name without regard to case, as its
// served name, or as its short name. The names are one set, with no order
// between them: a delete is final, so a text that fits two models is refused
// (D1698-2). A loaded model does not win, and no prefix counts.
func findModel(list []apitypes.Model, arg string) (apitypes.Model, error) {
	for _, m := range list {
		if m.ID == arg {
			return m, nil
		}
	}
	var named []apitypes.Model
	for _, m := range list {
		if strings.EqualFold(m.Name, arg) || (m.ServedName != "" && m.ServedName == arg) || (m.Alias != "" && m.Alias == arg) {
			named = append(named, m)
		}
	}
	switch len(named) {
	case 1:
		return named[0], nil
	case 0:
		return apitypes.Model{}, modelsError{code: apitypes.CodeModelNotFound, message: fmt.Sprintf(
			"Spork knows no model with the ID or the name %q. The Models page lists the models.", arg)}
	}
	var b strings.Builder
	for _, m := range named {
		fmt.Fprintf(&b, "\n  %s  %s", m.ID, m.Path)
	}
	return apitypes.Model{}, modelsError{code: codeModelAmbiguous, detail: b.String(), message: fmt.Sprintf(
		"%d models have the name %q. Pass the ID of the one to delete.", len(named), arg)}
}

// daemonRefusal turns an error answer of the daemon into a refusal with the
// code of the route. A delete that stopped part way also names the paths
// that are still on the disk.
func daemonRefusal(err error) error {
	var ce *client.Error
	if !errors.As(err, &ce) || ce.Code == "" {
		return err
	}
	refusal := modelsError{code: ce.Code, message: ce.Message}
	if ce.Code == apitypes.CodeModelDeleteIncomplete {
		if list, ok := ce.Detail[apitypes.ModelDeleteDetailRemaining].([]any); ok && len(list) > 0 {
			var b strings.Builder
			b.WriteString("\nStill on the disk:")
			for _, p := range list {
				if s, ok := p.(string); ok {
					b.WriteString("\n  " + s)
				}
			}
			refusal.detail = b.String()
		}
	}
	return refusal
}

// writeDeletePreview prints what a delete removes: the model, every path
// with its size, the download, the other models that go with it, and the
// paths that stay.
func writeDeletePreview(w io.Writer, p apitypes.ModelDeletePreview) {
	fmt.Fprintf(w, "Delete %s (%s) from the main models folder %s.\n", p.Name, p.Model, p.Root)
	if p.Download != nil {
		fmt.Fprintf(w, "The model is the download %s (%s) in %s.\n", p.Download.Repo, p.Download.Label, p.Download.Folder)
	}
	fmt.Fprintf(w, "Spork deletes these %d paths, %s in all:\n", len(p.Paths), bytesText(p.TotalBytes))
	for _, path := range p.Paths {
		if path.Folder {
			fmt.Fprintf(w, "  %s  (folder)\n", path.Path)
			continue
		}
		fmt.Fprintf(w, "  %s  %s\n", path.Path, bytesText(path.SizeBytes))
	}
	if len(p.OtherModels) > 0 {
		fmt.Fprintln(w, "These models of the same download are deleted too:")
		for _, m := range p.OtherModels {
			fmt.Fprintf(w, "  %s (%s)\n", m.Name, m.ID)
		}
	}
	if p.Download != nil && p.Download.StaysCount > 0 {
		fmt.Fprintln(w, "These paths stay, because the download does not own them:")
		for _, s := range p.Download.Stays {
			fmt.Fprintf(w, "  %s\n", s)
		}
		if more := p.Download.StaysCount - len(p.Download.Stays); more > 0 {
			fmt.Fprintf(w, "  and %d more\n", more)
		}
	}
	fmt.Fprintln(w, "A delete is final: there is no recycle bin and no undo.")
}

// bytesText writes a size for people, as the workbench writes it.
func bytesText(n int64) string {
	if s, ok := units.Bytes(n); ok {
		return s.String()
	}
	return fmt.Sprintf("%d bytes", n)
}
