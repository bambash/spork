package doctor

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"github.com/bambash/spork/internal/api/apitypes"
)

// tokenBytes is the number of random bytes in a preview token.
const tokenBytes = 32

// fix returns a fix that Doctor offers. A retired fix is an *Error with the
// code fix_refused, and an unknown ID one with the code fix_not_found.
func (d *Doctor) fix(id string) (*Fix, error) {
	if f, ok := d.fixes[id]; ok {
		return f, nil
	}
	if d.retiredFix(id) != nil {
		return nil, &Error{Code: apitypes.CodeFixRefused, Message: fmt.Sprintf(
			"Spork no longer offers the fix %s, so it does not preview or apply it. If the report shows it as applied, run 'spork doctor --undo %s' to put back the value from before the fix.", id, id)}
	}
	return nil, &Error{Code: apitypes.CodeFixNotFound, Message: fmt.Sprintf("Spork has no fix with the ID %q.", id)}
}

// undoable returns a fix that Undo can put back: a fix that Doctor offers,
// or a retired fix.
func (d *Doctor) undoable(id string) (*Fix, error) {
	if f := d.retiredFix(id); f != nil {
		return f, nil
	}
	return d.fix(id)
}

// Preview reads the value that a fix would change, and returns it with the
// value that the fix sets and a token. Apply needs the token. A new preview
// of the same fix replaces the token of the one before. Preview changes
// nothing.
func (d *Doctor) Preview(ctx context.Context, id string) (apitypes.DoctorFixPreview, error) {
	f, err := d.fix(id)
	if err != nil {
		return apitypes.DoctorFixPreview{}, err
	}
	target, err := f.target(ctx)
	if err != nil {
		return apitypes.DoctorFixPreview{}, fmt.Errorf("find what the fix %s changes: %w", id, err)
	}
	current, err := f.Read(ctx, target)
	if err != nil {
		return apitypes.DoctorFixPreview{}, fmt.Errorf("read the value of the fix %s: %w", id, err)
	}
	raw := make([]byte, tokenBytes)
	if _, err := io.ReadFull(d.random, raw); err != nil {
		return apitypes.DoctorFixPreview{}, fmt.Errorf("make the token of a fix preview: %w", err)
	}
	token := hex.EncodeToString(raw)
	expires := d.now().Add(PreviewLifetime)
	applied := d.appliedFixes()[id]
	d.mu.Lock()
	d.previews[id] = preview{token: token, expires: expires, target: target, current: current}
	d.mu.Unlock()
	wire := f.wire(applied)
	if f.ChangeFor != nil {
		wire.Change = f.ChangeFor(target)
	}
	return apitypes.DoctorFixPreview{
		Fix: wire, Current: current, Proposed: f.Proposed, Token: token, ExpiresAt: expires.UTC(),
	}, nil
}

