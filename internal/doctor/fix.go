package doctor

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"

	"spork/internal/api/apitypes"
)

// tokenBytes is the number of random bytes in a preview token.
const tokenBytes = 32

// fix returns the fix with an ID, or an *Error with the code fix_not_found.
func (d *Doctor) fix(id string) (*Fix, error) {
	f, ok := d.fixes[id]
	if !ok {
		return nil, &Error{Code: apitypes.CodeFixNotFound, Message: fmt.Sprintf("Spork has no fix with the ID %q.", id)}
	}
	return f, nil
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
	current, err := f.Read(ctx)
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
	d.previews[id] = preview{token: token, expires: expires}
	d.mu.Unlock()
	return apitypes.DoctorFixPreview{
		Fix: f.wire(applied), Current: current, Proposed: f.Proposed, Token: token, ExpiresAt: expires.UTC(),
	}, nil
}

// Apply applies a fix. The token must be the token of the last preview of
// the fix, and not older than PreviewLifetime; it works once. Apply records
// the value before the change in the undo journal, then changes it. When
// the change fails, the entry is removed again.
func (d *Doctor) Apply(ctx context.Context, id, token string) (apitypes.DoctorFixResult, error) {
	f, err := d.fix(id)
	if err != nil {
		return apitypes.DoctorFixResult{}, err
	}
	if err := d.takeToken(id, token); err != nil {
		return apitypes.DoctorFixResult{}, err
	}
	d.fixMu.Lock()
	defer d.fixMu.Unlock()
	previous, err := f.Read(ctx)
	if err != nil {
		return apitypes.DoctorFixResult{}, fmt.Errorf("read the value of the fix %s: %w", id, err)
	}
	old, had, err := d.journal.find(id)
	if err != nil {
		return apitypes.DoctorFixResult{}, fmt.Errorf("read the undo journal for the fix %s: %w", id, err)
	}
	entry := journalEntry{Fix: id, Previous: previous, Value: f.Proposed, AppliedAt: d.now().UTC()}
	if err := d.journal.record(entry); err != nil {
		return apitypes.DoctorFixResult{}, fmt.Errorf("record the fix %s in the undo journal: %w", id, err)
	}
	if err := f.Apply(ctx); err != nil {
		// Put the journal back as it was before this call. A fix that was
		// applied before keeps its first entry, so its undo still works.
		var rerr error
		if had {
			rerr = d.journal.put(old)
		} else {
			rerr = d.journal.remove(id)
		}
		if rerr != nil {
			d.log.Warn("the doctor cannot restore the undo journal after a failed apply", "fix", id, "error", rerr)
		}
		return apitypes.DoctorFixResult{}, fmt.Errorf("apply the fix %s: %w", id, err)
	}
	d.forgetLast()
	return apitypes.DoctorFixResult{Fix: f.wire(true), Previous: previous, Value: f.Proposed}, nil
}

// takeToken checks the token of a fix and ends it.
func (d *Doctor) takeToken(id, token string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.previews[id]
	if !ok || token == "" || subtle.ConstantTimeCompare([]byte(p.token), []byte(token)) != 1 {
		return &Error{Code: apitypes.CodeFixTokenInvalid,
			Message: "The token does not belong to the last preview of this fix. Preview the fix again, then apply it with the new token."}
	}
	delete(d.previews, id)
	if !d.now().Before(p.expires) {
		return &Error{Code: apitypes.CodeFixTokenInvalid,
			Message: fmt.Sprintf("The preview of this fix is older than %s. Preview the fix again.", PreviewLifetime)}
	}
	return nil
}

// Undo puts back the value that the journal recorded for a fix, and removes
// the entry. A fix that is not in the journal is an *Error with the code
// fix_not_applied.
func (d *Doctor) Undo(ctx context.Context, id string) (apitypes.DoctorFixResult, error) {
	f, err := d.fix(id)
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
	if err := f.Restore(ctx, entry.Previous); err != nil {
		return apitypes.DoctorFixResult{}, fmt.Errorf("undo the fix %s: %w", id, err)
	}
	if err := d.journal.remove(id); err != nil {
		return apitypes.DoctorFixResult{}, fmt.Errorf("remove the fix %s from the undo journal: %w", id, err)
	}
	d.forgetLast()
	return apitypes.DoctorFixResult{Fix: f.wire(false), Previous: entry.Value, Value: entry.Previous}, nil
}
