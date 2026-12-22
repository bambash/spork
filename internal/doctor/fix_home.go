package doctor

import (
	"context"
	"errors"
	"fmt"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// fixHomePrivate is the ID of the fix that makes the home folder private.
const fixHomePrivate = "home-private"

// homePrivacy is what the fix asks of config. *config.HomePrivacy has these
// methods; tests pass a fake.
type homePrivacy interface {
	Folder() string
	Admits() string
	Refusal() error
	Check(ctx context.Context) error
	State(folder string) (config.HomeState, error)
	Record(folder string) (string, error)
	MakePrivate(ctx context.Context, folder string) error
	Restore(folder, record string) error
}

// homePrivateChange is the change text of the fix. The preview shows it with
// the folder named.
const homePrivateChange = ": only %s can open it. Files inside that take their access rights from the home directory follow it. Spork changes no other folder. Spork cannot tell whether another account changed a file before, so install the engines again if you do not trust the other accounts."

// homePrivateFix returns the fix that makes the home folder private. Its undo
// puts back the rights that the journal records.
func homePrivateFix(p homePrivacy) *Fix {
	proposed := "private: only " + p.Admits()
	change := fmt.Sprintf("Makes the Spork home directory private"+homePrivateChange, p.Admits())
	return &Fix{
		ID:       fixHomePrivate,
		Change:   change,
		Proposed: proposed,
		ChangeFor: func(target string) string {
			return fmt.Sprintf("Makes the folder %s private"+homePrivateChange, target, p.Admits())
		},
		Target: func(ctx context.Context) (string, error) {
			if err := p.Check(ctx); err != nil {
				return "", homeFixError(err)
			}
			return p.Folder(), nil
		},
		Read: func(ctx context.Context, target string) (string, error) {
			state, err := p.State(target)
			if err != nil {
				return "", homeFixError(err)
			}
			return homeStateWords(state, proposed), nil
		},
		Apply: func(ctx context.Context, target string) error {
			return homeFixError(p.MakePrivate(ctx, target))
		},
		Restore: func(ctx context.Context, target, record string) error {
			return homeFixError(p.Restore(target, record))
		},
		Record: func(ctx context.Context, target string) (string, error) {
			record, err := p.Record(target)
			if err != nil {
				return "", homeFixError(err)
			}
			return record, nil
		},
	}
}

// homeStateWords says the state of the home folder in words for the preview
// and the journal.
func homeStateWords(s config.HomeState, private string) string {
	switch {
	case s.Private:
		return private
	case s.Open.Change || s.Open.Read:
		return "open: " + openWords(s.Open.Reason)
	}
	return "not open to other accounts"
}

// homeFixError turns a Problem of config into the error of a fix: the code
// fix_refused and the message of the Problem. A fix whose old rights are not
// back keeps its journal entry. Any other error passes unchanged.
func homeFixError(err error) error {
	if err == nil {
		return nil
	}
	var problem config.Problem
	if !errors.As(err, &problem) {
		return err
	}
	return &Error{Code: apitypes.CodeFixRefused, Message: problem.Message, keepUndo: errors.Is(err, config.ErrHomeNotRestored)}
}
