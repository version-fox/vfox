/*
 *    Copyright 2027 Han Li and contributors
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

package commands

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/urfave/cli/v3"

	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/util"
)

var Doctor = &cli.Command{
	Name:      "doctor",
	Usage:     "Check vfox and the installed SDKs for problems",
	ArgsUsage: "[<sdk>[@<version>]]",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:  "json",
			Usage: "Output the findings as JSON",
		},
		&cli.BoolFlag{
			Name:  "report",
			Usage: "Print the environment a bug report needs before the findings, without the home directory or the address of a proxy or mirror",
		},
		&cli.StringSliceFlag{
			Name:  "ignore",
			Usage: "Ignore a finding for this run, written like an entry of diagnostics.ignore: <finding-id>[:<sdk>[@<version>]] (repeatable)",
		},
		&cli.BoolFlag{
			Name:  "adopt",
			Usage: "Record the current state of versions installed before receipts existed, as the state to compare against later",
		},
	},
	ShellComplete: completeSdkArg(sdkArg{name: true, versions: true}),
	Action:        doctorCmd,
	Category:      CategorySDK,
}

// doctorReport is what `vfox doctor --json` prints. Error is why nothing could be
// checked; only --report prints a document then, for its environment.
type doctorReport struct {
	OK          bool               `json:"ok"`
	Environment *reportEnvironment `json:"environment,omitempty"`
	Error       string             `json:"error,omitempty"`
	Findings    []sdk.Finding      `json:"findings"`
}

func doctorCmd(ctx context.Context, cmd *cli.Command) error {
	if cmd.Args().Len() > 1 {
		return cli.Exit("usage: vfox doctor [<sdk>[@<version>]]", 1)
	}
	if cmd.Bool("report") && cmd.Bool("adopt") {
		return cli.Exit("--report and --adopt cannot be used together", 1)
	}
	if cmd.Bool("json") {
		// The JSON goes to cmd.Writer: what plugins print as they load and run goes
		// to stderr.
		restore := redirectStdoutToStderr()
		defer restore()
	}
	var redact *redactor
	// Every error of a report is redacted too: the reason a config does not load
	// names the file, for example.
	redacted := func(err error) error { return err }
	if cmd.Bool("report") {
		redact = newRedactor()
		redacted = func(err error) error { return errors.New(redact.text(err.Error())) }
	}
	manager, err := internal.NewSdkManager()
	if err != nil {
		return redacted(err)
	}
	defer manager.Close()
	if redact != nil {
		redact.addConfig(manager.RuntimeEnvContext.UserConfig)
		manager.RedactFindings = redact.text
	}

	name, version := splitDoctorSpec(cmd.Args().First())
	if name != "" && version != "" {
		if source, err := manager.LookupSdk(name); err == nil {
			version = manager.ResolveVersionName(name, source, version)
		}
	}
	if err := sdk.CheckPathElement("version", string(version)); err != nil {
		return redacted(err)
	}

	if cmd.Bool("adopt") {
		return doctorAdopt(cmd, manager, name, version)
	}

	inEffect := versionInEffect(manager)
	var legacyFindings []sdk.Finding
	required := versionRequired(manager, func(sdkName string, err error) {
		if version != "" || (name != "" && !strings.EqualFold(name, sdkName)) {
			return
		}
		var failure *sdk.LegacyFileError
		if !errors.As(err, &failure) {
			failure = &sdk.LegacyFileError{Filename: sdkName, Err: err}
		}
		finding := sdk.Finding{
			ID: sdk.FindingLegacyParseFailed, Severity: sdk.SeverityWarn, SDK: sdkName,
			Message: fmt.Sprintf("The plugin could not parse the project version file %q.", failure.Filename),
			Hints:   []string{"Fix the file's contents, or run vfox --debug doctor to see the plugin error."},
		}
		if reason := failure.RedactedReason(manager.RedactFindings); reason != "" {
			finding.Message = fmt.Sprintf("The plugin could not parse the project version file %q: %s.", failure.Filename, reason)
		}
		// The plugin is never asked to read a file that is not an ordinary one,
		// and a directory has no contents to fix.
		if errors.Is(err, sdk.ErrNotRegularFile) {
			finding.Message = fmt.Sprintf("The project version file %q is not an ordinary file, so the plugin cannot read it.", failure.Filename)
			finding.Hints = []string{"Replace it with an ordinary file, or remove it."}
		}
		legacyFindings = append(legacyFindings, finding)
	})
	findings, err := manager.Diagnose(name, version, inEffect, required)
	var environment *reportEnvironment
	if redact != nil {
		environment = collectEnvironment(manager, redact)
		if !cmd.Bool("json") {
			if err := environment.render(cmd.Writer); err != nil {
				return err
			}
		}
	}
	if err != nil {
		err = redacted(err)
		if redact != nil && cmd.Bool("json") {
			report := doctorReport{Environment: environment, Error: err.Error(), Findings: []sdk.Finding{}}
			if err := writeJSON(cmd, report); err != nil {
				return err
			}
		}
		return err
	}
	extraFindings := append(unreadableConfigFindings(manager), legacyFindings...)
	if len(extraFindings) > 0 {
		sdk.ApplyIgnore(extraFindings, manager.RuntimeEnvContext.UserConfig.Diagnostics.Ignores)
		findings = append(findings, extraFindings...)
		sdk.SortFindings(findings)
	}
	ignore := &config.Diagnostics{Ignore: cmd.StringSlice("ignore")}
	sdk.ApplyIgnore(findings, ignore.Ignores)
	if redact != nil {
		redact.findings(findings)
	}
	if cmd.Bool("json") {
		if err := writeJSON(cmd, doctorReport{OK: !hasErrors(findings), Environment: environment, Findings: nonNil(findings)}); err != nil {
			return err
		}
	} else if err := renderFindings(cmd.Writer, findings); err != nil {
		return err
	}
	if hasErrors(findings) {
		return cli.Exit("", 1)
	}
	return nil
}

// unreadableConfigFindings checks each version-file scope independently so one
// broken file never hides the others from `vfox doctor`.
func unreadableConfigFindings(manager *internal.Manager) []sdk.Finding {
	ctx := manager.RuntimeEnvContext
	if ctx == nil || ctx.PathMeta == nil {
		return nil
	}
	var findings []sdk.Finding
	seenPaths := make(map[string]bool, 3)
	var seenInfos []os.FileInfo
	for _, scope := range []env.UseScope{env.Global, env.Session, env.Project} {
		dir := configScopeDir(ctx, scope)
		if dir == "" {
			continue
		}
		dir = filepath.Clean(dir)
		if seenPaths[dir] {
			continue
		}
		if info, err := os.Stat(dir); err == nil {
			dup := false
			for _, prev := range seenInfos {
				if os.SameFile(prev, info) {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			seenInfos = append(seenInfos, info)
		}
		seenPaths[dir] = true

		if _, err := pathmeta.LoadConfig(dir); err != nil {
			absPath := dir
			var cfgErr *pathmeta.ConfigFileError
			if errors.As(err, &cfgErr) {
				absPath = cfgErr.Path
			}
			if abs, absErr := filepath.Abs(absPath); absErr == nil {
				absPath = abs
			}
			displayPath := util.WithoutControls(absPath)
			reason := configErrorReason(err)
			sep := "."
			if strings.HasSuffix(reason, "...") {
				sep = ""
			}
			findings = append(findings, sdk.Finding{
				ID:       sdk.FindingConfigUnreadable,
				Severity: sdk.SeverityError,
				Message:  fmt.Sprintf("The %s version file %s cannot be read: %s%s vfox env fails until it is fixed.", scope.String(), displayPath, reason, sep),
				Detail:   map[string]string{"scope": scope.String(), "path": absPath},
				Fix:      []string{configErrorFix(err, absPath, displayPath)},
			})
		}
	}
	return findings
}

func configScopeDir(ctx *env.RuntimeEnvContext, scope env.UseScope) string {
	switch scope {
	case env.Global:
		return ctx.PathMeta.User.Home
	case env.Session:
		return ctx.PathMeta.Working.SessionSdkDir
	case env.Project:
		return ctx.PathMeta.Working.Directory
	default:
		return ""
	}
}

func configErrorReason(err error) string {
	var cfgErr *pathmeta.ConfigFileError
	if errors.As(err, &cfgErr) {
		err = cfgErr.Err
	}
	text := err.Error()
	for _, prefix := range []string{"failed to parse vfox.toml: ", "failed to read vfox.toml: "} {
		text = strings.TrimPrefix(text, prefix)
	}
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, text)
	text = util.WithoutControls(text)
	text = strings.Join(strings.Fields(text), " ")
	text = strings.TrimSuffix(text, ".")
	const maxLen = 200
	runes := []rune(text)
	if len(runes) > maxLen {
		return string(runes[:maxLen]) + "..."
	}
	return text
}

func configErrorFix(err error, absPath, displayPath string) string {
	var parseErr toml.ParseError
	if errors.As(err, &parseErr) {
		if line := tomlErrorLine(parseErr, absPath); line > 0 {
			return fmt.Sprintf("correct line %d of %s", line, displayPath)
		}
	}
	if errors.Is(err, os.ErrPermission) {
		return fmt.Sprintf("check permissions of %s", displayPath)
	}
	return fmt.Sprintf("fix or remove %s", displayPath)
}

// tomlErrorLine returns the 1-based line number of the mistake reported by
// parseErr, or 0 when the line cannot be identified reliably.
func tomlErrorLine(parseErr toml.ParseError, absPath string) int {
	// BurntSushi/toml wraps Tools.UnmarshalTOML errors with the [tools] table
	// header line rather than the entry inside it, and hardcodes line 1 for
	// NUL-byte (UTF-16) errors regardless of which line holds the NUL byte.
	if strings.HasPrefix(parseErr.Message, "failed to unmarshal tool ") ||
		strings.Contains(parseErr.Message, "files cannot contain NULL bytes") {
		return 0
	}
	if parseErr.Message == "strings cannot contain newlines" {
		return tomlStringNewlineLine(parseErr, absPath)
	}
	// lexStringEscape at EOF hits lx.error -> errorPrevLine even though the
	// preceding byte is '\' rather than '\n', leaving Position.Line 1 too low.
	if parseErr.Message == "invalid escape in string '\\\x00'" {
		return parseErr.Position.Line + 1
	}
	line := parseErr.Position.Line
	if tomlErrorConsumedNewline(parseErr.Message) {
		line--
	}
	if line > 0 {
		return line
	}
	return 0
}

// tomlErrorConsumedNewline reports whether parseErr came from a BurntSushi/toml
// lexer state that consumed '\n' (incrementing Position.Line) before reporting
// the error without backing up or calling errorPrevLine.
func tomlErrorConsumedNewline(msg string) bool {
	switch {
	case msg == "invalid escape in string '\\\n'":
		return true
	case msg == `expected a digit but got '\n'`:
		return true
	case strings.HasSuffix(msg, `, but got '\n' instead`):
		return strings.Contains(msg, "to end table name") ||
			strings.Contains(msg, "end of table array name delimiter")
	case strings.HasSuffix(msg, `\n" instead`):
		return strings.Contains(msg, "hexadecimal digits after")
	default:
		return false
	}
}

// tomlStringNewlineLine resolves BurntSushi/toml's "strings cannot contain
// newlines" line number: the lexer calls errorPrevLine for both '\n' and '\r',
// which is right for LF but 1 too low for CRLF because '\r' does not advance
// lx.line.
func tomlStringNewlineLine(parseErr toml.ParseError, absPath string) int {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return 0
	}
	// Match BurntSushi/toml's UTF-8 BOM stripping so Position.Start lines up.
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	start := parseErr.Position.Start
	if start < 0 || start >= len(data) {
		return 0
	}
	switch data[start] {
	case '\r':
		return parseErr.Position.Line + 1
	case '\n':
		return parseErr.Position.Line
	default:
		return 0
	}
}

// splitDoctorSpec reads [<sdk>[@<version>]]. The version is returned as typed;
// see Manager.ResolveVersionName for what happens to a leading 'v'.
func splitDoctorSpec(spec string) (name string, version sdk.Version) {
	name, v, _ := strings.Cut(spec, "@")
	return strings.ToLower(name), sdk.Version(v)
}

func nonNil(findings []sdk.Finding) []sdk.Finding {
	if findings == nil {
		return []sdk.Finding{}
	}
	return findings
}

// hasErrors reports whether a finding the user has not silenced is an error.
func hasErrors(findings []sdk.Finding) bool {
	for _, f := range findings {
		if !f.Ignored && f.Severity == sdk.SeverityError {
			return true
		}
	}
	return false
}

// renderFindings writes the findings for a person to read.
func renderFindings(w io.Writer, findings []sdk.Finding) error {
	var errs, warns, infos, ignored int
	for _, f := range findings {
		switch {
		case f.Ignored:
			ignored++
		case f.Severity == sdk.SeverityError:
			errs++
		case f.Severity == sdk.SeverityWarn:
			warns++
		default:
			infos++
		}
	}
	if errs+warns+infos == 0 {
		if _, err := fmt.Fprintln(w, "No problems found."); err != nil {
			return err
		}
	} else {
		summary := fmt.Sprintf("Found %s, %s and %s.", plural(errs, "error"), plural(warns, "warning"), plural(infos, "notice"))
		if _, err := fmt.Fprintln(w, summary); err != nil {
			return err
		}
	}
	if ignored > 0 {
		if _, err := fmt.Fprintf(w, "%s ignored by diagnostics.ignore or --ignore.\n", plural(ignored, "finding")); err != nil {
			return err
		}
	}
	for _, f := range findings {
		subject := f.SDK
		if f.Version != "" {
			subject += "@" + f.Version
		}
		header := fmt.Sprintf("\n%-5s  %s", f.Severity, f.ID)
		if subject != "" {
			header += "  " + subject
		}
		if f.Ignored {
			header += "  (ignored)"
		}
		if _, err := fmt.Fprintln(w, header); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "       %s\n", f.Message); err != nil {
			return err
		}
		for _, hint := range f.Hints {
			if _, err := fmt.Fprintf(w, "       %s\n", hint); err != nil {
				return err
			}
		}
		for _, fix := range f.Fix {
			if _, err := fmt.Fprintf(w, "       fix: %s\n", fix); err != nil {
				return err
			}
		}
	}
	return nil
}

func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// doctorAdopt writes receipts for the versions that have none.
func doctorAdopt(cmd *cli.Command, manager *internal.Manager, name string, version sdk.Version) error {
	var sdks []sdk.Sdk
	if name != "" {
		source, err := manager.LookupSdk(name)
		if err != nil {
			return fmt.Errorf("%s not supported, error: %w", name, err)
		}
		sdks = append(sdks, source)
	} else {
		all, err := manager.LoadAllSdk()
		if err != nil {
			return err
		}
		sdks = all
	}

	written, failed := 0, 0
	for _, source := range sdks {
		versions := source.InstalledList()
		if version != "" {
			versions = []sdk.Version{version}
		}
		for _, v := range versions {
			label := fmt.Sprintf("%s@%s", strings.ToLower(source.Metadata().Name), v)
			adopted, err := source.Adopt(v)
			switch {
			case err != nil:
				failed++
				_, _ = fmt.Fprintf(cmd.ErrWriter, "Could not adopt %s: %v\n", label, err)
			case adopted:
				written++
				_, _ = fmt.Fprintf(cmd.Writer, "Adopted %s\n", label)
			}
		}
	}
	_, _ = fmt.Fprintf(cmd.Writer, "%s written.\n", plural(written, "receipt"))
	if failed > 0 {
		return cli.Exit("", 1)
	}
	return nil
}
