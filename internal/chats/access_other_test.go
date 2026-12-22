//go:build !windows

package chats

import (
	"context"
	"os"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

func TestAConversationFileIsOwnerOnly(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	sum := f.create("first")
	check := func(when string) {
		t.Helper()
		info, err := os.Stat(f.path(sum.ID))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("mode %s = %o, want 600", when, got)
		}
	}
	check("after a create")
	if _, err := f.store.Replace(ctx, sum.ID, apitypes.ConversationSaveRequest{Revision: 1, Title: "x", Messages: []apitypes.ConversationMessage{}}); err != nil {
		t.Fatal(err)
	}
	check("after a replace")
}
