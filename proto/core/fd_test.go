package core

import (
	"errors"
	"net"
	"testing"
)

func TestPlainSocketRejectsFDPassing(t *testing.T) {
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()

	socket := plainSocket{Conn: client}
	if err := socket.ValidateFDs([]int{123}); !errors.Is(err, ErrFDPassingUnsupported) {
		t.Fatalf("ValidateFDs error = %v, want ErrFDPassingUnsupported", err)
	}
	if n, err := socket.WriteWithFDs([]byte("request"), []int{123}); n != 0 || !errors.Is(err, ErrFDPassingUnsupported) {
		t.Fatalf("WriteWithFDs = (%d, %v), want (0, ErrFDPassingUnsupported)", n, err)
	}
}

func TestWrapX11SocketNonUnixUsesPlainSocket(t *testing.T) {
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()

	socket, err := wrapX11Socket("tcp", client)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := socket.(plainSocket); !ok {
		t.Fatalf("TCP network selected socket type %T, want plainSocket", socket)
	}
}
