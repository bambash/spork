//go:build windows

package chats

import (
	"context"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/winsys"
)

func TestAConversationFileIsOwnerOnly(t *testing.T) {
	ok, err := winsys.KeepsAccessLists(t.TempDir())
	if err != nil {
		t.Fatalf("KeepsAccessLists: %v", err)
	}
	if !ok {
		t.Skip("this volume keeps no access lists")
	}
	ctx := context.Background()
	f := newFixture(t)
	sum := f.create("first")
	check := func(when string) {
		t.Helper()
		list, err := winsys.Access(f.path(sum.ID))
		if err != nil {
			t.Fatalf("Access %s: %v", when, err)
		}
		if !list.OwnerOnly() {
			t.Errorf("the conversation file is not owner only %s", when)
		}
	}
	check("after a create")
	if _, err := f.store.Replace(ctx, sum.ID, apitypes.ConversationSaveRequest{Revision: 1, Title: "x", Messages: []apitypes.ConversationMessage{}}); err != nil {
		t.Fatal(err)
	}
	check("after a replace")
}
