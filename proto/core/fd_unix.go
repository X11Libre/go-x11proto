//go:build unix

package core

import (
	"fmt"
	"net"
	"sync"

	"golang.org/x/sys/unix"
)

const maxFDsPerWrite = 253

type unixFDSocket struct {
	*net.UnixConn

	readMu  sync.Mutex
	oob     []byte
	fdMu    sync.Mutex
	recvFDs []int
	closed  bool
}

func wrapX11Socket(network string, conn net.Conn) (x11Socket, error) {
	if network != "unix" {
		return plainSocket{Conn: conn}, nil
	}
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return nil, fmt.Errorf("unix dial returned %T, want *net.UnixConn", conn)
	}
	return &unixFDSocket{UnixConn: unixConn}, nil
}

// Read receives stream data and appends any SCM_RIGHTS descriptors to the
// connection-level FIFO. Descriptor groups are deliberately not associated
// with individual X11 requests or replies; callers consume them in protocol order.
func (c *unixFDSocket) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	c.readMu.Lock()
	defer c.readMu.Unlock()
	if c.oob == nil {
		c.oob = make([]byte, unix.CmsgSpace(maxFDsPerWrite*4))
	}
	n, oobn, flags, _, err := c.UnixConn.ReadMsgUnix(p, c.oob)

	fds, parseErr := parseReceivedFDs(c.oob[:oobn], flags)
	if parseErr != nil {
		_ = c.Close()
		return 0, parseErr
	}

	c.fdMu.Lock()
	if c.closed {
		c.fdMu.Unlock()
		c.closeReceivedFDs(fds)
		return 0, net.ErrClosed
	}
	c.recvFDs = append(c.recvFDs, fds...)
	c.fdMu.Unlock()

	return n, err
}

/*
 * Parse ancillary data before it enters the connection FIFO. A truncated
 * control message makes the descriptor sequence unusable, so close every
 * descriptor that was received and fail the connection rather than allowing
 * a later ReadFDs() call to consume a partial group.
 */
func parseReceivedFDs(oob []byte, flags int) ([]int, error) {
	var fds []int

	if len(oob) > 0 {
		msgs, err := unix.ParseSocketControlMessage(oob)
		if err != nil {
			return nil, fmt.Errorf("parse received socket control messages: %w", err)
		}

		for i := range msgs {
			if msgs[i].Header.Level != unix.SOL_SOCKET ||
				msgs[i].Header.Type != unix.SCM_RIGHTS {
				continue
			}
			got, err := unix.ParseUnixRights(&msgs[i])
			if err != nil {
				for _, fd := range append(fds, got...) {
					_ = unix.Close(fd)
				}
				return nil, fmt.Errorf("parse received SCM_RIGHTS: %w", err)
			}
			fds = append(fds, got...)
		}
	}

	if flags&unix.MSG_CTRUNC != 0 {
		for _, fd := range fds {
			_ = unix.Close(fd)
		}
		return nil, fmt.Errorf("received truncated socket control message")
	}

	return fds, nil
}

// ReadFDs consumes count descriptors from the connection-level receive FIFO.
// It never returns a partial group: on insufficient queued descriptors, the
// FIFO is left unchanged. The caller owns and must close every returned FD.
func (c *unixFDSocket) ReadFDs(count int) ([]int, error) {
	if count < 0 {
		return nil, ErrInvalidFDCount
	}
	if count == 0 {
		return []int{}, nil
	}

	c.fdMu.Lock()
	defer c.fdMu.Unlock()
	if c.closed {
		return nil, net.ErrClosed
	}
	if len(c.recvFDs) < count {
		return nil, fmt.Errorf("%w: requested %d, queued %d", ErrInsufficientFDs, count, len(c.recvFDs))
	}

	fds := append([]int(nil), c.recvFDs[:count]...)
	copy(c.recvFDs, c.recvFDs[count:])
	c.recvFDs = c.recvFDs[:len(c.recvFDs)-count]
	return fds, nil
}

// Close releases any descriptors that the caller has not consumed.
func (c *unixFDSocket) Close() error {
	c.fdMu.Lock()
	c.closed = true
	fds := c.recvFDs
	c.recvFDs = nil
	c.fdMu.Unlock()

	c.closeReceivedFDs(fds)
	return c.UnixConn.Close()
}

func (c *unixFDSocket) closeReceivedFDs(fds []int) {
	for _, fd := range fds {
		_ = unix.Close(fd)
	}
}

// ValidateFDs checks the descriptor list before a request is written.
func (c *unixFDSocket) ValidateFDs(fds []int) error {
	if len(fds) > maxFDsPerWrite {
		return fmt.Errorf("too many file descriptors in one write: %d (maximum %d)", len(fds), maxFDsPerWrite)
	}
	for _, fd := range fds {
		if fd < 0 {
			return fmt.Errorf("invalid file descriptor %d", fd)
		}
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil {
			return fmt.Errorf("invalid file descriptor %d: %w", fd, err)
		}
	}
	return nil
}

// WriteWithFDs sends descriptors as ancillary data attached to the first
// bytes of this stream write. Callers must treat a short write as fatal to the
// stream because the descriptor association cannot be retried safely.
func (c *unixFDSocket) WriteWithFDs(data []byte, fds []int) (int, error) {
	if err := c.ValidateFDs(fds); err != nil {
		return 0, err
	}
	if len(fds) == 0 {
		return c.UnixConn.Write(data)
	}
	n, _, err := c.UnixConn.WriteMsgUnix(data, unix.UnixRights(fds...), nil)
	return n, err
}
