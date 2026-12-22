package daemon

import (
	"github.com/bambash/spork/internal/chats"
	"github.com/bambash/spork/internal/config"
)

// newChatStore returns the store of the conversations of the workbench Chat.
// The store reads chat.keep_history from the config file at each call, so a
// change of the file takes effect at the next call. The store has no
// goroutine, so it registers no shutdown. Demo mode gets it in its temporary
// home, which the demo removes.
func newChatStore(w *wiring) *chats.Store {
	layout := w.layout
	return chats.Open(chats.Options{
		Dir: layout.ChatsDir(),
		Keep: func() (bool, error) {
			cfg, err := config.Load(layout.ConfigFile())
			if err != nil {
				return false, err
			}
			return cfg.Chat.KeepHistory, nil
		},
		Events: w.hub,
		Now:    w.clock.Now,
		Logger: w.log,
	})
}
