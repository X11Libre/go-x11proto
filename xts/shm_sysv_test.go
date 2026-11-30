//go:build linux || darwin

package xts

import (
	"os"
	"testing"

	"github.com/X11Libre/go-x11proto/proto/base"
	"github.com/X11Libre/go-x11proto/proto/core/request"
	"github.com/X11Libre/go-x11proto/proto/rpc"
	"golang.org/x/sys/unix"
)

const (
	shmMinorAttach            = 1
	shmMinorDetachSysV        = 2
	shmMinorPutImageSysV      = 3
	shmImageFormatZPixmapSysV = 2
)

type shmSysVAttachRequest struct {
	major base.CARD8
	seg   base.CARD32
	shmid base.CARD32
}

func (r shmSysVAttachRequest) WriteInto(w *base.RequestWriter) error {
	w.SetExtOpcode(r.major, shmMinorAttach)
	w.WriteCARD32(r.seg)
	w.WriteCARD32(r.shmid)
	w.WriteBool(false) // read/write mapping
	return nil
}

type shmSysVDetachRequest struct {
	major base.CARD8
	seg   base.CARD32
}

func (r shmSysVDetachRequest) WriteInto(w *base.RequestWriter) error {
	w.SetExtOpcode(r.major, shmMinorDetachSysV)
	w.WriteCARD32(r.seg)
	return nil
}

type shmSysVPutImageRequest struct {
	major    base.CARD8
	drawable base.DRAWABLE
	gc       base.GC
	width    base.CARD16
	height   base.CARD16
	depth    base.CARD8
	seg      base.CARD32
}

func (r shmSysVPutImageRequest) WriteInto(w *base.RequestWriter) error {
	w.SetExtOpcode(r.major, shmMinorPutImageSysV)
	w.WriteXID(r.drawable)
	w.WriteXID(r.gc)
	w.WriteCARD16(r.width)  // totalWidth
	w.WriteCARD16(r.height) // totalHeight
	w.WriteCARD16(0)        // srcX
	w.WriteCARD16(0)        // srcY
	w.WriteCARD16(r.width)  // srcWidth
	w.WriteCARD16(r.height) // srcHeight
	w.WriteINT16(0)         // dstX
	w.WriteINT16(0)         // dstY
	w.WriteCARD8(r.depth)
	w.WriteCARD8(shmImageFormatZPixmapSysV)
	w.WriteBool(false) // sendEvent
	w.WriteCARD8(0)    // pad
	w.WriteCARD32(r.seg)
	w.WriteCARD32(0) // offset
	return nil
}

// TestShmAttachAndPutImage exercises the classic MIT-SHM SysV shared-memory
// path end to end: the server attaches the segment, reads a pixel with
// ShmPutImage, and the client verifies it through GetImage.
func TestShmAttachAndPutImage(t *testing.T) {
	display, err := base.ParseDisplay(os.Getenv("DISPLAY"))
	if err != nil {
		t.Skipf("cannot parse DISPLAY: %v", err)
	}
	network, _ := display.DialInfo()
	if network != "unix" {
		t.Skipf("MIT-SHM requires a local Unix socket, got %q", network)
	}

	c := connect(t)
	defer c.Close()
	if screen(c).RootDepth != 24 {
		t.Skipf("test image layout requires a 24-bit root depth, got %d", screen(c).RootDepth)
	}

	ext, err := c.QueryExtension("MIT-SHM")
	if err != nil {
		t.Fatalf("QueryExtension(MIT-SHM): %v", err)
	}
	if !ext.Present {
		t.Skip("MIT-SHM extension is not present")
	}

	reply, err := c.SendAndWait(shmQueryVersionRequest{major: ext.MajorOpcode})
	if err != nil {
		t.Fatalf("MIT-SHM QueryVersion: %v", err)
	}
	reply.ReadBytes(8) // reply header
	major, minor := reply.CARD16(), reply.CARD16()
	if major < 1 {
		t.Fatalf("MIT-SHM version %d.%d does not support ShmAttach", major, minor)
	}

	const imageSize = 4 // one 24-bit pixel in a 32-bit ZPixmap slot
	shmid, err := unix.SysvShmGet(unix.IPC_PRIVATE, imageSize, unix.IPC_CREAT|0600)
	if err != nil {
		t.Fatalf("shmget: %v", err)
	}
	defer func() { _, _ = unix.SysvShmCtl(shmid, unix.IPC_RMID, nil) }()

	image, err := unix.SysvShmAttach(shmid, 0, 0)
	if err != nil {
		t.Fatalf("shmat: %v", err)
	}
	defer func() { _ = unix.SysvShmDetach(image) }()
	// Equal components make the check independent of the server's image byte order.
	copy(image, []byte{0x5a, 0x5a, 0x5a, 0})

	seg := base.CARD32(c.NextResourceID())
	if err := c.CheckRequest(shmSysVAttachRequest{
		major: ext.MajorOpcode,
		seg:   seg,
		shmid: base.CARD32(shmid),
	}); err != nil {
		t.Fatalf("ShmAttach: %v", err)
	}
	defer func() {
		if err := c.CheckRequest(shmSysVDetachRequest{major: ext.MajorOpcode, seg: seg}); err != nil {
			t.Errorf("ShmDetach: %v", err)
		}
	}()

	pixmap := newPixmap(t, c, 1, 1)
	defer func() { _ = rpc.FreePixmap(c, pixmap) }()
	gc := newGC(t, c)
	defer func() { _ = rpc.FreeGC(c, gc) }()

	if err := c.CheckRequest(shmSysVPutImageRequest{
		major: ext.MajorOpcode, drawable: base.DRAWABLE(pixmap), gc: gc,
		width: 1, height: 1, depth: screen(c).RootDepth, seg: seg,
	}); err != nil {
		t.Fatalf("ShmPutImage: %v", err)
	}

	got, err := rpc.GetImage(c, request.ImageFormatZPixmap, base.DRAWABLE(pixmap),
		0, 0, 1, 1, 0xffffffff)
	if err != nil {
		t.Fatalf("GetImage after ShmPutImage: %v", err)
	}
	if len(got.Data) < 3 {
		t.Fatalf("GetImage returned only %d bytes, want at least 3", len(got.Data))
	}
	for i, b := range got.Data[:3] {
		if b != 0x5a {
			t.Fatalf("pixel component %d = %#02x, want 0x5a (data % x)", i, b, got.Data)
		}
	}
}
