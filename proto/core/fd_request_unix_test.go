//go:build unix

package core

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"testing"

	"github.com/X11Libre/go-x11proto/proto/base"
	"github.com/X11Libre/go-x11proto/proto/core/events"
)

type requestFDTestRequest struct{}

func (requestFDTestRequest) WriteInto(w *base.RequestWriter) error {
	w.SetOpcode(42)
	return nil
}

func newRequestFDTestConn(t *testing.T) (*X11Conn, *net.UnixConn) {
	t.Helper()
	client, server := unixConnPair(t)
	socket, err := wrapX11Socket("unix", client)
	if err != nil {
		client.Close()
		server.Close()
		t.Fatal(err)
	}
	c := &X11Conn{
		conn:        socket,
		maxReqUnits: 0xffff,
		pending:     make(map[base.CARD16]*pendingRequest),
		eventCh:     make(chan events.Event, 8),
		errorCh:     make(chan error, 8),
	}
	t.Cleanup(func() {
		c.Close()
		server.Close()
	})
	return c, server
}

func newRequestFDTestFile(t *testing.T) *os.File {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "request-fd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return file
}

func readAndCheckRequestFDs(server *net.UnixConn, wantFDs int) error {
	data, fds, err := readSocketWrite(server, 4)
	if err != nil {
		return err
	}
	defer closeTestFDs(fds)
	if data[0] != 42 || len(fds) != wantFDs {
		return fmt.Errorf("received opcode=%d FDs=%d, want opcode 42 and %d FDs", data[0], len(fds), wantFDs)
	}
	return nil
}

func TestSendRequestFDsAreScopedToOneRequest(t *testing.T) {
	c, server := newRequestFDTestConn(t)
	file := newRequestFDTestFile(t)

	serverResult := make(chan error, 1)
	go func() {
		first, firstFDs, err := readSocketWrite(server, 4)
		if err != nil {
			serverResult <- err
			return
		}
		defer closeTestFDs(firstFDs)
		if first[0] != 42 || len(firstFDs) != 1 {
			serverResult <- fmt.Errorf("first request opcode=%d FDs=%d, want opcode 42 and one FD", first[0], len(firstFDs))
			return
		}

		second, secondFDs, err := readSocketWrite(server, 4)
		if err != nil {
			serverResult <- err
			return
		}
		defer closeTestFDs(secondFDs)
		if second[0] != 42 || len(secondFDs) != 0 {
			serverResult <- fmt.Errorf("second request opcode=%d FDs=%d, want opcode 42 and no FDs", second[0], len(secondFDs))
			return
		}
		serverResult <- nil
	}()

	if _, err := c.Send(base.RequestWithFDs{
		Request: requestFDTestRequest{},
		FDs:     []int{int(file.Fd())},
	}); err != nil {
		t.Fatalf("Send with FD: %v", err)
	}
	if _, err := c.Send(requestFDTestRequest{}); err != nil {
		t.Fatalf("Send without FD: %v", err)
	}
	if err := <-serverResult; err != nil {
		t.Fatal(err)
	}
}

func TestSendAndWaitPassesRequestFDs(t *testing.T) {
	c, server := newRequestFDTestConn(t)
	file := newRequestFDTestFile(t)
	go c.readLoop()

	serverResult := make(chan error, 1)
	go func() {
		if err := readAndCheckRequestFDs(server, 1); err != nil {
			serverResult <- err
			return
		}
		reply := make([]byte, 32)
		reply[0] = 1
		binary.LittleEndian.PutUint16(reply[2:4], 1)
		_, err := server.Write(reply)
		serverResult <- err
	}()

	reply, err := c.SendAndWait(base.RequestWithFDs{
		Request: requestFDTestRequest{},
		FDs:     []int{int(file.Fd())},
	})
	if err != nil {
		t.Fatalf("SendAndWait: %v", err)
	}
	if reply == nil {
		t.Fatal("SendAndWait returned a nil reply")
	}
	if err := <-serverResult; err != nil {
		t.Fatal(err)
	}
}

func TestSendAndIteratePassesRequestFDs(t *testing.T) {
	c, server := newRequestFDTestConn(t)
	file := newRequestFDTestFile(t)

	serverResult := make(chan error, 1)
	go func() {
		serverResult <- readAndCheckRequestFDs(server, 1)
	}()

	it, err := c.SendAndIterate(base.RequestWithFDs{
		Request: requestFDTestRequest{},
		FDs:     []int{int(file.Fd())},
	})
	if err != nil {
		t.Fatalf("SendAndIterate: %v", err)
	}
	it.Close()
	if err := <-serverResult; err != nil {
		t.Fatal(err)
	}
}

func TestInvalidRequestFDDoesNotConsumeSequence(t *testing.T) {
	c, _ := newRequestFDTestConn(t)
	_, err := c.Send(base.RequestWithFDs{
		Request: requestFDTestRequest{},
		FDs:     []int{-1},
	})
	if err == nil {
		t.Fatal("Send accepted an invalid file descriptor")
	}
	if c.nextSeq != 0 {
		t.Fatalf("invalid FD consumed sequence number: nextSeq=%d, want 0", c.nextSeq)
	}
	if c.closed.Load() {
		t.Fatal("invalid FD closed the connection before any bytes were written")
	}
}
