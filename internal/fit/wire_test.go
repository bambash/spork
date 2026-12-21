package fit

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestWireKeepsTheTrail checks that the wire form of every recorded verdict
// holds the same codes, sums, parts, reasons and contexts as the verdict.
func TestWireKeepsTheTrail(t *testing.T) {
	c := testCoefficients()
	for _, row := range recordedRows() {
		t.Run(row.name, func(t *testing.T) {
			v := evalChecked(t, row.in, c)
			ctx := LargestContext(row.in, c)
			w := v.Wire(ctx)

			if string(w.Label) != string(v.Label) {
				t.Errorf("label %q, want %q", w.Label, v.Label)
			}
			if v.Binding == "" {
				if w.Binding != nil {
					t.Errorf("binding %q, want null", *w.Binding)
				}
			} else if w.Binding == nil || string(*w.Binding) != string(v.Binding) {
				t.Errorf("binding %v, want %q", w.Binding, v.Binding)
			}
			if w.StreamedBytes != v.StreamedBytes {
				t.Errorf("streamed %d, want %d", w.StreamedBytes, v.StreamedBytes)
			}
			if string(w.EnginePlan) != string(v.Plan) {
				t.Errorf("plan %q, want %q", w.EnginePlan, v.Plan)
			}
			checkWireReasons(t, w.Reasons, v.Reasons)
			if len(w.Limits) != len(v.Limits) {
				t.Fatalf("%d limits, want %d", len(w.Limits), len(v.Limits))
			}
			for i, l := range v.Limits {
				checkWireLimit(t, w.Limits[i], l)
			}
			checkWireContexts(t, w.LargestContext, ctx)
		})
	}
}

// checkWireReasons compares the reasons in order.
func checkWireReasons(t *testing.T, got []apitypes.FitReason, want []Reason) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("reasons %v, want %v", got, want)
	}
	for i := range want {
		if string(got[i]) != string(want[i]) {
			t.Errorf("reason %d is %q, want %q", i, got[i], want[i])
		}
	}
}

// checkWireLimit compares one limit with its wire form. The capacity, the
// threshold and the margin are null exactly when the capacity is not known.
func checkWireLimit(t *testing.T, got apitypes.FitLimit, want Limit) {
	t.Helper()
	if string(got.Code) != string(want.Code) || string(got.Status) != string(want.Status) {
		t.Errorf("limit %s %s, want %s %s", got.Code, got.Status, want.Code, want.Status)
	}
	if got.SumBytes != want.SumBytes {
		t.Errorf("%s sum %d, want %d", want.Code, got.SumBytes, want.SumBytes)
	}
	if got.PageFileBelowShare != want.PageFileBelowShare {
		t.Errorf("%s page file flag %v, want %v", want.Code, got.PageFileBelowShare, want.PageFileBelowShare)
	}
	if !want.CapacityKnown {
		if got.CapacityBytes != nil || got.TightAboveBytes != nil || got.MarginBytes != nil {
			t.Errorf("%s has a capacity, a threshold or a margin, want null", want.Code)
		}
	} else {
		if got.CapacityBytes == nil || *got.CapacityBytes != want.CapacityBytes {
			t.Errorf("%s capacity %v, want %d", want.Code, got.CapacityBytes, want.CapacityBytes)
		}
		if got.TightAboveBytes == nil || *got.TightAboveBytes != want.TightAboveBytes {
			t.Errorf("%s threshold %v, want %d", want.Code, got.TightAboveBytes, want.TightAboveBytes)
		}
		if got.MarginBytes == nil || *got.MarginBytes != want.CapacityBytes-want.SumBytes {
			t.Errorf("%s margin %v, want %d", want.Code, got.MarginBytes, want.CapacityBytes-want.SumBytes)
		}
	}
	if want.CapacitySource == "" {
		if got.CapacitySource != nil {
			t.Errorf("%s capacity source %q, want null", want.Code, *got.CapacitySource)
		}
	} else if got.CapacitySource == nil || string(*got.CapacitySource) != string(want.CapacitySource) {
		t.Errorf("%s capacity source %v, want %q", want.Code, got.CapacitySource, want.CapacitySource)
	}
	if len(got.Terms) != len(want.Terms) {
		t.Fatalf("%s has %d terms, want %d", want.Code, len(got.Terms), len(want.Terms))
	}
	for i, term := range want.Terms {
		gt := got.Terms[i]
		if string(gt.Code) != string(term.Code) || string(gt.Source) != string(term.Source) {
			t.Errorf("%s term %d is %s from %s, want %s from %s", want.Code, i, gt.Code, gt.Source, term.Code, term.Source)
		}
		if gt.Refuses != term.Refuses || gt.FieldNote != term.Note {
			t.Errorf("%s term %s refuses %v note %q, want %v %q", want.Code, term.Code, gt.Refuses, gt.FieldNote, term.Refuses, term.Note)
		}
		if !term.Known {
			if gt.Bytes != nil {
				t.Errorf("unknown term %s has %d bytes, want null", term.Code, *gt.Bytes)
			}
		} else if gt.Bytes == nil || *gt.Bytes != term.Bytes {
			t.Errorf("term %s has bytes %v, want %d", term.Code, gt.Bytes, term.Bytes)
		}
	}
}

