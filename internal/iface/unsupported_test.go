package iface

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// TestUnsupportedSource checks the interface source of a platform without
// interface selection (design 0011 D2): Read fails with ErrUnsupported,
// and Watch logs it, sends nothing, and closes its channel when the
// context ends.
func TestUnsupportedSource(t *testing.T) {
	if links, err := readUnsupported(); !errors.Is(err, ErrUnsupported) || links != nil {
		t.Errorf("Read = %v, %v", links, err)
	}
	var buf bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	ch := watchUnsupported(ctx, slog.New(slog.NewTextHandler(&buf, nil)))
	select {
	case <-ch:
		t.Fatal("Watch sent or closed before the context ended")
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Error("Watch sent a notice")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the channel did not close after the context ended")
	}
	if !strings.Contains(buf.String(), ErrUnsupported.Error()) {
		t.Errorf("log %q", buf.String())
	}
}
