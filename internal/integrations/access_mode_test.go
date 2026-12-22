package integrations

import (
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"strings"
	"testing"
)

// TestCommonMode checks the rights that two records give together. Equal known
// groups keep the group. Other groups keep a mode only when the group makes no
// difference, that is when its bits equal the bits for others.
func TestCommonMode(t *testing.T) {
	rec := func(mode fs.FileMode, gid uint32) modeRecord {
		return modeRecord{mode: mode, gid: gid, hasGroup: true}
	}
	cases := []struct {
		name string
		a, b modeRecord
		want modeRecord
		ok   bool
	}{
		{"0644 and 0640 with the same group", rec(0o644, 100), rec(0o640, 100), rec(0o640, 100), true},
		{"0600 and 0644 with the same group", rec(0o600, 100), rec(0o644, 100), rec(0o600, 100), true},
		{"0640 and 0640 with other groups", rec(0o640, 100), rec(0o640, 200), modeRecord{}, false},
		{"0644 and 0644 with other groups", rec(0o644, 100), rec(0o644, 200), rec(0o644, 200), true},
		{"0644 and a record without a group", rec(0o644, 100), modeRecord{mode: 0o644}, modeRecord{mode: 0o644}, true},
		{"0640 and a record without a group", rec(0o640, 100), modeRecord{mode: 0o640}, modeRecord{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := commonMode(c.a, c.b)
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v", ok, c.ok)
			}
			if ok && got != c.want {
				t.Errorf("commonMode gave mode %o, want %o", got.mode, c.want.mode)
			}
		})
	}
}

// TestModeRecordText checks the form of a record of a mode and a group. A
// record with a group round-trips, and so does one without. Every other text
// is errUnknownRecord.
func TestModeRecordText(t *testing.T) {
	round := []modeRecord{
		{mode: 0o640, gid: 100, hasGroup: true},
		{mode: 0o600, gid: 0, hasGroup: true},
		{mode: 0o644, gid: 4294967295, hasGroup: true},
		{mode: 0o640},
	}
	for _, want := range round {
		got, err := parseModeRecord(want.text())
		if err != nil {
			t.Errorf("parse of a written record: %v", err)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("round trip gave %+v, want %+v", got, want)
		}
	}
	if got := (modeRecord{mode: 0o640, gid: 100, hasGroup: true}).text(); got != "mode:0640 gid:100" {
		t.Errorf("text = %q, want %q", got, "mode:0640 gid:100")
	}
	if got := (modeRecord{mode: 0o640}).text(); got != "mode:0640" {
		t.Errorf("text without a group = %q, want %q", got, "mode:0640")
	}

	refused := []string{
		"", "sddl:x", "mode:", "mode:9", "mode:7777", "mode:0640 gid:", "gid:-1",
		"mode:0640 gid:-1", "mode:0640 gid:x", "mode:0640 gid:100 x", "mode:0640 x",
		"mode:0640 gid:4294967296", "mode:0640 ", "mode:0640 gid:100 ",
	}
	for _, text := range refused {
		if _, err := parseModeRecord(text); !errors.Is(err, errUnknownRecord) {
			t.Errorf("parse of a refused record gave %v, want errUnknownRecord", err)
		}
	}
}

// fakeMode is a modeFile in memory. It records each call in calls, with the
// group that the file had at the time of each change.
type fakeMode struct {
	mode fs.FileMode
	gid  uint32

	acl    bool
	aclErr error

	// canChown says whether chown sets the group. Otherwise it fails.
	canChown bool
	// noChmod makes chmod have no effect.
	noChmod bool
	// chmodGives, when not zero, is the mode that chmod sets for a mode
	// other than 0600.
	chmodGives fs.FileMode

	calls []string
}

func (m *fakeMode) stat() (fs.FileMode, uint32, error) {
	m.calls = append(m.calls, "stat")
	return m.mode, m.gid, nil
}

func (m *fakeMode) hasAccessList() (bool, error) {
	m.calls = append(m.calls, "acl")
	return m.acl, m.aclErr
}

func (m *fakeMode) chown(gid uint32) error {
	m.calls = append(m.calls, fmt.Sprintf("chown %d", gid))
	if !m.canChown {
		return errors.New("the group cannot be set")
	}
	m.gid = gid
	return nil
}

func (m *fakeMode) chmod(mode fs.FileMode) error {
	m.calls = append(m.calls, fmt.Sprintf("chmod %o gid %d", mode, m.gid))
	switch {
	case m.noChmod:
	case mode != 0o600 && m.chmodGives != 0:
		m.mode = m.chmodGives
	default:
		m.mode = mode
	}
	return nil
}

