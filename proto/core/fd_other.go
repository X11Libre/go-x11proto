//go:build !unix

package core

import "net"

func wrapX11Socket(_ string, conn net.Conn) (x11Socket, error) {
	return plainSocket{Conn: conn}, nil
}
