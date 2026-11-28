package iface_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/iface"
	"github.com/neutrospec/cuttle/internal/logx"
)

// TestDarwinNotices checks the darwin notice sockets of System.Watch and
// their reader (design 0008 D5, I16), which use darwin-only system calls
// (design 0011 D2).
func TestDarwinNotices(t *testing.T) {
	// A socket read error sends a notice. After ENOBUFS or EINTR the
	// reader keeps reading; after any other error it logs once and stops,
	// so the loop never spins (TASK-0008 K-R4).
	t.Run("socket read errors", func(t *testing.T) {
		msg := routeMsg(0xc, 0, 20)
		steps := []struct {
			n   int
			err error
		}{{0, syscall.ENOBUFS}, {len(msg), nil}, {0, syscall.EINTR}, {0, syscall.EBADF}}
		reads := 0
		read := func(b []byte) (int, error) {
			if reads >= len(steps) {
				t.Fatal("read after a non-transient error")
			}
			s := steps[reads]
			reads++
			copy(b, msg)
			return s.n, s.err
		}
		sent := 0
		var buf bytes.Buffer
		iface.ReadNotices(context.Background(), "routing", read, iface.RouteNotice, func() bool { sent++; return true },
			logx.NewLogger(&buf, slog.LevelDebug))
		if reads != len(steps) || sent != 4 {
			t.Errorf("reads %d notices %d, want %d and 4", reads, sent, len(steps))
		}
		if n := strings.Count(buf.String(), "interface notice socket failed"); n != 1 {
			t.Errorf("%d failure lines:\n%s", n, buf.String())
		}
	})

	// On darwin, Watch opens the routing socket and the kernel event
	// socket without privileges and closes both when its context ends.
	t.Run("darwin sockets", func(t *testing.T) {
		if testing.Short() {
			t.Skip("opens notice sockets; skipped with -short")
		}
		var kinds []string
		var fds []int
		*iface.WatchOpened = func(kind string, fd int) { kinds, fds = append(kinds, kind), append(fds, fd) }
		defer func() { *iface.WatchOpened = nil }()
		ctx, cancel := context.WithCancel(context.Background())
		ch := iface.System{}.Watch(ctx)
		if strings.Join(kinds, ",") != "routing,kernel event" {
			cancel()
			t.Fatalf("opened %q", kinds)
		}
		for _, fd := range fds {
			if typ, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_TYPE); err != nil || typ != syscall.SOCK_RAW {
				t.Errorf("descriptor %d: type %d %v", fd, typ, err)
			}
		}
		cancel()
		done := make(chan struct{})
		go func() {
			for range ch {
			}
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("the channel did not close after the context ended")
		}
		for _, fd := range fds {
			if _, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_TYPE); !errors.Is(err, syscall.EBADF) {
				t.Errorf("descriptor %d still open: %v", fd, err)
			}
		}
	})
}
