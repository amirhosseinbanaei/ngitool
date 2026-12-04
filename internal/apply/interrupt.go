package apply

import (
	"errors"
	"sync/atomic"
	"time"
)

// Ctrl-C during a transaction (between the snapshot and the end) must not
// kill the process with new, untested files live on disk: the next reload
// by anything else would load them (APPLY-01). The CLI's signal handler
// calls Interrupt instead of exiting; the transaction notices at its next
// step, restores the snapshot (or, once the reload has succeeded, finishes
// by saving state) and returns. WaitIdle then lets the handler exit.

var (
	critical    atomic.Int32
	interrupted atomic.Bool
)

// ErrInterrupted is Ctrl-C during a transaction: the snapshot was restored.
var ErrInterrupted = errors.New("interrupted — the snapshot was restored and nginx keeps its previous config")

// Interrupt asks a running transaction to stop safely. It reports false
// when no transaction is between its snapshot and its end: nothing is at
// stake and the caller may exit right away.
func Interrupt() bool {
	if critical.Load() == 0 {
		return false
	}
	interrupted.Store(true)
	return true
}

// WaitIdle blocks until no transaction is running.
func WaitIdle() {
	for critical.Load() > 0 {
		time.Sleep(20 * time.Millisecond)
	}
}

// enterCritical marks a transaction as running; call the result when it ends.
func enterCritical() func() {
	interrupted.Store(false)
	critical.Add(1)
	return func() { critical.Add(-1) }
}

func wasInterrupted() bool { return interrupted.Load() }
