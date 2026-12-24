package machine

import (
	"sync"
	"time"
)

// deviceKeeper keeps the last list of devices that the NVIDIA tool gave. The
// devices do not change while the tool is only slow, so a read that the tool
// does not answer in time uses the kept list (D1560). The list lives in memory
// only: a new Reader knows no device.
type deviceKeeper struct {
	mu sync.Mutex
	// list is the kept list, and from is when its read began. have is false
	// when no list is kept.
	list listing
	from time.Time
	have bool
	// answeredAt is when the newest read that got an answer began.
	answeredAt time.Time
}

// settle takes what the tool gave to the read that began at readAt, and
// returns what the profile shows. The time is set only when the list is the
// kept one.
//
// Only a read that ran out of time uses the kept list. Every other result is
// an answer: a list with a GPU replaces the kept one, and any other result
// drops it, so a fault of the driver always shows.
func (k *deviceKeeper) settle(readAt time.Time, list listing, noList *Absent) (listing, *Absent, *time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if noList != nil && noList.Code == AbsentTimedOut {
		if !k.have {
			return list, noList, nil
		}
		from := k.from
		return k.list, nil, &from
	}
	// Reads can overlap. An older read never replaces the answer of a newer one.
	if !readAt.Before(k.answeredAt) {
		k.answeredAt = readAt
		k.have = noList == nil && len(list.gpus) > 0
		k.list, k.from = listing{}, time.Time{}
		if k.have {
			k.list, k.from = list, readAt
		}
	}
	return list, noList, nil
}
