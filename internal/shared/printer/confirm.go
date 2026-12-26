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
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/pterm/pterm"
)

// ErrNoAnswer is the error of a confirmation that ended without an answer: Ctrl-C
// or Ctrl-D, or an input that ended. The result is then no.
var ErrNoAnswer = errors.New("no answer was given")

// Confirm asks a yes-or-no question with p, on the terminal of the process: see
// StdinPrompt. Its error is ErrNoAnswer when the question was left unanswered.
func Confirm(p *pterm.InteractiveConfirmPrinter, text string) (bool, error) {
	return StdinPrompt().Confirm(p, text)
}

// lineConfirm asks text and reads an answer line. The confirm or reject text, or
// its first letter, settles it; an empty line gives the default; an input that
// ends without an answer gives no and ErrNoAnswer.
func lineConfirm(in io.Reader, out io.Writer, p pterm.InteractiveConfirmPrinter, text string) (bool, error) {
	if text == "" {
		text = p.DefaultText
	}
	yes, no := shortAnswer(p.ConfirmText, "y"), shortAnswer(p.RejectText, "n")
	shownYes, shownNo := yes, no
	if p.DefaultValue {
		shownYes = strings.ToUpper(yes)
	} else {
		shownNo = strings.ToUpper(no)
	}

	input := bufio.NewReader(in)
	for {
		_, _ = fmt.Fprintf(out, "%s [%s/%s]%s", text, shownYes, shownNo, p.Delimiter)
		line, readErr := input.ReadString('\n')
		if readErr != nil && readErr != io.EOF {
			return false, fmt.Errorf("read answer: %w", readErr)
		}
		answer := strings.ToLower(strings.TrimSpace(line))
		switch answer {
		case "":
			if readErr == io.EOF {
				_, _ = fmt.Fprintln(out)
				return false, ErrNoAnswer
			}
			return p.DefaultValue, nil
		case yes, strings.ToLower(p.ConfirmText):
			return true, nil
		case no, strings.ToLower(p.RejectText):
			return false, nil
		}
		if readErr == io.EOF {
			return false, ErrNoAnswer
		}
	}
}

// shortAnswer returns the lower-case first letter of text, or fallback when text is empty.
func shortAnswer(text, fallback string) string {
	runes := []rune(strings.ToLower(text))
	if len(runes) == 0 {
		return fallback
	}
	return string(runes[0])
}
