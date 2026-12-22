package doctor

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// fakeHomePrivacy stands in for config.HomePrivacy. The home folder is open to
// change, unless refusal is set.
type fakeHomePrivacy struct {
	folder  string
	refusal error
	private bool
	makes   int
}

func (f *fakeHomePrivacy) Folder() string { return f.folder }
func (f *fakeHomePrivacy) Admits() string { return "your account, SYSTEM, and Administrators" }
func (f *fakeHomePrivacy) Refusal() error { return f.refusal }
func (f *fakeHomePrivacy) Check(context.Context) error {
	return f.refusal
}
func (f *fakeHomePrivacy) State(string) (config.HomeState, error) {
	if f.private {
		return config.HomeState{Private: true}, nil
	}
	return config.HomeState{Open: config.Openness{Change: true, Reason: config.Reason{Holder: config.HolderOther, Right: config.RightChange}}}, nil
}
func (f *fakeHomePrivacy) Record(string) (string, error) { return "sddl:D:", nil }
func (f *fakeHomePrivacy) MakePrivate(context.Context, string) error {
	f.makes++
	f.private = true
	return nil
}
func (f *fakeHomePrivacy) Restore(string, string) error { return nil }

// openHomeAccess is the result of the rule for an open home folder.
func openHomeAccess(open config.Openness) config.HomeAccess {
	return config.HomeAccess{Folders: []config.FolderAccess{
		{Role: config.RoleHome, Open: open},
		{Role: config.RoleEngines, Open: config.Openness{}},
		{Role: config.RoleTools, Open: config.Openness{}},
	}}
}

func runHomeAccess(t *testing.T, access config.HomeAccess, privacy homePrivacy) Result {
	t.Helper()
	read := func(config.Layout) (config.HomeAccess, error) { return access, nil }
	return homeAccess(config.Layout{Home: t.TempDir()}, read, privacy).Run(context.Background())
}

func TestHomePrivateFixOffer(t *testing.T) {
	changes := config.Openness{Change: true, Reason: config.Reason{Holder: config.HolderOther, Right: config.RightChange}}
	reads := config.Openness{Read: true, Reason: config.Reason{Holder: config.HolderOther, Right: config.RightRead}}
	t.Run("open to change", func(t *testing.T) {
		r := runHomeAccess(t, openHomeAccess(changes), &fakeHomePrivacy{})
		if !r.OfferFix || !strings.Contains(r.Explanation, homeFixSentence) {
			t.Errorf("result = %+v, want the fix offered", r)
		}
	})
	t.Run("open to read", func(t *testing.T) {
		r := runHomeAccess(t, openHomeAccess(reads), &fakeHomePrivacy{})
		if !r.OfferFix {
			t.Errorf("result = %+v, want the fix offered", r)
		}
	})
	t.Run("refused", func(t *testing.T) {
		r := runHomeAccess(t, openHomeAccess(changes), &fakeHomePrivacy{refusal: errors.New("The home directory is a link.")})
		if r.OfferFix {
			t.Error("the fix is offered for a refused home")
		}
		found := false
		for _, e := range r.Evidence {
			if e.Label == "fix home-private" && strings.HasPrefix(e.Value, "not offered: ") {
				found = true
			}
		}
		if !found {
			t.Errorf("evidence = %+v, want the reason the fix is not offered", r.Evidence)
		}
	})
	t.Run("only engines is open", func(t *testing.T) {
		access := openHomeAccess(config.Openness{})
		access.Folders[1].Open = changes
		r := runHomeAccess(t, access, &fakeHomePrivacy{})
		if r.OfferFix {
			t.Error("the fix is offered when only the engines folder is open")
		}
	})
}

func TestHomePrivateFixPreviewNamesTheFolder(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "home")
	priv := &fakeHomePrivacy{folder: folder}
	check := homeAccess(config.Layout{Home: folder}, func(config.Layout) (config.HomeAccess, error) {
		return openHomeAccess(config.Openness{Change: true, Reason: config.Reason{Holder: config.HolderOther, Right: config.RightChange}}), nil
	}, priv)
	d, err := NewWith(Deps{Layout: config.Layout{Home: folder}}, check)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := d.Preview(context.Background(), fixHomePrivate)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview.Fix.Change, folder) {
		t.Errorf("the preview does not name the folder: %q", preview.Fix.Change)
	}
	report, err := d.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range report.Groups {
		for _, f := range g.Findings {
			if strings.Contains(f.Explanation, folder) || strings.Contains(f.Summary, folder) {
				t.Errorf("the report holds the folder: %+v", f)
			}
		}
	}
}

func TestHomePrivateFixRefusalIsCoded(t *testing.T) {
	folder := t.TempDir()
	priv := &fakeHomePrivacy{folder: folder, refusal: config.Problem{Code: config.CodeHomeNotChangeable, Message: "The home directory holds 2 files or folders that Spork does not know."}}
	f := homePrivateFix(priv)
	_, err := f.Target(context.Background())
	var fixErr *Error
	if !errors.As(err, &fixErr) || fixErr.Code != apitypes.CodeFixRefused {
		t.Errorf("Target error = %#v, want fix_refused", err)
	}
	if priv.makes != 0 {
		t.Error("the change ran for a refused home")
	}
}
