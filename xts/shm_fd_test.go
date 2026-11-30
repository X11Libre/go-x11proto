//go:build unix

package xts

import (
	"os"
	"testing"

	"github.com/X11Libre/go-x11proto/proto/base"
	"github.com/X11Libre/go-x11proto/proto/core/request"
	"github.com/X11Libre/go-x11proto/proto/rpc"
)

const (
	shmMinorQueryVersion  = 0
	shmMinorAttachFD      = 6
	shmMinorDetach        = 2
	shmMinorPutImage      = 3
	shmImageFormatZPixmap = 2
)

type shmQueryVersionRequest struct {
	major base.CARD8
}

func (r shmQueryVersionRequest) WriteInto(w *base.RequestWriter) error {
	w.SetExtOpcode(r.major, shmMinorQueryVersion)
	return nil
}

type shmAttachFDRequest struct {
	major base.CARD8
	seg   base.CARD32
}

func (r shmAttachFDRequest) WriteInto(w *base.RequestWriter) error {
	w.SetExtOpcode(r.major, shmMinorAttachFD)
	w.WriteCARD32(r.seg)
	w.WriteBool(false) // read/write mapping
	return nil
}

type shmDetachRequest struct {
	major base.CARD8
	seg   base.CARD32
}

func (r shmDetachRequest) WriteInto(w *base.RequestWriter) error {
	w.SetExtOpcode(r.major, shmMinorDetach)
	w.WriteCARD32(r.seg)
	return nil
}

type shmPutImageRequest struct {
	major    base.CARD8
	drawable base.DRAWABLE
	gc       base.GC
	width    base.CARD16
	height   base.CARD16
	depth    base.CARD8
	seg      base.CARD32
}

func (r shmPutImageRequest) WriteInto(w *base.RequestWriter) error {
	w.SetExtOpcode(r.major, shmMinorPutImage)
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
	w.WriteCARD8(shmImageFormatZPixmap)
	w.WriteBool(false) // sendEvent
	w.WriteCARD8(0)    // pad
	w.WriteCARD32(r.seg)
	w.WriteCARD32(0) // offset
	return nil
}

func TestShmAttachFDAndPutImage(t *testing.T) {
	display, err := base.ParseDisplay(os.Getenv("DISPLAY"))
	if err != nil {
		t.Skipf("cannot parse DISPLAY: %v", err)
	}
	network, _ := display.DialInfo()
	if network != "unix" {
		t.Skipf("MIT-SHM FD passing requires a local Unix socket, got %q", network)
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
	if major < 1 || (major == 1 && minor < 2) {
		t.Skipf("MIT-SHM %d.%d does not support FD passing", major, minor)
	}

	const imageSize = 4 // one 24-bit pixel in a 32-bit ZPixmap slot
	file, err := os.CreateTemp(t.TempDir(), "x11-shm-fd-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := file.Truncate(imageSize); err != nil {
		t.Fatal(err)
	}
	// Equal colour components make the check independent of image byte order.
	if _, err := file.WriteAt([]byte{0x5a, 0x5a, 0x5a, 0}, 0); err != nil {
		t.Fatal(err)
	}

	seg := base.CARD32(c.NextResourceID())
	attach := base.RequestWithFDs{
		Request: shmAttachFDRequest{major: ext.MajorOpcode, seg: seg},
		FDs:     []int{int(file.Fd())},
	}
	if err := c.CheckRequest(attach); err != nil {
		t.Fatalf("ShmAttachFd: %v", err)
	}
	defer func() {
		_ = c.CheckRequest(shmDetachRequest{major: ext.MajorOpcode, seg: seg})
	}()

	pixmap := newPixmap(t, c, 1, 1)
	defer func() { _ = rpc.FreePixmap(c, pixmap) }()
	gc := newGC(t, c)
	defer func() { _ = rpc.FreeGC(c, gc) }()

	if err := c.CheckRequest(shmPutImageRequest{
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
