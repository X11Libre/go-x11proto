package base

import "errors"

// Request Interface
type Request interface {
	WriteInto(*RequestWriter) error
}

// RequestWithFDs associates Unix file descriptors with one X11 request.
// The descriptors are sent together with the request bytes using SCM_RIGHTS.
// The caller retains ownership and must keep them open until the sending method returns.
type RequestWithFDs struct {
	Request
	FDs []int
}

// FileDescriptors returns the descriptors associated with this request.
func (r RequestWithFDs) FileDescriptors() []int {
	return r.FDs
}

// WriteInto delegates request encoding to the wrapped request.
func (r RequestWithFDs) WriteInto(w *RequestWriter) error {
	if r.Request == nil {
		return errors.New("RequestWithFDs: nil request")
	}
	return r.Request.WriteInto(w)
}
