package workflow

import (
	"bytes"
	"io"
)

// Writer acts on the ::add-mask:: and ::stop-commands:: lines of a log on
// their way to w. A line is the text after its last carriage return, as
// the page reads it. Writer holds back only the start of a line that may
// still be a command; every other byte goes on at once.
//
// An ::add-mask:: line is written with *** for its value, and mask is
// given the value before any later byte; when mask refuses it, a
// ::warning:: line says why.
type Writer struct {
	w      io.Writer
	stream *Stream
	mask   func(value string) error
	piece  []byte
	cr     bool
	mid    bool
}

// NewWriter writes to w, keeping the state of a ::stop-commands:: in
// stream, which outlives the Writer when one log is written by several.
func NewWriter(w io.Writer, stream *Stream, mask func(value string) error) *Writer {
	return &Writer{w: w, stream: stream, mask: mask}
}

// Write implements io.Writer.
func (w *Writer) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		var err error
		if p, err = w.step(p); err != nil {
			return n, err
		}
	}
	return n, nil
}

func (w *Writer) step(p []byte) ([]byte, error) {
	if w.mid {
		i := bytes.IndexAny(p, "\r\n")
		if i < 0 {
			return nil, w.put(p)
		}
		w.mid = false
		return p[i+1:], w.put(p[:i+1])
	}
	if w.cr {
		w.cr = false
		if p[0] == '\n' {
			return p[1:], w.end("\r\n")
		}
		return p, w.pass([]byte("\r"))
	}
	switch b := p[0]; {
	case b == '\n':
		return p[1:], w.end("\n")
	case b == '\r' && len(w.piece) >= 2:
		w.cr = true
		return p[1:], nil
	case len(w.piece) < 2 && b != ':', len(w.piece) >= MaxLine:
		w.mid = true
		return p, w.pass(nil)
	}
	w.piece = append(w.piece, p[0])
	return p[1:], nil
}

func (w *Writer) put(p []byte) error {
	_, err := w.w.Write(p)
	return err
}

func (w *Writer) pass(tail []byte) error {
	w.piece = append(w.piece, tail...)
	held := w.piece
	w.piece = w.piece[:0]
	if len(held) == 0 {
		return nil
	}
	return w.put(held)
}

func (w *Writer) end(term string) error {
	line := string(w.piece)
	w.piece = w.piece[:0]
	c, ok := w.stream.Next(line)
	if !ok || c.Name != "add-mask" {
		return w.put([]byte(line + term))
	}
	if err := w.put([]byte("::add-mask::***" + term)); err != nil {
		return err
	}
	if err := w.mask(c.Message); err != nil {
		return w.put([]byte("::warning::kipp: ::add-mask:: refused: " + err.Error() + term))
	}
	return nil
}

// Flush ends the line held, if any, as the last line of the log.
func (w *Writer) Flush() error {
	if w.cr {
		w.cr = false
		return w.end("\r")
	}
	if len(w.piece) >= 2 {
		return w.end("")
	}
	return w.pass(nil)
}
