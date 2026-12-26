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
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/pterm/pterm"
)

func TestLineConfirmAnswers(t *testing.T) {
	cases := []struct {
		name         string
		input        string
		defaultValue bool
		want         bool
		wantErr      error
	}{
		{"y", "y\n", false, true, nil},
		{"yes word", "Yes\n", false, true, nil},
		{"n", "n\n", true, false, nil},
		{"no word", "NO\n", true, false, nil},
		{"n without a line end", "n", true, false, nil},
		{"enter takes default yes", "\n", true, true, nil},
		{"enter takes default no", "\n", false, false, nil},
		{"invalid answer asks again", "maybe\ny\n", false, true, nil},
		{"end of input is no answer", "", true, false, ErrNoAnswer},
		{"invalid answer then end of input is no answer", "maybe", true, false, ErrNoAnswer},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := pterm.InteractiveConfirmPrinter{
				DefaultValue: tc.defaultValue,
				DefaultText:  "Please confirm",
				ConfirmText:  "Yes",
				RejectText:   "No",
				Delimiter:    ": ",
			}
			var out bytes.Buffer
			got, err := lineConfirm(strings.NewReader(tc.input), &out, p, "Install nodejs?")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("lineConfirm() error = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("lineConfirm() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLineConfirmReportsReadError(t *testing.T) {
	p := pterm.InteractiveConfirmPrinter{ConfirmText: "Yes", RejectText: "No", Delimiter: ": "}
	var out bytes.Buffer
	if _, err := lineConfirm(brokenReader{}, &out, p, "Install?"); err == nil {
		t.Fatal("lineConfirm() error = nil for a failing read, want an error")
	}
}

func TestLineConfirmShowsDefaultInUpperCase(t *testing.T) {
	p := pterm.InteractiveConfirmPrinter{ConfirmText: "Yes", RejectText: "No", Delimiter: ": "}
	var out bytes.Buffer
	if _, err := lineConfirm(strings.NewReader("\n"), &out, p, "Install nodejs?"); err != nil {
		t.Fatal(err)
	}
	if want := "Install nodejs? [y/N]: "; out.String() != want {
		t.Errorf("prompt = %q, want %q", out.String(), want)
	}

	p.DefaultValue = true
	out.Reset()
	if _, err := lineConfirm(strings.NewReader("\n"), &out, p, "Install nodejs?"); err != nil {
		t.Fatal(err)
	}
	if want := "Install nodejs? [Y/n]: "; out.String() != want {
		t.Errorf("prompt = %q, want %q", out.String(), want)
	}
}

func TestLineConfirmUsesDefaultTextWhenNoQuestion(t *testing.T) {
	p := pterm.InteractiveConfirmPrinter{DefaultText: "Please confirm", ConfirmText: "Yes", RejectText: "No", Delimiter: ": "}
	var out bytes.Buffer
	if _, err := lineConfirm(strings.NewReader("y\n"), &out, p, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "Please confirm ") {
		t.Errorf("prompt = %q, want the default text", out.String())
	}
}

func TestPromptConfirmOnALine(t *testing.T) {
	p := pterm.InteractiveConfirmPrinter{ConfirmText: "Yes", RejectText: "No", Delimiter: ": "}
	var out bytes.Buffer
	got, err := Prompt{Input: Line, In: strings.NewReader("y\n"), Out: &out}.Confirm(&p, "Install?")
	if err != nil || !got {
		t.Fatalf("Confirm() = %v, %v, want true", got, err)
	}
}

func TestPromptConfirmWithKeys(t *testing.T) {
	cases := []struct {
		name         string
		input        string
		defaultValue bool
		want         bool
		wantErr      error
	}{
		{"y", "y", false, true, nil},
		{"Y", "Y", false, true, nil},
		{"n after a stray key", "xn", true, false, nil},
		{"enter takes the default", "\r", true, true, nil},
		{"enter takes the default no", "\r", false, false, nil},
		{"ctrl-c is no answer", "\x03", true, false, ErrNoAnswer},
		{"ctrl-d is no answer", "\x04", true, false, ErrNoAnswer},
		{"end of input is no answer", "", true, false, ErrNoAnswer},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := pterm.InteractiveConfirmPrinter{DefaultValue: tc.defaultValue, ConfirmText: "Yes", RejectText: "No", Delimiter: ": "}
			var out bytes.Buffer
			got, err := Prompt{Input: RawKeys, In: strings.NewReader(tc.input), Out: &out}.Confirm(&p, "Install?")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Confirm() error = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("Confirm() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestShortAnswer(t *testing.T) {
	for _, tc := range []struct{ text, fallback, want string }{
		{"", "y", "y"},
		{"Yes", "n", "y"},
		{"No", "y", "n"},
	} {
		if got := shortAnswer(tc.text, tc.fallback); got != tc.want {
			t.Errorf("shortAnswer(%q, %q) = %q, want %q", tc.text, tc.fallback, got, tc.want)
		}
	}
}
