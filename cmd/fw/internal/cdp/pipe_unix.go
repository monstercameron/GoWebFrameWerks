//go:build !windows

package cdp

import (
	"io"
	"os"
	"os/exec"
)

// pipeSupported reports whether --remote-debugging-pipe can be wired here.
const pipeSupported = true

// pipePair holds the four pipe ends of a --remote-debugging-pipe launch. The
// browser reads commands from fd 3 and writes replies to fd 4.
type pipePair struct {
	childIn, parentOut *os.File // parent writes parentOut; browser reads childIn (fd 3)
	parentIn, childOut *os.File // browser writes childOut (fd 4); parent reads parentIn
}

func newPipePair() (*pipePair, error) {
	r1, w1, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	r2, w2, err := os.Pipe()
	if err != nil {
		_ = r1.Close()
		_ = w1.Close()
		return nil, err
	}
	return &pipePair{childIn: r1, parentOut: w1, parentIn: r2, childOut: w2}, nil
}

// attach makes the child inherit fds 3 and 4.
func (p *pipePair) attach(cmd *exec.Cmd) {
	cmd.ExtraFiles = []*os.File{p.childIn, p.childOut}
}

// started closes the child's ends in this process once the child has them.
func (p *pipePair) started() {
	_ = p.childIn.Close()
	_ = p.childOut.Close()
}

// streams returns the parent's read and write ends.
func (p *pipePair) streams() (io.ReadCloser, io.WriteCloser) { return p.parentIn, p.parentOut }

// abort closes every end after a failed start.
func (p *pipePair) abort() {
	for _, f := range []*os.File{p.childIn, p.childOut, p.parentIn, p.parentOut} {
		_ = f.Close()
	}
}
