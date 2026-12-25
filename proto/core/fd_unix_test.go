//go:build unix

package core

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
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

func TestUnixFDSocketReadFDsFIFO(t *testing.T) {
	client, server := unixConnPair(t)
	defer client.Close()
	defer server.Close()

	sender := &unixFDSocket{UnixConn: client}
	receiver := &unixFDSocket{UnixConn: server}
	first, err := os.CreateTemp(t.TempDir(), "first-fd")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := os.CreateTemp(t.TempDir(), "second-fd")
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	third, err := os.CreateTemp(t.TempDir(), "third-fd")
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
	if err := first.Truncate(1); err != nil {
		t.Fatal(err)
	}
	if err := second.Truncate(2); err != nil {
		t.Fatal(err)
	}
	if err := third.Truncate(3); err != nil {
		t.Fatal(err)
	}

	if _, err := sender.WriteWithFDs([]byte{1, 2, 3, 4}, []int{int(first.Fd()), int(second.Fd())}); err != nil {
		t.Fatal(err)
	}
	if _, err := sender.WriteWithFDs([]byte{5, 6, 7, 8}, []int{int(third.Fd())}); err != nil {
		t.Fatal(err)
	}

	wire := make([]byte, 8)
	if _, err := io.ReadFull(receiver, wire); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(wire, []byte{1, 2, 3, 4, 5, 6, 7, 8}) {
		t.Fatalf("received bytes %v, want [1 2 3 4 5 6 7 8]", wire)
	}

	x11 := &X11Conn{conn: receiver}
	fds, err := x11.ReadFDs(3)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTestFDs(fds)
	if len(fds) != 3 {
		t.Fatalf("received %d FDs, want 3", len(fds))
	}
	for i, wantSize := range []int64{1, 2, 3} {
		var stat syscall.Stat_t
		if err := syscall.Fstat(fds[i], &stat); err != nil {
			t.Fatalf("received FD %d is invalid: %v", i, err)
		}
		if stat.Size != wantSize {
			t.Fatalf("received FD %d has size %d, want %d", i, stat.Size, wantSize)
		}
	}
}

func TestUnixFDSocketReadFDsInsufficientDoesNotConsume(t *testing.T) {
	client, server := unixConnPair(t)
	defer client.Close()
	defer server.Close()

	sender := &unixFDSocket{UnixConn: client}
	receiver := &unixFDSocket{UnixConn: server}
	file, err := os.CreateTemp(t.TempDir(), "queued-fd")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	if _, err := sender.WriteWithFDs([]byte{42}, []int{int(file.Fd())}); err != nil {
		t.Fatal(err)
	}
	var wire [1]byte
	if _, err := io.ReadFull(receiver, wire[:]); err != nil {
		t.Fatal(err)
	}
	x11 := &X11Conn{conn: receiver}
	if _, err := x11.ReadFDs(2); !errors.Is(err, ErrInsufficientFDs) {
		t.Fatalf("ReadFDs(2) error = %v, want ErrInsufficientFDs", err)
	}
	fds, err := x11.ReadFDs(1)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTestFDs(fds)
	if len(fds) != 1 {
		t.Fatalf("ReadFDs(1) returned %d FDs, want 1", len(fds))
	}
}

func TestUnixFDSocketCloseClosesUnconsumedFDs(t *testing.T) {
	client, server := unixConnPair(t)
	defer client.Close()
	defer server.Close()

	sender := &unixFDSocket{UnixConn: client}
	receiver := &unixFDSocket{UnixConn: server}
	file, err := os.CreateTemp(t.TempDir(), "queued-fd")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	if _, err := sender.WriteWithFDs([]byte{42}, []int{int(file.Fd())}); err != nil {
		t.Fatal(err)
	}
	var wire [1]byte
	if _, err := io.ReadFull(receiver, wire[:]); err != nil {
		t.Fatal(err)
	}

	receiver.fdMu.Lock()
	if len(receiver.recvFDs) != 1 {
		receiver.fdMu.Unlock()
		t.Fatalf("queued %d FDs, want 1", len(receiver.recvFDs))
	}
	receivedFD := receiver.recvFDs[0]
	receiver.fdMu.Unlock()

	x11 := &X11Conn{conn: receiver}
	x11.Close()
	if _, err := x11.ReadFDs(1); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("ReadFDs after close error = %v, want net.ErrClosed", err)
	}
	if _, err := unix.FcntlInt(uintptr(receivedFD), unix.F_GETFD, 0); err == nil {
		t.Fatalf("unconsumed received FD %d remained open after connection close", receivedFD)
	}
}

