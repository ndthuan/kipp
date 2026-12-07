package dispatch

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/mask"
	"github.com/ndthuan/kipp/internal/store"
	"github.com/ndthuan/kipp/internal/workflow"
)

type logCommands struct {
	mu   sync.Mutex
	logs map[string]*logCommand
}

type logCommand struct {
	stream workflow.Stream
	masks  []string
}

func newLogCommands() *logCommands {
	return &logCommands{logs: map[string]*logCommand{}}
}

func (c *logCommands) of(name string) *logCommand {
	if c == nil {
		return &logCommand{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	l := c.logs[name]
	if l == nil {
		l = &logCommand{}
		c.logs[name] = l
	}
	return l
}

func (c *logCommands) masks(name string) []string {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if l := c.logs[name]; l != nil {
		return slices.Clone(l.masks)
	}
	return nil
}

func (c *logCommands) add(l *logCommand, value string) {
	if c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
	}
	l.masks = append(l.masks, value)
}

func (e *buildEnv) masksOf(name string) []string {
	return append(slices.Clip(e.secrets), e.commands.masks(name)...)
}

type commandWriter struct {
	commands *workflow.Writer
	masked   *mask.Writer
}

func (e *buildEnv) commandWriter(name string, w io.Writer) *commandWriter {
	l := e.commands.of(name)
	masked := mask.NewWriter(w, e.masksOf(name))
	return &commandWriter{masked: masked, commands: workflow.NewWriter(masked, &l.stream, func(value string) error {
		if len(value) < config.MinSecret {
			return fmt.Errorf("a value to mask is at least %d characters: a shorter one would be masked out of ordinary words", config.MinSecret)
		}
		if err := masked.Flush(); err != nil {
			return err
		}
		masked.Add(value)
		e.commands.add(l, value)
		return nil
	})}
}

func (c *commandWriter) Write(p []byte) (int, error) { return c.commands.Write(p) }

func (c *commandWriter) flush() error {
	return errors.Join(c.commands.Flush(), c.masked.Flush())
}

func (d *Dispatcher) keepProblems(b *store.Build, stages []*config.Stage) error {
	for _, s := range stages {
		if s.Problems == nil {
			continue
		}
		data, err := json.Marshal(s.Problems)
		if err != nil {
			return err
		}
		p := d.LogPath(b.Job, b.Number, s.Name) + config.ProblemsSuffix
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			return err
		}
		f, err := OpenLog(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	return nil
}
