package tsgu

import (
	"bufio"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/neutrospec/cuttle/internal/rdgw"
)

// The client side of the WebSocket form (design 0013 D5): frames written
// masked, packets split into fragments or coalesced, control frames on
// demand, raw frames for malformed cases, and a record of the frames the
// gateway sends. It reads RFC 6455 on its own, without the gateway's
// frame code.

// UpgradeFields are the opening-handshake fields of RFC 6455 §4.1 with
// key, as the upgrade requests carry them.
func UpgradeFields(key string) string {
	return "Connection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + key + "\r\n"
}

// Frame is one WebSocket frame as the client writes it.
type Frame struct {
	Op      byte
	Fin     bool
	RSV     byte // the RSV bits in place, such as 0x40 for RSV1
	Payload []byte
	// Unmasked sends the frame without a mask, which RFC 6455 forbids.
	Unmasked bool
	// Length, when not 0, is announced instead of the payload's length.
	Length uint64
}

// Fragment splits b into a binary frame and continuations of at most size
// bytes, the last with FIN set.
func Fragment(b []byte, size int) []Frame {
	var fs []Frame
	op := rdgw.OpBinary
	for {
		n := min(size, len(b))
		fs = append(fs, Frame{Op: op, Fin: n == len(b), Payload: b[:n]})
		b = b[n:]
		op = rdgw.OpContinuation
		if len(b) == 0 {
			return fs
		}
	}
}

// appendFrame appends f as the client writes it: masked with a random key
// unless Unmasked.
func appendFrame(b []byte, f Frame) []byte {
	b0 := f.Op | f.RSV
	if f.Fin {
		b0 |= 0x80
	}
	n := uint64(len(f.Payload))
	if f.Length != 0 {
		n = f.Length
	}
	m := byte(0x80)
	if f.Unmasked {
		m = 0
	}
	switch {
	case n <= 125:
		b = append(b, b0, m|byte(n))
	case n <= 0xFFFF:
		b = append(b, b0, m|126)
		b = binary.BigEndian.AppendUint16(b, uint16(n))
	default:
		b = append(b, b0, m|127)
		b = binary.BigEndian.AppendUint64(b, n)
	}
	if f.Unmasked {
		return append(b, f.Payload...)
	}
	var key [4]byte
	rand.Read(key[:])
	b = append(b, key[:]...)
	for i, x := range f.Payload {
		b = append(b, x^key[i&3])
	}
	return b
}

// WriteFrames writes frames on the WebSocket connection in one write.
func (c *Client) WriteFrames(fs ...Frame) error {
	if c.ws == nil {
		return errors.New("not in the WebSocket form")
	}
	var b []byte
	for _, f := range fs {
		b = appendFrame(b, f)
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.Out.Write(b)
	return err
}

// Ping sends a ping with payload.
func (c *Client) Ping(payload []byte) error {
	return c.WriteFrames(Frame{Op: rdgw.OpPing, Fin: true, Payload: payload})
}

// CloseWS sends a close with code, or without a payload when code is
// below 0.
func (c *Client) CloseWS(code int) error {
	var p []byte
	if code >= 0 {
		p = binary.BigEndian.AppendUint16(nil, uint16(code))
	}
	return c.WriteFrames(Frame{Op: rdgw.OpClose, Fin: true, Payload: p})
}

// SendPings sends a ping every interval until Close or the returned stop.
func (c *Client) SendPings(every time.Duration) (stop func()) {
	done := make(chan struct{})
	var once sync.Once
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-c.stopKA:
				return
			case <-t.C:
				if c.Ping([]byte("p")) != nil {
					return
				}
			}
		}
	}()
	return func() { once.Do(func() { close(done) }) }
}

// FrameInfo describes one frame the gateway sent.
type FrameInfo struct {
	Op     byte
	Fin    bool
	Masked bool
	Len    int
	// Packets is the number of packets that the frame completed, and
	// Aligned reports that it began and ended on a packet boundary.
	Packets int
	Aligned bool
}

// wsState is what the client records of the gateway's frames.
type wsState struct {
	mu     sync.Mutex
	frames []FrameInfo
	pongs  chan []byte
	// closeCode is the code of the gateway's close: -2 before one
	// arrived, -1 for a close without a code.
	closeCode atomic.Int32
}

