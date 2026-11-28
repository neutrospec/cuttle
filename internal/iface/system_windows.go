package iface

import (
	"context"
	"log/slog"
)

// System is the interface source on Windows, where interface selection is
// not available (design 0011 D9): Read fails with ErrUnsupported, and
// Watch sends nothing. Validation refuses every configuration that would
// need it, and design 0011 D16 says how a later stage reads the table.
type System struct {
	// Logger receives the warning of Watch; nil discards it.
	Logger *slog.Logger
}

// Read fails with ErrUnsupported.
func (s System) Read() ([]Link, error) { return readUnsupported() }

// Watch logs ErrUnsupported and sends nothing until ctx ends.
func (s System) Watch(ctx context.Context) <-chan struct{} {
	log := s.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return watchUnsupported(ctx, log)
}