// Apply applies a fix. The token must be the token of the last preview of
// the fix, and not older than PreviewLifetime; it works once. When the value
// is already the one that the fix sets, Apply writes nothing and changes no
// journal entry. Otherwise it records the target and the value before the
// change in the undo journal, then changes it. When the change fails, the
// journal is put back.
func (d *Doctor) Apply(ctx context.Context, id, token string) (apitypes.DoctorFixResult, error) {
	f, err := d.fix(id)
	if err != nil {
		return apitypes.DoctorFixResult{}, err
	}
	pv, err := d.takeToken(id, token)
	if err != nil {
		return apitypes.DoctorFixResult{}, err
	}
	d.fixMu.Lock()
	defer d.fixMu.Unlock()
	target, err := f.target(ctx)
	if err != nil {
		return apitypes.DoctorFixResult{}, fmt.Errorf("find what the fix %s changes: %w", id, err)
	}
	previous, err := f.Read(ctx, target)
	if err != nil {
		return apitypes.DoctorFixResult{}, fmt.Errorf("read the value of the fix %s: %w", id, err)
	}
	// The preview showed one target and one value. When either changed, the
	// apply would write into a state that the user has not seen.
	if target != pv.target || previous != pv.current {
		return apitypes.DoctorFixResult{}, &Error{Code: apitypes.CodeFixRefused, Message: fmt.Sprintf(
			"The setting of the fix %s changed since the preview, so Spork wrote nothing. Preview the fix again, then apply it with the new token.", id)}
	}
	old, had, err := d.journal.find(id)
	if err != nil {
		return apitypes.DoctorFixResult{}, fmt.Errorf("read the undo journal for the fix %s: %w", id, err)
	}
	if had && old.Target != target {
		return apitypes.DoctorFixResult{}, &Error{Code: apitypes.CodeFixRefused, Message: fmt.Sprintf(
			"Spork applied the fix %s before to another target, such as another power plan. Undo it first, then apply it again.", id)}
	}
	// A marked entry holds the only record of the old rights. An apply must
	// not replace it, so the undo runs first.
	if had && old.NotRestored {
		return apitypes.DoctorFixResult{}, &Error{Code: apitypes.CodeFixRefused, Message: fmt.Sprintf(
			"The undo of the fix %s did not finish, so Spork keeps its undo record and applies nothing. Run spork doctor --undo %s first, then apply the fix again.", id, id)}
	}
	if previous == f.Proposed {
		return apitypes.DoctorFixResult{Fix: f.wire(had), Previous: previous, Value: f.Proposed}, nil
	}
	entry := journalEntry{Fix: id, Target: target, Previous: previous, Value: f.Proposed, AppliedAt: d.now().UTC()}
	if f.Record != nil {
		// The record holds the rights as they are now. The words of the
		// preview are not enough to put them back exactly.
		record, err := f.Record(ctx, target)
		if err != nil {
			return apitypes.DoctorFixResult{}, fmt.Errorf("record the fix %s before the change: %w", id, err)
		}
		entry.Record = record
		err = d.journal.put(entry)
		if err != nil {
			return apitypes.DoctorFixResult{}, fmt.Errorf("record the fix %s in the undo journal: %w", id, err)
		}
	} else if err := d.journal.record(entry); err != nil {
		return apitypes.DoctorFixResult{}, fmt.Errorf("record the fix %s in the undo journal: %w", id, err)
	}
	if err := f.Apply(ctx, target); err != nil {
		var fixErr *Error
		if errors.As(err, &fixErr) && fixErr.keepUndo {
			// The old rights are not back, so the entry stays, marked: its
			// undo is the only way back.
			d.markNotRestored(id, entry)
			d.forgetLast()
			return apitypes.DoctorFixResult{}, fmt.Errorf("apply the fix %s: %w", id, err)
		}
		d.rollBack(id, old, had)
		return apitypes.DoctorFixResult{}, fmt.Errorf("apply the fix %s: %w", id, err)
	}
	if f.Record != nil {
		// The change is made. The entry is written again, so the journal
		// holds it after the change. When that fails, the old rights go back.
		if err := d.journal.put(entry); err != nil {
			if rerr := f.Restore(context.WithoutCancel(ctx), target, entry.Record); rerr != nil {
				// The change is made and the old rights are not back. The
				// first write of the entry is still in the journal, so the
				// entry is marked and its undo restores from the record.
				d.markNotRestored(id, entry)
				d.forgetLast()
				return apitypes.DoctorFixResult{}, &Error{Code: apitypes.CodeFixRefused, keepUndo: true, Message: fmt.Sprintf(
					"Spork applied the fix %s, but could not write the undo journal after the change, and could not put the old access rights back. Run spork doctor --undo %s to put them back.", id, id)}
			}
			werr := fmt.Errorf("record the fix %s in the undo journal: %w", id, err)
			d.rollBack(id, old, had)
			d.forgetLast()
			return apitypes.DoctorFixResult{}, werr
		}
	}
	d.forgetLast()
	return apitypes.DoctorFixResult{Fix: f.wire(true), Previous: previous, Value: f.Proposed}, nil
}

// markNotRestored writes the entry of a fix with the mark that its old rights
// are not known to be back. A failure to write is logged: the caller already
// has the error that it returns, and the entry stays as it was.
func (d *Doctor) markNotRestored(id string, entry journalEntry) {
	entry.NotRestored = true
	if err := d.journal.put(entry); err != nil {
		d.log.Warn("the doctor cannot mark the undo journal after a failed change", "fix", id, "error", err)
	}
}

// rollBack puts the journal entry of a fix back as it was before a call that
// failed. A fix that was applied before keeps its first entry, so its undo
// still works. A failure to write is logged, because the caller has its own
// error to return.
func (d *Doctor) rollBack(id string, old journalEntry, had bool) {
	var rerr error
	if had {
		rerr = d.journal.put(old)
	} else {
		rerr = d.journal.remove(id)
	}
	if rerr != nil {
		d.log.Warn("the doctor cannot restore the undo journal after a failed apply", "fix", id, "error", rerr)
	}
}

