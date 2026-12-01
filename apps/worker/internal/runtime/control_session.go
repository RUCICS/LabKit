package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"sync"
	"time"

	"labkit.local/packages/go/evaluator"
)

// maxControlLine bounds how much of one stderr line is kept. Control
// messages are far shorter; a longer line is evaluator noise, and is
// dropped up to its newline so that reading never stalls the evaluator.
const maxControlLine = 64 << 10

func controlToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// controlSession connects one evaluator's control channel to the runner:
// it takes the evaluator's stderr as an io.Writer, splits it into lines,
// follows them with an evaluator.Control, writes replies to the evaluator's
// stdin and reports progress.
type controlSession struct {
	mu         sync.Mutex
	ctl        *evaluator.Control
	onProgress func(evaluator.Progress)
	abort      context.CancelCauseFunc
	hold       *exclusiveHold
	replies    io.WriteCloser
	partial    []byte
	skipping   bool
	err        error
}

// newControlSession follows one evaluator's channel. hold takes it through
// the exclusive section; nil grants every request at once.
func newControlSession(token string, onProgress func(evaluator.Progress), abort context.CancelCauseFunc, hold *exclusiveHold) *controlSession {
	if hold == nil {
		hold = &exclusiveHold{}
	}
	return &controlSession{
		ctl:        evaluator.NewControl(token, time.Now),
		onProgress: onProgress,
		abort:      abort,
		hold:       hold,
	}
}

func (s *controlSession) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		chunk := p
		if i >= 0 {
			chunk = p[:i]
		}
		if !s.skipping {
			if len(s.partial)+len(chunk) > maxControlLine {
				s.partial = s.partial[:0]
				s.skipping = true
			} else {
				s.partial = append(s.partial, chunk...)
			}
		}
		if i < 0 {
			break
		}
		if !s.skipping {
			s.line(bytes.TrimSuffix(s.partial, []byte("\r")))
		}
		s.partial = s.partial[:0]
		s.skipping = false
		p = p[i+1:]
	}
	return n, nil
}

// line handles one complete stderr line; s.mu is held.
func (s *controlSession) line(b []byte) {
	if s.err != nil {
		return
	}
	action, err := s.ctl.Line(b)
	if err != nil {
		s.err = err
		s.abort(err)
		return
	}
	switch action {
	case evaluator.ActionNone:
		return
	case evaluator.ActionAcquire:
		s.report()
		s.hold.acquire(s.granted)
		return
	case evaluator.ActionRelease:
		s.hold.release()
	}
	s.report()
}

// granted answers the pending acquire once the section is the evaluator's.
func (s *controlSession) granted() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return
	}
	s.ctl.Granted()
	s.reply(evaluator.GrantLine)
	s.report()
}

// reply writes to the evaluator's stdin without holding up stderr: the
// write completes once the pipe takes it, or fails once the evaluator has
// exited and the pipe is closed.
func (s *controlSession) reply(line string) {
	replies := s.replies
	go func() { _, _ = io.WriteString(replies, line) }()
}

func (s *controlSession) report() {
	if s.onProgress != nil {
		s.onProgress(s.ctl.Progress())
	}
}

// violation returns the protocol error that stopped the evaluation, if any.
func (s *controlSession) violation() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *controlSession) close() {
	if s.replies != nil {
		_ = s.replies.Close()
	}
}
