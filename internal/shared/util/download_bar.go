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

package util

import (
	"fmt"
	"io"
	"os"

	"github.com/schollz/progressbar/v3"
)

// progressEnv names the environment variable that, when it is not empty, keeps
// the bar when it is not drawn on a terminal, for a program that reads the
// percentage from stderr.
const progressEnv = "VFOX_PROGRESS"

// NewDownloadBar returns the progress bar of a download of size bytes, drawn on
// w. Nothing is drawn when w is a file or a pipe, unless VFOX_PROGRESS asks for
// it, and a non-empty NO_COLOR (https://no-color.org) takes the colour away.
func NewDownloadBar(w io.Writer, size int64, description string) *progressbar.ProgressBar {
	visible := true
	if f, ok := w.(*os.File); ok {
		visible = os.Getenv(progressEnv) != "" || IsTerminal(f)
	}
	// The tags of the coloured theme are printed as they are without color codes.
	color := os.Getenv("NO_COLOR") == ""
	saucer, saucerHead := "=", ">"
	if color {
		saucer, saucerHead = "[green]=[reset]", "[green]>[reset]"
	}
	return progressbar.NewOptions64(
		size,
		progressbar.OptionSetWriter(w),
		progressbar.OptionSetVisibility(visible),
		progressbar.OptionEnableColorCodes(color),
		progressbar.OptionShowBytes(true),
		progressbar.OptionFullWidth(),
		progressbar.OptionOnCompletion(func() {
			_, _ = fmt.Fprintln(w)
		}),
		progressbar.OptionSetDescription(description),
		progressbar.OptionSetTheme(progressbar.Theme{
			Saucer:        saucer,
			SaucerHead:    saucerHead,
			SaucerPadding: " ",
			BarStart:      "[",
			BarEnd:        "]",
		}),
	)
}
