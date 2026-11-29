/*
 *    Copyright 2026 Han Li and contributors
 *
 *    Licensed under the Apache License, Version 2.0 (the "License");
 *    you may not use this file except in compliance with the License.
 *    You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *    Unless required by applicable law or agreed to in writing, software
 *    distributed under the License is distributed on an "AS IS" BASIS,
 *    WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *    See the License for the specific language governing permissions and
 *    limitations under the License.
 */

package printer

import (
	"io"
	"sync"
	"time"

	"github.com/pterm/pterm"
)

// Spinner draws the same line as pterm.DefaultSpinner, but its text can be
// changed while it runs. pterm's SpinnerPrinter (v0.12.79) reads Text,
// IsActive and the current frame in its own goroutine with no lock, so
// UpdateText and Stop from the caller are data races (#853).
type Spinner struct {
	writer   io.Writer
	sequence []string
	delay    time.Duration
	started  time.Time

	mu    sync.Mutex
	text  string
	frame string

	stop chan struct{}
	done chan struct{}
	once sync.Once
}

// StartSpinner starts drawing text, with the given frames, to w.
func StartSpinner(w io.Writer, text string, sequence ...string) *Spinner {
	if len(sequence) == 0 {
		sequence = pterm.DefaultSpinner.Sequence
	}
	s := &Spinner{
		writer:   w,
		sequence: sequence,
		delay:    pterm.DefaultSpinner.Delay,
		started:  time.Now(),
		text:     text,
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	if pterm.RawOutput {
		pterm.Fprintln(w, text)
	}
	go s.run()
	return s
}

func (s *Spinner) run() {
	defer close(s.done)
	if pterm.RawOutput {
		<-s.stop
		return
	}
	ticker := time.NewTicker(s.delay)
	defer ticker.Stop()
	for i := 0; ; i++ {
		s.mu.Lock()
		s.frame = s.sequence[i%len(s.sequence)]
		s.draw()
		s.mu.Unlock()
		select {
		case <-s.stop:
			return
		case <-ticker.C:
		}
	}
}

// draw writes the line. The caller holds s.mu.
func (s *Spinner) draw() {
	spinner := pterm.DefaultSpinner
	timer := " (" + time.Since(s.started).Round(spinner.TimerRoundingFactor).String() + ")"
	pterm.Fprinto(s.writer, spinner.Style.Sprint(s.frame)+" "+spinner.MessageStyle.Sprint(s.text)+spinner.TimerStyle.Sprint(timer))
}

// UpdateText replaces the text and redraws the line at once.
func (s *Spinner) UpdateText(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.text = text
	if pterm.RawOutput {
		pterm.Fprintln(s.writer, text)
		return
	}
	s.draw()
}

// Stop ends the animation, leaving the last line in place, and returns once
// nothing more will be written. It can be called more than once.
func (s *Spinner) Stop() {
	s.once.Do(func() {
		close(s.stop)
		<-s.done
		pterm.Fprintln(s.writer)
	})
}