func TestUnixFDSocketReadFDsRejectsInvalidCount(t *testing.T) {
	client, server := unixConnPair(t)
	defer client.Close()
	defer server.Close()
	receiver := &unixFDSocket{UnixConn: server}

	x11 := &X11Conn{conn: receiver}
	if _, err := x11.ReadFDs(-1); !errors.Is(err, ErrInvalidFDCount) {
		t.Fatalf("ReadFDs(-1) error = %v, want ErrInvalidFDCount", err)
	}
	fds, err := x11.ReadFDs(0)
	if err != nil || len(fds) != 0 {
		t.Fatalf("ReadFDs(0) = %v, %v; want empty slice and nil", fds, err)
	}
}

func TestX11ConnReadFDsFromReply(t *testing.T) {
	c, server := newRequestFDTestConn(t)
	go c.readLoop()
	file := newRequestFDTestFile(t)

	serverResult := make(chan error, 1)
	go func() {
		_, fds, err := readSocketWrite(server, 4)
		closeTestFDs(fds)
		if err != nil {
			serverResult <- err
			return
		}
		reply := make([]byte, 32)
		reply[0] = 1
		binary.LittleEndian.PutUint16(reply[2:4], 1)
		n, _, err := server.WriteMsgUnix(reply, unix.UnixRights(int(file.Fd())), nil)
		if err == nil && n != len(reply) {
			err = io.ErrShortWrite
		}
		serverResult <- err
	}()

	if _, err := c.SendAndWait(requestFDTestRequest{}); err != nil {
		t.Fatalf("SendAndWait: %v", err)
	}
	if err := <-serverResult; err != nil {
		t.Fatal(err)
	}

	fds, err := c.ReadFDs(1)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTestFDs(fds)
	if len(fds) != 1 {
		t.Fatalf("ReadFDs returned %d FDs, want 1", len(fds))
	}
	var stat syscall.Stat_t
	if err := syscall.Fstat(fds[0], &stat); err != nil {
		t.Fatalf("reply FD is invalid: %v", err)
	}
}

func TestX11ConnReadFDsPreservesReplyFIFO(t *testing.T) {
	c, server := newRequestFDTestConn(t)
	go c.readLoop()

	first, err := os.CreateTemp(t.TempDir(), "first-reply-fd")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := os.CreateTemp(t.TempDir(), "second-reply-fd")
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := first.Truncate(1); err != nil {
		t.Fatal(err)
	}
	if err := second.Truncate(2); err != nil {
		t.Fatal(err)
	}

	serverResult := make(chan error, 1)
	go func() {
		for i, file := range []*os.File{first, second} {
			request, fds, err := readSocketWrite(server, 4)
			closeTestFDs(fds)
			if err != nil {
				serverResult <- err
				return
			}
			if request[0] != 42 {
				serverResult <- fmt.Errorf("request %d opcode=%d, want 42", i, request[0])
				return
			}

			reply := make([]byte, 32)
			reply[0] = 1
			binary.LittleEndian.PutUint16(reply[2:4], uint16(i+1))
			n, _, err := server.WriteMsgUnix(reply, unix.UnixRights(int(file.Fd())), nil)
			if err == nil && n != len(reply) {
				err = io.ErrShortWrite
			}
			if err != nil {
				serverResult <- err
				return
			}
		}
		serverResult <- nil
	}()

	for i := 0; i < 2; i++ {
		if _, err := c.SendAndWait(requestFDTestRequest{}); err != nil {
			t.Fatalf("SendAndWait %d: %v", i, err)
		}
	}
	if err := <-serverResult; err != nil {
		t.Fatal(err)
	}

	fds, err := c.ReadFDs(2)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTestFDs(fds)
	if len(fds) != 2 {
		t.Fatalf("ReadFDs returned %d FDs, want 2", len(fds))
	}
	for i, wantSize := range []int64{1, 2} {
		var stat syscall.Stat_t
		if err := syscall.Fstat(fds[i], &stat); err != nil {
			t.Fatalf("reply FD %d is invalid: %v", i, err)
		}
		if stat.Size != wantSize {
			t.Fatalf("reply FD %d has size %d, want %d", i, stat.Size, wantSize)
		}
	}
}

func TestParseReceivedFDsRejectsTruncatedControl(t *testing.T) {
	file := newRequestFDTestFile(t)
	receivedFD, err := unix.Dup(int(file.Fd()))
	if err != nil {
		t.Fatal(err)
	}

	fds, err := parseReceivedFDs(unix.UnixRights(receivedFD), unix.MSG_CTRUNC)
	if err == nil {
		t.Fatal("parseReceivedFDs accepted truncated control data")
	}
	if len(fds) != 0 {
		t.Fatalf("parseReceivedFDs returned %d FDs after truncation, want none", len(fds))
	}
	if _, err := unix.FcntlInt(uintptr(receivedFD), unix.F_GETFD, 0); err == nil {
		t.Fatalf("received FD %d remained open after truncated control data", receivedFD)
	}
}
