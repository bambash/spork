package fake

import "github.com/bambash/spork/internal/engine"

// DemoModel is a model that only the fake engine can serve. It has no
// files, so a demo and a screenshot need no download.
type DemoModel struct {
	// Ref is the model as a launch request takes it.
	Ref engine.ModelRef
	// Title is the name that people read.
	Title string
	// SizeBytes is the pretend size of the model on the disk.
	SizeBytes int64
}

// DemoModels returns the demo models. The names and the sizes are invented.
func DemoModels() []DemoModel {
	const gib = 1 << 30
	return []DemoModel{
		{
			Title:     "Mirepoix 9B",
			SizeBytes: 21 * gib / 4,
			Ref: engine.ModelRef{
				ID: "demo-mirepoix-9b", Name: DefaultModel, Format: engine.FormatFake, ContextLength: 32768,
			},
		},
		{
			Title:     "Brioche 27B",
			SizeBytes: 33 * gib / 2,
			Ref: engine.ModelRef{
				ID: "demo-brioche-27b", Name: "brioche-27b", Format: engine.FormatFake, ContextLength: 131072,
			},
		},
		{
			Title:     "Garnish 2B Vision",
			SizeBytes: 7 * gib / 4,
			Ref: engine.ModelRef{
				ID: "demo-garnish-2b-vision", Name: "garnish-2b-vision", Format: engine.FormatFake,
				ContextLength: 16384, Vision: true,
			},
		},
	}
}
