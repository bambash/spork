package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// listAPI is what spork models list asks of the daemon. *client.Client has
// these methods.
type listAPI interface {
	fitReader
	Models(ctx context.Context) ([]apitypes.Model, error)
	Fleet(ctx context.Context) ([]apitypes.Instance, error)
	Close()
}

// listDeps are the parts of the list command that tests replace.
type listDeps struct {
	layout func() (config.Layout, error)
	api    func(config.Layout) (listAPI, error)
}

// defaultListDeps returns the real dependencies.
func defaultListDeps() *listDeps {
	return &listDeps{
		layout: func() (config.Layout, error) {
			layout, _, err := loadConfig()
			return layout, err
		},
		api: func(layout config.Layout) (listAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
	}
}

// stateNotLoaded is the state of a model that no instance has.
const stateNotLoaded = "not_loaded"

// modelEntry is one model in the JSON of spork models list. The names and the
// values are those of the API. It leaves out the path of the model (D1604).
type modelEntry struct {
	ID            string             `json:"id"`
	Name          string             `json:"name"`
	Engine        string             `json:"engine"`
	Format        string             `json:"format"`
	Kind          apitypes.ModelKind `json:"kind"`
	SizeBytes     int64              `json:"size_bytes"`
	ContextLength int                `json:"context_length"`
	Vision        bool               `json:"vision"`
	Demo          bool               `json:"demo"`
	// Loaded says that the model is ready. State is the state of its
	// instance, or not_loaded.
	Loaded bool   `json:"loaded"`
	State  string `json:"state"`
	// Fit is the entry of GET /api/v1/models/fit, or null without one.
	Fit *apitypes.FitListEntry `json:"fit"`
}

// newModelsListCmd returns spork models list. A nil deps means the real
// dependencies.
func newModelsListCmd(deps *listDeps) *cobra.Command {
	if deps == nil {
		deps = defaultListDeps()
	}
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the installed models",
		Long: "List the models of the model folders: the ID, the name, the size, the engine,\n" +
			"whether the model fits the memory, and whether it is loaded.\n" +
			"Spork must be running.",
		Args: usageArgs(0, 0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runModelsList(commandContext(cmd), deps, asJSON, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the models as JSON")
	return cmd
}

// listRow is one model of the list, with what the table and the JSON show of it.
type listRow struct {
	model apitypes.Model
	// inst is the instance that the row shows, when known is true.
	inst  apitypes.Instance
	known bool
	fit   *apitypes.FitListEntry
}

// runModelsList prints the installed models. A fit that cannot be read leaves
// the fit column empty and adds a note on stderr; a stopped or a silent daemon
// ends the command.
func runModelsList(ctx context.Context, deps *listDeps, asJSON bool, stdout, stderr io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	models, err := bounded(ctx, api.Models)
	if err != nil {
		return apiError(err)
	}
	fleet, err := bounded(ctx, api.Fleet)
	if err != nil {
		return apiError(err)
	}
	fit, err := readFitList(ctx, api, fitCandidates(models))
	if err != nil {
		if errors.Is(err, client.ErrNotRunning) || errors.Is(err, client.ErrNoAnswer) {
			return apiError(err)
		}
		if _, werr := fmt.Fprintf(stderr, "Spork could not check the fit of the models: %s\n", apiError(err).Error()); werr != nil {
			return werr
		}
		fit = apitypes.FitListResponse{}
	}

	byModel := make(map[string]apitypes.FitListEntry, len(fit.Models))
	for _, e := range fit.Models {
		byModel[e.Model] = e
	}
	rows := make([]listRow, 0, len(models))
	for _, m := range models {
		row := listRow{model: m}
		row.inst, row.known = listInstance(fleet, m.ID)
		if e, ok := byModel[m.ID]; ok {
			row.fit = &e
		}
		rows = append(rows, row)
	}

	if asJSON {
		entries := make([]modelEntry, 0, len(rows))
		for _, row := range rows {
			entries = append(entries, entryOfModel(row))
		}
		return writeJSON(stdout, map[string][]modelEntry{"models": entries})
	}
	if len(rows) == 0 {
		_, err := fmt.Fprintln(stdout, "No model is installed. Download one with spork pull.")
		return err
	}
	tw := newTable(stdout)
	fmt.Fprintln(tw, "MODEL\tNAME\tSIZE\tENGINE\tFIT\tSTATE")
	for _, row := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			plain(row.model.ID), listName(row.model), listSize(row.model), dashIfEmpty(plain(row.model.Engine)),
			listFit(row), listState(row))
	}
	return tw.Flush()
}

// fitCandidates returns the models that the fit route is asked about: the
// drafts and the files of an unknown type have no fit, so they are left out.
func fitCandidates(models []apitypes.Model) []apitypes.Model {
	out := make([]apitypes.Model, 0, len(models))
	for _, m := range models {
		if m.Kind != apitypes.ModelKindDraft && m.Kind != apitypes.ModelKindOther {
			out = append(out, m)
		}
	}
	return out
}

// listInstance returns the instance that the list shows for a model: the
// ready or the starting one, or else the first instance that spork ps lists
// as unloadable. A stopping instance counts, so the list shows its state. An
// instance that ended without a confirmed stop counts too, because its engine
// may still hold memory.
func listInstance(fleet []apitypes.Instance, model string) (apitypes.Instance, bool) {
	if in, ok := findActive(fleet, model); ok {
		return in, true
	}
	for _, in := range fleet {
		if in.Model == model && unloadable(in) {
			return in, true
		}
	}
	return apitypes.Instance{}, false
}

// entryOfModel returns the JSON shape of a row. It holds no path (D1604).
func entryOfModel(row listRow) modelEntry {
	m := row.model
	e := modelEntry{
		ID:            m.ID,
		Name:          m.Name,
		Engine:        m.Engine,
		Format:        m.Format,
		Kind:          m.Kind,
		SizeBytes:     m.SizeBytes,
		ContextLength: m.ContextLength,
		Vision:        m.Vision,
		Demo:          m.Demo,
		State:         stateNotLoaded,
		Fit:           row.fit,
	}
	if row.known {
		e.State = string(row.inst.State)
		e.Loaded = row.inst.State == apitypes.InstanceReady
	}
	return e
}

// listName is the name of a model for people. A draft and a file of an
// unknown type say so.
func listName(m apitypes.Model) string {
	name := plain(m.Name)
	switch m.Kind {
	case apitypes.ModelKindDraft:
		name += " (draft)"
	case apitypes.ModelKindOther:
		name += " (unknown type)"
	}
	return name
}

// listSize is the size of a model for people, or a dash when it is not known.
func listSize(m apitypes.Model) string {
	if m.SizeBytes <= 0 {
		return "-"
	}
	return bytesText(m.SizeBytes)
}

// listFit is the fit label of a row for people, or a dash when there is none.
func listFit(row listRow) string {
	if row.fit == nil || row.fit.Label == nil {
		return "-"
	}
	return fitText(fitLabelWords, string(*row.fit.Label), runtime.GOOS, fitWord{text: "Not known"})
}

// listState is the state of a row for people: the state of its instance, or
// not loaded.
func listState(row listRow) string {
	if !row.known {
		return "not loaded"
	}
	return stateText(row.inst)
}

// dashIfEmpty returns a dash for an empty text, so that a table cell is never empty.
func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
