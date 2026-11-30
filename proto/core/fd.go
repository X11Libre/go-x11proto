package core

import (
	"errors"
	"net"
)

var ErrFDPassingUnsupported = errors.New("X11 socket does not support Unix FD passing")

// x11Socket is the transport boundary for an X11 connection. Most transports
// write ordinary stream data; Unix sockets can additionally attach descriptors
// to the same write using SCM_RIGHTS.
type x11Socket interface {
	net.Conn
	WriteWithFDs(data []byte, fds []int) (int, error)
	ValidateFDs(fds []int) error
}

type plainSocket struct {
	net.Conn
}

func (s plainSocket) WriteWithFDs(data []byte, fds []int) (int, error) {
	if err := s.ValidateFDs(fds); err != nil {
		return 0, err
	}
	return s.Conn.Write(data)
}

func (plainSocket) ValidateFDs(fds []int) error {
	if len(fds) != 0 {
		return ErrFDPassingUnsupported
	}
	return nil
}
