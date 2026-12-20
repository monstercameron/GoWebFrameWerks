package cdp

import (
	"bufio"
	"errors"
	"io"
	"sync"
)

// pipeTransport speaks the --remote-debugging-pipe framing: one JSON message
// per NUL-terminated record, read from the browser's fd 4 and written to its fd 3.
type pipeTransport struct {
	r   *bufio.Reader
	rc  io.Closer
	w   io.WriteCloser
	max int

	wmu    sync.Mutex
	closed bool
}

var _ transport = (*pipeTransport)(nil)

func newPipeTransport(r io.ReadCloser, w io.WriteCloser, maxMessage int) *pipeTransport {
	if maxMessage <= 0 {
		maxMessage = DefaultMaxMessageBytes
	}
	return &pipeTransport{r: bufio.NewReaderSize(r, 64<<10), rc: r, w: w, max: maxMessage}
}

// ReadMessage returns the next record without its NUL terminator.
func (p *pipeTransport) ReadMessage() ([]byte, error) {
	var msg []byte
	for {
		chunk, err := p.r.ReadSlice(0)
		switch {
		case err == nil:
			if len(msg)+len(chunk)-1 > p.max {
				return nil, errMessageTooLarge
			}
			msg = append(msg, chunk[:len(chunk)-1]...)
			return msg, nil
		case errors.Is(err, bufio.ErrBufferFull):
			if len(msg)+len(chunk) > p.max {
				return nil, errMessageTooLarge
			}
			msg = append(msg, chunk...)
		default:
			return nil, err
		}
	}
}

// WriteMessage sends msg followed by a NUL byte.
func (p *pipeTransport) WriteMessage(msg []byte) error {
	buf := make([]byte, 0, len(msg)+1)
	buf = append(buf, msg...)
	buf = append(buf, 0)
	p.wmu.Lock()
	defer p.wmu.Unlock()
	if p.closed {
		return io.ErrClosedPipe
	}
	_, err := p.w.Write(buf)
	return err
}

// Close closes both ends of the pipe.
func (p *pipeTransport) Close() error {
	p.wmu.Lock()
	p.closed = true
	p.wmu.Unlock()
	err := p.w.Close()
	if rerr := p.rc.Close(); err == nil {
		err = rerr
	}
	return err
}
