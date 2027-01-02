// Copyright 2027 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package process

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/version-fox/vfox/internal/shared/util"
)

// killGrace is how long run waits, once it has killed the process, for it to end
// and for the rest of its output. A process that is no longer part of the tree can
// hold the pipes open for as long as it likes.
const killGrace = 2 * time.Second

type result struct {
	code           *int   // nil when the process was killed
	signal         string // empty when no signal ended it, and always on Windows
	timedOut       bool
	stdout, stderr string
}

// stopError is a reason for the hook to stop, not a result of the program.
type stopError struct{ err error }

func (e *stopError) Error() string { return e.err.Error() }

// run starts the program and waits for it. An error that is not a *stopError says
// why the program could not be started. ctx may be nil.
func (c *command) run(ctx context.Context, inherit io.Writer) (*result, error) {
	var canceled <-chan struct{}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, &stopError{err}
		}
		canceled = ctx.Done()
	}
	cmd, err := c.prepare()
	if err != nil {
		return nil, err
	}
	streams := &streams{}
	defer streams.stop()
	stdout, stderr, err := c.connect(cmd, streams, inherit)
	if err != nil {
		return nil, err
	}

	// Only a timeout needs the group: a program in a group of its own gets no
	// Ctrl+C from the terminal and cannot read from it.
	tree, err := newTree(cmd, c.timeout > 0)
	if err != nil {
		return nil, err
	}
	defer tree.close()
	if err := tree.start(cmd); err != nil {
		return nil, err
	}
	copied := streams.copy()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	var timeout, grace <-chan time.Time
	if c.timeout > 0 {
		timer := time.NewTimer(c.timeout)
		defer timer.Stop()
		timeout = timer.C
	}
	var stop, waitErr error
	r := &result{}
	finished, killed := false, false
	kill := func() {
		killed = !finished
		timeout, canceled = nil, nil
		tree.kill()
		grace = time.After(killGrace)
	}
	// Not cmd.WaitDelay: it counts from the exit of the program, so it would cut
	// off what a process the program left behind still writes before the timeout.
	for exited != nil || copied != nil {
		select {
		case waitErr = <-exited:
			finished, exited = true, nil
		case <-copied:
			copied = nil
		case <-timeout:
			r.timedOut = true
			kill()
		case <-canceled:
			stop = ctx.Err()
			kill()
		case sig := <-tree.signals:
			tree.die(sig)
			stop = fmt.Errorf("interrupted by signal: %s", sig)
			kill()
		case <-grace:
			exited, copied = nil, nil
		}
	}
	streams.stop()
	if stop == nil {
		stop = streams.inheritError()
	}
	if stop != nil {
		return nil, &stopError{stop}
	}
	if finished {
		if cmd.ProcessState == nil {
			return nil, fmt.Errorf("wait for %s: %w", cmd.Path, waitErr)
		}
		r.signal = signalName(cmd.ProcessState)
		if r.signal == "" && !killed {
			code := cmd.ProcessState.ExitCode()
			r.code = &code
		}
	}
	r.stdout, r.stderr = stdout.String(), stderr.String()
	return r, nil
}

