package iface

import (
	"context"
	"errors"
	"log/slog"
)

// ErrUnsupported is the error of the interface source on a platform
// without interface selection (design 0011 D2, D9).
var ErrUnsupported = errors.New("interface selection is not available on this platform")

// readUnsupported is Source.Read where interface selection is not
// available.
func readUnsupported() ([]Link, error) { return nil, ErrUnsupported }

// watchUnsupported is Source.Watch where interface selection is not
// available: it logs ErrUnsupported once, as Watch logs a notice socket
// that cannot be opened, sends nothing, and closes the channel when ctx
// ends.
func watchUnsupported(ctx context.Context, log *slog.Logger) <-chan struct{} {
	log.Warn("interface notices unavailable", "error", ErrUnsupported.Error())
	ch := make(chan struct{})
	go func() {
		<-ctx.Done()
		close(ch)
	}()
	return ch
}