func newWSState() *wsState {
	s := &wsState{pongs: make(chan []byte, 64)}
	s.closeCode.Store(-2)
	return s
}

// ServerFrames returns the frames the gateway sent so far.
func (c *Client) ServerFrames() []FrameInfo {
	c.ws.mu.Lock()
	defer c.ws.mu.Unlock()
	return append([]FrameInfo(nil), c.ws.frames...)
}

// CloseCode returns the code of the gateway's close and whether a close
// arrived; the code is -1 for a close without one.
func (c *Client) CloseCode() (int, bool) {
	v := c.ws.closeCode.Load()
	return int(v), v != -2
}

// NextPong returns the payload of the next pong.
func (c *Client) NextPong(timeout time.Duration) ([]byte, error) {
	select {
	case p := <-c.ws.pongs:
		return p, nil
	case <-time.After(timeout):
		return nil, errors.New("no pong")
	}
}

// readWS reads the gateway's frames until the connection ends: packets
// from binary frames as a byte stream, pongs, and the close, after which
// it reads on until the gateway closes the connection.
func (c *Client) readWS() {
	defer close(c.readDone)
	var stream []byte
	fail := func(err error) { c.readErr.Store(&err) }
	for {
		c.outGate.Lock()
		c.outGate.Unlock()
		op, fin, masked, payload, err := readFrame(c.outBR)
		if err != nil {
			fail(err)
			return
		}
		info := FrameInfo{Op: op, Fin: fin, Masked: masked, Len: len(payload)}
		switch op {
		case rdgw.OpBinary, rdgw.OpContinuation:
			info.Aligned = len(stream) == 0
			stream = append(stream, payload...)
			for len(stream) >= 8 {
				n := int(binary.LittleEndian.Uint32(stream[4:]))
				if n < 8 || n > rdgw.MaxPacket {
					fail(fmt.Errorf("server packet of %d bytes", n))
					return
				}
				if len(stream) < n {
					break
				}
				p, err := rdgw.DecodePacket(stream[:n])
				if err != nil {
					fail(err)
					return
				}
				stream = stream[n:]
				info.Packets++
				c.deliver(p)
			}
			info.Aligned = info.Aligned && len(stream) == 0
		case rdgw.OpPong:
			select {
			case c.ws.pongs <- payload:
			default:
			}
		case rdgw.OpClose:
			code := int32(-1)
			if len(payload) >= 2 {
				code = int32(binary.BigEndian.Uint16(payload))
			}
			c.ws.closeCode.Store(code)
		}
		c.ws.mu.Lock()
		c.ws.frames = append(c.ws.frames, info)
		c.ws.mu.Unlock()
	}
}

// deliver hands a server packet to Next, counting and, if asked,
// answering a keepalive.
func (c *Client) deliver(p rdgw.Packet) {
	if _, ok := p.(rdgw.Keepalive); ok {
		c.keepalive.Add(1)
		if c.answerKA.Load() {
			c.Send(rdgw.Keepalive{})
		}
	}
	c.pkts <- p
}

// readFrame reads one frame as the gateway sends it.
func readFrame(br *bufio.Reader) (op byte, fin, masked bool, payload []byte, err error) {
	var h [2]byte
	if _, err = io.ReadFull(br, h[:]); err != nil {
		return
	}
	op, fin, masked = h[0]&0x0F, h[0]&0x80 != 0, h[1]&0x80 != 0
	n := uint64(h[1] & 0x7F)
	switch n {
	case 126:
		var b [2]byte
		if _, err = io.ReadFull(br, b[:]); err != nil {
			return
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err = io.ReadFull(br, b[:]); err != nil {
			return
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if n > 1<<24 {
		err = fmt.Errorf("server frame of %d bytes", n)
		return
	}
	var key [4]byte
	if masked {
		if _, err = io.ReadFull(br, key[:]); err != nil {
			return
		}
	}
	payload = make([]byte, n)
	if _, err = io.ReadFull(br, payload); err != nil {
		return
	}
	if masked {
		for i := range payload {
			payload[i] ^= key[i&3]
		}
	}
	return
}
