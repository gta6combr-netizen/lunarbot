// Package safego runs functions in goroutines with panic recovery, so a
// single bug in a background task (QR loop, scheduled reminders, downloads)
// cannot take the whole bot down.
package safego

import (
	"runtime/debug"

	"nyxbot-go/internal/logger"
)

// Go runs fn in a new goroutine. Any panic is logged with its stack trace
// and swallowed instead of crashing the process.
func Go(fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Red("[safego] panic recuperado: %v\n%s", r, debug.Stack())
			}
		}()
		fn()
	}()
}