// TestApplyMode checks the rights that applyMode leaves on a file. A wider
// mode is set only after the group is right, and the rights are read back.
// Every failure leaves the file owner only, or errRightsNotKnown when that
// cannot be proven.
func TestApplyMode(t *testing.T) {
	errOther := errors.New("the access list cannot be read")
	cases := []struct {
		name    string
		file    fakeMode
		want    modeRecord
		mode    fs.FileMode
		wantErr error
		// wantChmodWithGid is the group that every chmod to a wider mode
		// must have had. Zero means the case has no such check.
		wantChmodWithGid uint32
	}{
		{name: "same group", file: fakeMode{mode: 0o600, gid: 100},
			want: modeRecord{mode: 0o640, gid: 100, hasGroup: true}, mode: 0o640, wantChmodWithGid: 100},
		{name: "other group, chown works", file: fakeMode{mode: 0o600, gid: 50, canChown: true},
			want: modeRecord{mode: 0o640, gid: 100, hasGroup: true}, mode: 0o640, wantChmodWithGid: 100},
		{name: "chown refused with 0640", file: fakeMode{mode: 0o600, gid: 50},
			want: modeRecord{mode: 0o640, gid: 100, hasGroup: true}, mode: 0o600, wantErr: errGroupNotKept},
		{name: "chown refused with 0644", file: fakeMode{mode: 0o600, gid: 50},
			want: modeRecord{mode: 0o644, gid: 100, hasGroup: true}, mode: 0o644},
		{name: "chown refused with 0604", file: fakeMode{mode: 0o600, gid: 50},
			want: modeRecord{mode: 0o604, gid: 100, hasGroup: true}, mode: 0o600, wantErr: errGroupNotKept},
		{name: "no group in the record with 0640", file: fakeMode{mode: 0o600, gid: 50},
			want: modeRecord{mode: 0o640}, mode: 0o600, wantErr: errGroupNotKept},
		{name: "no group in the record with 0644", file: fakeMode{mode: 0o600, gid: 50},
			want: modeRecord{mode: 0o644}, mode: 0o644},
		{name: "access list on the file", file: fakeMode{mode: 0o644, gid: 100, acl: true},
			want: modeRecord{mode: 0o640, gid: 100, hasGroup: true}, mode: 0o600, wantErr: errHasAccessList},
		{name: "access list cannot be read", file: fakeMode{mode: 0o644, gid: 100, aclErr: errOther},
			want: modeRecord{mode: 0o640, gid: 100, hasGroup: true}, mode: 0o600, wantErr: errOther},
		{name: "chmod without effect", file: fakeMode{mode: 0o644, gid: 100, noChmod: true},
			want: modeRecord{mode: 0o640, gid: 100, hasGroup: true}, mode: 0o644, wantErr: errRightsNotKnown, wantChmodWithGid: 100},
		{name: "mode differs after the change", file: fakeMode{mode: 0o600, gid: 100, chmodGives: 0o660},
			want: modeRecord{mode: 0o640, gid: 100, hasGroup: true}, mode: 0o600, wantErr: errModeDiffers, wantChmodWithGid: 100},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := c.file
			err := applyMode(&f, c.want)
			if c.wantErr == nil && err != nil {
				t.Fatalf("applyMode gave %v, want no error", err)
			}
			if c.wantErr != nil && !errors.Is(err, c.wantErr) {
				t.Fatalf("applyMode gave %v, want %v", err, c.wantErr)
			}
			if f.mode != c.mode {
				t.Errorf("mode after applyMode = %o, want %o", f.mode, c.mode)
			}
			if c.wantChmodWithGid != 0 {
				checkWideChmods(t, f.calls, c.wantChmodWithGid)
			}
			// A refusal before the group is right must not set a wider mode.
			if errors.Is(c.wantErr, errGroupNotKept) || errors.Is(c.wantErr, errHasAccessList) || errors.Is(c.wantErr, errOther) {
				checkNoWideChmod(t, f.calls)
			}
		})
	}
}

// checkNoWideChmod checks that no chmod in calls sets a mode other than 0600.
func checkNoWideChmod(t *testing.T, calls []string) {
	t.Helper()
	for _, call := range calls {
		if !strings.HasPrefix(call, "chmod") {
			continue
		}
		var mode uint32
		var got uint32
		if _, err := fmt.Sscanf(call, "chmod %o gid %d", &mode, &got); err != nil {
			t.Fatalf("unreadable call %q", call)
		}
		if mode != 0o600 {
			t.Errorf("a wider mode was set in a refused case: %q", call)
		}
	}
}

// checkWideChmods checks that each chmod to a mode wider than 0600 happened
// when the file had the group gid. The fake records that group in each call.
func checkWideChmods(t *testing.T, calls []string, gid uint32) {
	t.Helper()
	for _, call := range calls {
		if !strings.HasPrefix(call, "chmod") {
			continue
		}
		var mode, got uint32
		if _, err := fmt.Sscanf(call, "chmod %o gid %d", &mode, &got); err != nil {
			t.Fatalf("unreadable call %q", call)
		}
		if mode != 0o600 && got != gid {
			t.Errorf("a wider mode was set before the group was right: %q", call)
		}
	}
}