// prepare resolves the environment, the directory and the program.
func (c *command) prepare() (*exec.Cmd, error) {
	dir := c.cwd
	if dir != "" {
		info, err := os.Stat(dir)
		if err != nil {
			return nil, fmt.Errorf("cwd: %w", err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("cwd: %s is not a directory", dir)
		}
		if dir, err = absoluteIn("", dir); err != nil {
			return nil, fmt.Errorf("cwd: %w", err)
		}
	}
	environ := mergeEnv(os.Environ(), c.env)
	if _, set := c.env["PWD"]; dir != "" && !set && runtime.GOOS != "windows" {
		// os/exec does this too, but only when it is given no environment.
		pwd := filepath.Clean(dir)
		environ = mergeEnv(environ, map[string]*string{"PWD": &pwd})
	}
	path, err := findProgram(c.program, dir, lookupEnv(environ, "PATH"), lookupEnv(environ, "PATHEXT"))
	if err != nil {
		return nil, err
	}
	cmd, err := util.ProgramCommand(path, c.args)
	if err != nil {
		return nil, err
	}
	cmd.Dir, cmd.Env = dir, environ
	if c.stdinInherit {
		cmd.Stdin = os.Stdin
	}
	return cmd, nil
}

// connect sets the output streams of cmd and returns the buffers for what it captures.
func (c *command) connect(cmd *exec.Cmd, s *streams, inherit io.Writer) (stdout, stderr *bytes.Buffer, err error) {
	stdout, stderr = &bytes.Buffer{}, &bytes.Buffer{}
	var shared *os.File // the one stream that inherit stands for in both options
	open := func(mode string, buffer *bytes.Buffer, own *os.File) (*os.File, error) {
		switch mode {
		case streamCapture:
			return s.pipe(buffer, false)
		case streamInherit:
			if inherit == nil {
				return own, nil
			}
			if file, ok := inherit.(*os.File); ok {
				return file, nil
			}
			if shared == nil {
				var err error
				if shared, err = s.pipe(inherit, true); err != nil {
					return nil, err
				}
			}
			return shared, nil
		default:
			return nil, nil
		}
	}
	out, err := open(c.stdout, stdout, os.Stdout)
	if err != nil {
		return nil, nil, err
	}
	errOut := out
	if c.stderr != streamStdout {
		if errOut, err = open(c.stderr, stderr, os.Stderr); err != nil {
			return nil, nil, err
		}
	}
	// A nil *os.File in the interface would not be the nil that means "discard".
	if out != nil {
		cmd.Stdout = out
	}
	if errOut != nil {
		cmd.Stderr = errOut
	}
	return stdout, stderr, nil
}

// streams are the pipes between the program and vfox. os/exec would make them
// too, but its Wait then does not tell the end of the program from the end of the
// output.
type streams struct {
	readers, children []*os.File
	outputs           []*output
}

func (s *streams) pipe(w io.Writer, inherited bool) (*os.File, error) {
	reader, child, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	s.readers = append(s.readers, reader)
	s.children = append(s.children, child)
	s.outputs = append(s.outputs, &output{w: w, inherited: inherited})
	return child, nil
}

// copy reads the pipes of a started program. The channel is closed when all of
// them have ended, which is when the last process that has them open is gone.
func (s *streams) copy() <-chan struct{} {
	s.closeChildren()
	var readers sync.WaitGroup
	for i, reader := range s.readers {
		readers.Add(1)
		go func() {
			defer readers.Done()
			_, _ = io.Copy(s.outputs[i], reader) // output keeps the error that matters
		}()
	}
	copied := make(chan struct{})
	go func() {
		readers.Wait()
		close(copied)
	}()
	return copied
}

func (s *streams) closeChildren() {
	for _, child := range s.children {
		_ = child.Close()
	}
	s.children = nil
}

// stop ends the copying, after which the writers belong to the caller again.
func (s *streams) stop() {
	s.closeChildren()
	for _, out := range s.outputs {
		out.close()
	}
	for _, reader := range s.readers {
		// Not waited for: on Windows, closing a pipe that is being read can block
		// until the read ends.
		go func() { _ = reader.Close() }()
	}
	s.readers = nil
}

func (s *streams) inheritError() error {
	for _, out := range s.outputs {
		if out.inherited && out.err != nil {
			return fmt.Errorf("write diagnostics: %w", out.err)
		}
	}
	return nil
}

// output passes on what a pipe delivers until it is closed or fails. It goes on
// reading after that, so that the program is not held up.
type output struct {
	mu        sync.Mutex
	w         io.Writer
	inherited bool
	closed    bool
	err       error
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.closed && o.err == nil {
		_, o.err = o.w.Write(p)
	}
	return len(p), nil
}

func (o *output) close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
}

// mergeEnv returns environ with the changes made; nil removes a variable. Names
// are compared by envKey, but the program gets them as changes spells them.
func mergeEnv(environ []string, changes map[string]*string) []string {
	changed := make(map[string]bool, len(changes))
	for name := range changes {
		changed[envKey(name)] = true
	}
	merged := make([]string, 0, len(environ)+len(changes))
	for _, entry := range environ {
		if !changed[envKey(envName(entry))] {
			merged = append(merged, entry)
		}
	}
	added := make([]string, 0, len(changes))
	for name, value := range changes {
		if value != nil {
			added = append(added, name+"="+*value)
		}
	}
	slices.Sort(added)
	return append(merged, added...)
}

func lookupEnv(environ []string, name string) string {
	for _, entry := range slices.Backward(environ) { // the last one counts
		if key := envName(entry); envKey(key) == name {
			return strings.TrimPrefix(entry[len(key):], "=")
		}
	}
	return ""
}

// envName is the name in an entry. On Windows it can start with "=", as in "=C:=C:\dir".
func envName(entry string) string {
	if entry == "" {
		return ""
	}
	if i := strings.Index(entry[1:], "="); i >= 0 {
		return entry[:i+1]
	}
	return entry
}