// takeToken checks the token of a fix and ends it. It returns the preview
// that the token belongs to.
func (d *Doctor) takeToken(id, token string) (preview, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.previews[id]
	if !ok || token == "" || subtle.ConstantTimeCompare([]byte(p.token), []byte(token)) != 1 {
		return preview{}, &Error{Code: apitypes.CodeFixTokenInvalid,
			Message: "The token does not belong to the last preview of this fix. Preview the fix again, then apply it with the new token."}
	}
	delete(d.previews, id)
	if !d.now().Before(p.expires) {
		return preview{}, &Error{Code: apitypes.CodeFixTokenInvalid,
			Message: fmt.Sprintf("The preview of this fix is older than %s. Preview the fix again.", PreviewLifetime)}
	}
	return p, nil
}

// Undo puts back the value that the journal recorded for a fix, on the
// recorded target, and removes the entry. A fix that is not in the journal
// is an *Error with the code fix_not_applied. When the value is no longer the
// one that the fix set, something else changed it: Undo changes nothing,
// drops the entry, and returns an *Error with the code fix_refused. Undo
// also puts back a retired fix.
func (d *Doctor) Undo(ctx context.Context, id string) (apitypes.DoctorFixResult, error) {
	f, err := d.undoable(id)
	if err != nil {
		return apitypes.DoctorFixResult{}, err
	}
	d.fixMu.Lock()
	defer d.fixMu.Unlock()
	entry, ok, err := d.journal.find(id)
	if err != nil {
		return apitypes.DoctorFixResult{}, err
	}
	if !ok {
		return apitypes.DoctorFixResult{}, &Error{Code: apitypes.CodeFixNotApplied,
			Message: fmt.Sprintf("The fix %s is not applied, so there is nothing to undo.", id)}
	}
	current, err := f.Read(ctx, entry.Target)
	if err != nil {
		return apitypes.DoctorFixResult{}, fmt.Errorf("read the value of the fix %s: %w", id, err)
	}
	// A marked entry was left by a change or a restore that did not finish, so
	// the value is not the one that the fix set. Its record is still the way
	// back, and the test of the value does not apply.
	if !entry.NotRestored && current != entry.Value {
		if err := d.journal.remove(id); err != nil {
			d.log.Warn("the doctor cannot remove a fix from the undo journal", "fix", id, "error", err)
		}
		d.forgetLast()
		return apitypes.DoctorFixResult{}, &Error{Code: apitypes.CodeFixRefused, Message: fmt.Sprintf(
			"The value is %s now, not %s as Spork set it, so something else changed it. Spork leaves it as it is and forgets the fix. The value before the fix was %s.",
			current, entry.Value, entry.Previous)}
	}
	restoreTo := entry.Previous
	if f.Record != nil {
		// A fix with a record puts back the record, not the words. A journal
		// entry without one cannot be undone: nothing is changed, and the
		// entry is dropped, as for a value that something else changed.
		if entry.Record == "" {
			if err := d.journal.remove(id); err != nil {
				d.log.Warn("the doctor cannot remove a fix from the undo journal", "fix", id, "error", err)
			}
			d.forgetLast()
			return apitypes.DoctorFixResult{}, &Error{Code: apitypes.CodeFixRefused, Message: "The undo journal does not hold the access rights from before the fix, so Spork cannot put them back. Spork changed nothing and forgets the fix."}
		}
		restoreTo = entry.Record
	}
	if err := f.Restore(ctx, entry.Target, restoreTo); err != nil {
		// The restore did not finish: the entry stays, marked, so the next
		// undo restores from the same record.
		d.markNotRestored(id, entry)
		d.forgetLast()
		return apitypes.DoctorFixResult{}, fmt.Errorf("undo the fix %s: %w", id, err)
	}
	if err := d.journal.remove(id); err != nil {
		return apitypes.DoctorFixResult{}, fmt.Errorf("remove the fix %s from the undo journal: %w", id, err)
	}
	d.forgetLast()
	return apitypes.DoctorFixResult{Fix: f.wire(false), Previous: entry.Value, Value: entry.Previous}, nil
}
