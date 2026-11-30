//go:build unix

package core

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func unixConnPair(t *testing.T) (*net.UnixConn, *net.UnixConn) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "socket")
	addr := &net.UnixAddr{Name: path, Net: "unix"}
	listener, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	accepted := make(chan *net.UnixConn, 1)
	acceptErr := make(chan error, 1)
	go func() {
		conn, err := listener.AcceptUnix()
		if err != nil {
			acceptErr <- err
			return
		}
		accepted <- conn
	}()

	client, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case server := <-accepted:
		return client, server
	case err := <-acceptErr:
		_ = client.Close()
		t.Fatal(err)
	}
	return nil, nil
}

func closeTestFDs(fds []int) {
	for _, fd := range fds {
		_ = syscall.Close(fd)
	}
}

func readSocketWrite(conn *net.UnixConn, size int) ([]byte, []int, error) {
	data := make([]byte, size)
	oob := make([]byte, syscall.CmsgSpace(4*4))
	n, oobn, _, _, err := conn.ReadMsgUnix(data, oob)
	if err != nil {
		return nil, nil, err
	}
	var fds []int
	if oobn != 0 {
		msgs, err := syscall.ParseSocketControlMessage(oob[:oobn])
		if err != nil {
			return nil, nil, err
		}
		for _, msg := range msgs {
			got, err := syscall.ParseUnixRights(&msg)
			if err != nil {
				closeTestFDs(fds)
				return nil, nil, err
			}
			fds = append(fds, got...)
		}
	}
	if n < len(data) {
		if _, err := io.ReadFull(conn, data[n:]); err != nil {
			closeTestFDs(fds)
			return nil, nil, err
		}
	}
	return data, fds, nil
}

func TestWrapX11SocketUnixUsesFDEnabledSocket(t *testing.T) {
	client, server := unixConnPair(t)
	defer client.Close()
	defer server.Close()

	socket, err := wrapX11Socket("unix", client)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := socket.(*unixFDSocket); !ok {
		t.Fatalf("Unix network selected socket type %T, want *unixFDSocket", socket)
	}
}

func TestUnixFDSocketWriteWithFDs(t *testing.T) {
	client, server := unixConnPair(t)
	defer client.Close()
	defer server.Close()

	file, err := os.CreateTemp(t.TempDir(), "fd-payload")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	socket := &unixFDSocket{UnixConn: client}
	payload := []byte{42, 0, 1, 0}
	n, err := socket.WriteWithFDs(payload, []int{int(file.Fd())})
	if err != nil {
		t.Fatal(err)
	}
	if n != len(payload) {
		t.Fatalf("wrote %d bytes, want %d", n, len(payload))
	}

	got, fds, err := readSocketWrite(server, len(payload))
	if err != nil {
		t.Fatal(err)
	}
	defer closeTestFDs(fds)
	if string(got) != string(payload) {
		t.Fatalf("wire bytes changed: got %v, want %v", got, payload)
	}
	if len(fds) != 1 {
		t.Fatalf("received %d descriptors, want 1", len(fds))
	}
	var stat syscall.Stat_t
	if err := syscall.Fstat(fds[0], &stat); err != nil {
		t.Fatalf("received descriptor is invalid: %v", err)
	}
}

func TestUnixFDSocketValidateFDs(t *testing.T) {
	client, server := unixConnPair(t)
	defer client.Close()
	defer server.Close()
	socket := &unixFDSocket{UnixConn: client}

	if err := socket.ValidateFDs([]int{-1}); err == nil {
		t.Fatal("ValidateFDs accepted a negative descriptor")
	}
	if err := socket.ValidateFDs(make([]int, maxFDsPerWrite+1)); err == nil {
		t.Fatal("ValidateFDs accepted too many descriptors")
	}
}
