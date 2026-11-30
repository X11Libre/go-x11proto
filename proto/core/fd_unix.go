//go:build unix

package core

import (
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

const maxFDsPerWrite = 253

type unixFDSocket struct {
	*net.UnixConn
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