// checkWireContexts compares each context with its wire form. Only an answer
// has tokens, and a context without an answer has null tokens.
func checkWireContexts(t *testing.T, got []apitypes.FitContext, want []ContextFit) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d contexts, want %d", len(got), len(want))
	}
	for i, c := range want {
		g := got[i]
		if g.KType != c.KType || g.VType != c.VType {
			t.Errorf("context %d types %s/%s, want %s/%s", i, g.KType, g.VType, c.KType, c.VType)
		}
		if c.Reason == "" {
			if g.Tokens == nil || *g.Tokens != c.Tokens || g.Reason != nil {
				t.Errorf("context %s/%s tokens %v reason %v, want %d and no reason", c.KType, c.VType, g.Tokens, g.Reason, c.Tokens)
			}
		} else if g.Tokens != nil || g.Reason == nil || string(*g.Reason) != string(c.Reason) {
			t.Errorf("context %s/%s tokens %v reason %v, want null and %q", c.KType, c.VType, g.Tokens, g.Reason, c.Reason)
		}
		if (g.Label == nil) != (c.Label == "") || (g.Label != nil && string(*g.Label) != string(c.Label)) {
			t.Errorf("context %s/%s label %v, want %q", c.KType, c.VType, g.Label, c.Label)
		}
		if (g.BoundBy == nil) != (c.BoundBy == "") || (g.BoundBy != nil && string(*g.BoundBy) != string(c.BoundBy)) {
			t.Errorf("context %s/%s bound by %v, want %q", c.KType, c.VType, g.BoundBy, c.BoundBy)
		}
	}
}

// TestWireListsAreNeverNull checks that a verdict with nothing in it still
// gives empty lists, and that an unknown binding is null.
func TestWireListsAreNeverNull(t *testing.T) {
	cases := map[string]struct {
		v   Verdict
		ctx []ContextFit
	}{
		"a zero verdict and no contexts": {Verdict{}, nil},
		"a limit with no terms":          {Verdict{Limits: []Limit{{Code: LimitDisk, Status: StatusUnknown}}}, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			raw, err := json.Marshal(tc.v.Wire(tc.ctx))
			if err != nil {
				t.Fatalf("marshal the wire form: %v", err)
			}
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatalf("read the wire form back: %v", err)
			}
			for _, key := range []string{"limits", "reasons", "largest_context"} {
				if _, ok := doc[key].([]any); !ok {
					t.Errorf("%s is %v, want a list", key, doc[key])
				}
			}
			if doc["binding"] != nil {
				t.Errorf("binding is %v, want null", doc["binding"])
			}
			if limits, _ := doc["limits"].([]any); len(limits) > 0 {
				limit := limits[0].(map[string]any)
				if _, ok := limit["terms"].([]any); !ok {
					t.Errorf("terms is %v, want a list", limit["terms"])
				}
			}
		})
	}
}

