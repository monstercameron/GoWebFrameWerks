//go:build windows

package cdp

import (
	"errors"
	"io"
	"os/exec"
)

// pipeSupported is false on Windows: os/exec cannot hand a child extra file
// descriptors, so Windows uses --remote-debugging-port=0 on loopback instead.
const pipeSupported = false

// pipePair is unused on Windows; the type keeps the launch code portable.
type pipePair struct{}

func newPipePair() (*pipePair, error) {
	return nil, errors.New("remote debugging pipe is not supported on Windows")
}

func (p *pipePair) attach(cmd *exec.Cmd)                     {}
func (p *pipePair) started()                                 {}
func (p *pipePair) streams() (io.ReadCloser, io.WriteCloser) { return nil, nil }
func (p *pipePair) abort()                                   {}
