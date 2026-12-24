package cli

import (
	"fmt"
	"strconv"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// topDoc is one frame as the JSON of spork top shows it. It is the command's own
// shape. It holds no text of the engine, no command line, no setting, no port,
// no process ID and no folder.
type topDoc struct {
	At     time.Time  `json:"at"` // when the command read the frame, in UTC
	Memory topMemory  `json:"memory"`
	Models []topModel `json:"models"` // never null
}

// topMemory is the memory of the machine in one frame.
type topMemory struct {
	SampledAt *time.Time `json:"sampled_at"` // null before the first sample
	Shared    *bool      `json:"shared"`     // null when Spork cannot tell
	GPU       topAmount  `json:"gpu"`
	RAM       topAmount  `json:"ram"`
}

// topAmount is a size of memory with its parts. A part that is not known is null.
type topAmount struct {
	UsedBytes  *int64 `json:"used_bytes"`
	FreeBytes  *int64 `json:"free_bytes"`
	TotalBytes *int64 `json:"total_bytes"`
}

// topModel is one instance in one frame.
type topModel struct {
	Instance    string   `json:"instance"`
	Model       string   `json:"model"`
	ModelName   string   `json:"model_name"`
	Recipe      *string  `json:"recipe"`
	State       string   `json:"state"`
	Progress    *float64 `json:"progress"`
	Pinned      *bool    `json:"pinned"` // null when the policy cannot be read
	InFlight    int      `json:"in_flight"`
	FailureCode *string  `json:"failure_code"`
	LastSpeed   *float64 `json:"last_reply_tokens_per_second"`
}

// topFrame is one frame of the view: the JSON, and what the text needs from the
// instances.
type topFrame struct {
	at        time.Time
	doc       topDoc
	rows      []apitypes.Instance
	fleet     []apitypes.Instance
	linux     bool
	sampleAge time.Duration
}

// usedAndFree returns a used and a free amount of a total. Both are null when
// a value is missing, negative or above the total. The total stays when it is
// known and above 0.
func usedAndFree(used, total *int64) topAmount {
	a := topAmount{TotalBytes: positiveBytes(total)}
	if used == nil || a.TotalBytes == nil || *used < 0 || *used > *a.TotalBytes {
		return a
	}
	u := *used
	f := *a.TotalBytes - u
	a.UsedBytes, a.FreeBytes = &u, &f
	return a
}

// freeAndTotal returns the used and the free amount of a memory that has an
// available part. The used part is the total less the available one.
func freeAndTotal(available, total *int64) topAmount {
	a := topAmount{TotalBytes: positiveBytes(total)}
	if available == nil || a.TotalBytes == nil || *available < 0 || *available > *a.TotalBytes {
		return a
	}
	f := *available
	u := *a.TotalBytes - f
	a.UsedBytes, a.FreeBytes = &u, &f
	return a
}

// positiveBytes returns a copy of a size above 0, or nil.
func positiveBytes(n *int64) *int64 {
	if n == nil || *n <= 0 {
		return nil
	}
	v := *n
	return &v
}

// amountText is a size for people, or "-" without a value.
func amountText(n *int64) string {
	if n == nil {
		return "-"
	}
	return bytesText(*n)
}

// lines returns one frame as text for a width. A width of 0 is no limit.
func (f topFrame) lines(width int, head string) []string {
	out := []string{head, ""}
	out = append(out, f.memoryLines(width)...)
	switch {
	case f.doc.Memory.SampledAt == nil:
		out = append(out, "Spork has no memory reading yet.")
	case f.sampleAge > topSampleOld:
		out = append(out, fmt.Sprintf("The memory numbers are %d seconds old.", int(f.sampleAge/time.Second)))
	}
	if s := f.doc.Memory.Shared; s != nil && *s {
		out = append(out, "The CPU and the GPU share one memory.")
	}
	out = append(out, "")
	if len(f.rows) == 0 {
		return append(out, "No model is loaded. Load one with spork load MODEL.")
	}
	out = append(out, f.modelLines(width)...)
	return append(out, f.modelNotes()...)
}

// memoryLines is the table of the memory.
func (f topFrame) memoryLines(width int) []string {
	gpu, ram := "GPU memory share", "Windows RAM"
	if f.linux {
		gpu, ram = "GPU memory", "RAM"
	}
	m := f.doc.Memory
	rows := [][]string{
		{gpu, amountText(m.GPU.UsedBytes), amountText(m.GPU.FreeBytes), amountText(m.GPU.TotalBytes)},
		{ram, amountText(m.RAM.UsedBytes), amountText(m.RAM.FreeBytes), amountText(m.RAM.TotalBytes)},
	}
	cols := []liveColumn{{head: "MEMORY"}, {head: "IN USE"}, {head: "FREE", drop: 2}, {head: "TOTAL", drop: 1}}
	return fitTable(cols, rows, 10, width)
}

// modelLines is the table of the instances, in the order of the daemon.
func (f topFrame) modelLines(width int) []string {
	rows := make([][]string, 0, len(f.rows))
	for i, in := range f.rows {
		m := f.doc.Models[i]
		rows = append(rows, []string{
			displayName(in),
			stateText(in),
			orDash(in.Recipe),
			pinnedText(m.Pinned),
			strconv.Itoa(m.InFlight),
			lastSpeedText(m.LastSpeed),
		})
	}
	cols := []liveColumn{
		{head: "MODEL"},
		{head: "STATE"},
		{head: "RECIPE", drop: 2, most: 16},
		{head: "PINNED", drop: 1},
		{head: "IN FLIGHT", drop: 4},
		{head: "LAST SPEED", drop: 3},
	}
	return fitTable(cols, rows, 20, width)
}

// modelNotes are the lines that say what a row waits for.
func (f topFrame) modelNotes() []string {
	var out []string
	for _, in := range f.rows {
		switch {
		case heldReason(in) != "":
			out = append(out, displayName(in)+" is not ready yet. See spork ps.")
		case in.Replaces != nil && in.State == apitypes.InstanceQueued:
			out = append(out, queuedLine(in, f.fleet))
		case in.Replaces != nil && in.Replaces.Unload == apitypes.ReplaceUnloadStarted:
			out = append(out, "Unloading "+plain(in.Replaces.ModelName))
		}
	}
	return out
}

// pinnedText is yes, -, or ? when the policy cannot be read.
func pinnedText(p *bool) string {
	switch {
	case p == nil:
		return "?"
	case *p:
		return "yes"
	}
	return "-"
}

// lastSpeedText is the speed of the last reply, or "-" without one.
func lastSpeedText(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.1f tok/s", *v)
}