// TestWireNoAnswerIsNotZeroTokens checks that a context without an answer
// reaches the wire as its own form, and that an answer keeps its tokens.
func TestWireNoAnswerIsNotZeroTokens(t *testing.T) {
	ctx := []ContextFit{
		{KType: "int8", VType: "int8", Tokens: 0, Reason: ReasonNoContextFits, BoundBy: LimitDisk},
		{KType: "fp16", VType: "fp16", Tokens: 1024, Label: LabelFits, BoundBy: LimitModelContext},
	}
	w := Verdict{}.Wire(ctx)
	raw, err := json.Marshal(w.LargestContext)
	if err != nil {
		t.Fatalf("marshal the contexts: %v", err)
	}
	want := `[{"k_type":"int8","v_type":"int8","tokens":null,"label":null,"reason":"no_context_fits","bound_by":"disk"},` +
		`{"k_type":"fp16","v_type":"fp16","tokens":1024,"label":"fits","reason":null,"bound_by":"model_context"}]`
	if string(raw) != want {
		t.Errorf("contexts JSON is\n%s\nwant\n%s", raw, want)
	}
}

// constGroups returns the string values of the constants of the Go files at
// the paths, grouped by the name of the type that each constant has. A
// duplicate value in one group is an error.
func constGroups(t *testing.T, paths []string) map[string][]string {
	t.Helper()
	groups := map[string][]string{}
	fset := token.NewFileSet()
	for _, path := range paths {
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				value := spec.(*ast.ValueSpec)
				typ, ok := value.Type.(*ast.Ident)
				if !ok {
					continue
				}
				for _, v := range value.Values {
					lit, ok := v.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					code, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatalf("read %s: %v", lit.Value, err)
					}
					groups[typ.Name] = append(groups[typ.Name], code)
				}
			}
		}
	}
	return groups
}

// TestWireCodeSetsAreEqual checks that the code strings of the fit model and
// the code strings of the wire type are one set: each code of one side is on
// the other side, and neither side has a code twice.
func TestWireCodeSetsAreEqual(t *testing.T) {
	fitFiles, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("list the fit package: %v", err)
	}
	var sources []string
	for _, name := range fitFiles {
		if !strings.HasSuffix(name, "_test.go") {
			sources = append(sources, name)
		}
	}
	fitSide := constGroups(t, sources)
	wireSide := constGroups(t, []string{filepath.Join("..", "api", "apitypes", "fit.go")})

	pairs := map[string]string{
		"Label":     "FitLabel",
		"Status":    "FitStatus",
		"LimitCode": "FitLimitCode",
		"Source":    "FitSource",
		"TermCode":  "FitTermCode",
		"Reason":    "FitReason",
		"PlanUse":   "FitPlanUse",
	}
	for fitType, wireType := range pairs {
		want := set(t, fitType, fitSide[fitType])
		got := set(t, wireType, wireSide[wireType])
		if len(want) == 0 {
			t.Errorf("the fit model has no codes of type %s", fitType)
		}
		for code := range want {
			if !got[code] {
				t.Errorf("code %q of fit.%s is missing from apitypes.%s", code, fitType, wireType)
			}
		}
		for code := range got {
			if !want[code] {
				t.Errorf("code %q of apitypes.%s is missing from fit.%s", code, wireType, fitType)
			}
		}
	}

	// The reason of an unmodeled setting must be on both sides, by its string.
	for side, codes := range map[string][]string{"fit.Reason": fitSide["Reason"], "apitypes.FitReason": wireSide["FitReason"]} {
		if !slices.Contains(codes, "setting_not_modeled") {
			t.Errorf("%s lacks setting_not_modeled", side)
		}
	}
}

// set returns the codes of a group as a set. It fails on a duplicate.
func set(t *testing.T, name string, codes []string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, code := range codes {
		if out[code] {
			t.Errorf("%s has the code %q twice", name, code)
		}
		out[code] = true
	}
	return out
}
