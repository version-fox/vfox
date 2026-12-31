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

package commands

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shared/util"
)

// outdatedStatus is what `vfox list --outdated` says about an installed version.
type outdatedStatus string

const (
	statusOutdated  outdatedStatus = "outdated"  // the request now resolves to a newer version
	statusNewer     outdatedStatus = "newer"     // only the latest version is newer
	statusUnchecked outdatedStatus = "unchecked" // vfox cannot tell, see Reason
	statusCurrent   outdatedStatus = "current"   // nothing newer is known
)

// checkedVersion is one version in use, as `vfox list --outdated` reports it.
type checkedVersion struct {
	SDK       string         `json:"sdk"`
	Installed string         `json:"installed"`
	Requested *string        `json:"requested"`
	Wanted    *string        `json:"wanted"`
	Latest    *string        `json:"latest"`
	Scope     string         `json:"scope"`
	Status    outdatedStatus `json:"status"`
	Reason    *string        `json:"reason"`
}

// listOutdated checks the versions in use of one SDK, or of all of them, and
// reports the ones that are behind.
func listOutdated(cmd *cli.Command) error {
	// What plugins print goes to stderr; the table and the JSON go to cmd.Writer.
	restore := redirectStdoutToStderr()
	defer restore()
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	name := cmd.Args().First()
	sdks, chain, err := sdksInUse(manager, name)
	if err != nil {
		return err
	}
	checked := []checkedVersion{}
	for _, s := range sdks {
		_, scope, version, ok := resolveInstalledToolConfig(chain, s, s.Metadata().Name)
		if !ok {
			continue
		}
		checked = append(checked, checkVersion(s, version, scope.String()))
	}

	nothingInUse := name != "" && len(checked) == 0
	if nothingInUse {
		_, _ = fmt.Fprintf(errWriter(cmd), "no version of %s is in effect here\n", name)
	}
	if cmd.Bool("json") {
		return writeJSON(cmd, struct {
			SDKs []checkedVersion `json:"sdks"`
		}{SDKs: notCurrent(checked)})
	}
	if nothingInUse {
		return nil
	}
	return renderOutdated(cmd.Writer, checked)
}

// sdksInUse returns the SDKs to check and the version files they are read from.
// A named SDK must exist, and the version files must be readable: saying that
// nothing is behind when they cannot be read would be wrong.
func sdksInUse(manager *internal.Manager, name string) ([]sdk.Sdk, env.VfoxTomlChain, error) {
	if name == "" {
		chain, err := loadToolChain(manager, env.Global, env.Session, env.Project)
		if err != nil {
			return nil, chain, err
		}
		sdks, err := manager.LoadAllSdkForCurrent()
		return sdks, chain, err
	}
	source, err := manager.LookupSdk(name)
	if err != nil {
		return nil, env.VfoxTomlChain{}, fmt.Errorf("%s not supported, error: %w", name, err)
	}
	chain, err := loadToolChainForSDK(manager, name, env.Global, env.Session, env.Project)
	if err != nil {
		return nil, chain, err
	}
	return []sdk.Sdk{source}, chain, nil
}

// errWriter is where messages for the user go: cmd.ErrWriter, or stderr when the
// run did not set one.
func errWriter(cmd *cli.Command) io.Writer {
	if cmd.ErrWriter != nil {
		return cmd.ErrWriter
	}
	return os.Stderr
}

// checkVersion works out whether one installed version is behind. It asks the plugin
// what the request in the receipt resolves to now and which versions there are, and
// installs nothing.
func checkVersion(s sdk.Sdk, version sdk.Version, scope string) checkedVersion {
	row := checkedVersion{SDK: s.Metadata().Name, Installed: string(version), Scope: scope, Status: statusCurrent}
	installation, err := s.Installation(version)
	if err != nil {
		return row.unchecked(err.Error())
	}
	if installation.Origin == sdk.OriginLinked {
		return row.unchecked("linked")
	}
	receipt := installation.Receipt
	if receipt == nil {
		return row.unchecked("no receipt")
	}
	if receipt.Requested == "" {
		// Written by `doctor --adopt`: the request was never recorded.
		return row.unchecked("no request recorded")
	}
	requested := receipt.Requested
	row.Requested = &requested
	if receipt.IsCopy() {
		return row.unchecked("copy")
	}

	// An exact pin (the request is the installed version) has no wanted version.
	if requested != "latest" && requested != string(version) {
		resolved, err := s.ResolveRequest(sdk.Version(requested), receipt.Options)
		if err != nil {
			return row.unchecked(hookReason(err))
		}
		row.Wanted = ptr(string(resolved))
	}
	latest, err := latestOf(s)
	if err != nil {
		return row.unchecked(hookReason(err))
	}
	row.Latest = latest
	if requested == "latest" {
		// install replaces latest before it calls PreInstall, so the wanted version
		// of a "latest" request is the latest one found above.
		row.Wanted = latest
	}
	return row.judge(string(version))
}

// latestOf is the version `vfox install <sdk>@latest` would pick: the plugin decides by
// the order it lists the versions in.
func latestOf(s sdk.Sdk) (*string, error) {
	available, err := s.Available([]string{})
	if err != nil {
		return nil, err
	}
	latest, ok := sdk.LatestAvailable(available)
	if !ok {
		return nil, errors.New("no available versions")
	}
	return ptr(string(latest)), nil
}

// judge sets the status of a row: outdated when the wanted version is newer, newer
// when only the latest version is, and current otherwise.
func (row checkedVersion) judge(installed string) checkedVersion {
	if row.Wanted != nil {
		newer, reason := newerThan(*row.Wanted, installed)
		if reason != "" {
			return row.unchecked(reason)
		}
		if newer {
			row.Status = statusOutdated
			return row
		}
	}
	if row.Latest != nil {
		newer, reason := newerThan(*row.Latest, installed)
		if reason != "" {
			return row.unchecked(reason)
		}
		if newer {
			row.Status = statusNewer
		}
	}
	return row
}

// unchecked marks the row as not checked, for the given reason.
func (row checkedVersion) unchecked(reason string) checkedVersion {
	row.Status = statusUnchecked
	row.Reason = &reason
	return row
}

// hookReason is the message of a hook that failed, without the Lua traceback that
// follows it. The debug log has both.
func hookReason(err error) string {
	logger.Debugf("Cannot check the version: %v\n", err)
	message, _, _ := strings.Cut(err.Error(), "\nstack traceback:")
	return message
}

// newerThan reports whether other is newer than installed. reason is set, and
// newer false, when the two cannot be ordered safely.
func newerThan(other, installed string) (newer bool, reason string) {
	if other == installed {
		return false, ""
	}
	otherSuffix, okOther := util.VersionSuffix(other)
	installedSuffix, okInstalled := util.VersionSuffix(installed)
	if !okOther || !okInstalled {
		return false, "names cannot be ordered"
	}
	if otherSuffix != installedSuffix {
		return false, "names differ after the numbers"
	}
	return util.CompareInstalled(other, installed) > 0, ""
}

// notCurrent keeps the rows that are not current, as an empty list rather than nil.
func notCurrent(checked []checkedVersion) []checkedVersion {
	rows := []checkedVersion{}
	for _, row := range checked {
		if row.Status != statusCurrent {
			rows = append(rows, row)
		}
	}
	return rows
}

// renderOutdated writes the rows that are not current as a table, then what was
// checked. Plain text only, as the table is also read by people who pipe it.
func renderOutdated(w io.Writer, checked []checkedVersion) error {
	var out strings.Builder
	rows := notCurrent(checked)
	if len(rows) > 0 {
		table := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(table, "SDK\tINSTALLED\tREQUESTED\tWANTED\tLATEST\tSCOPE\tSTATUS")
		for _, row := range rows {
			_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				cell(row.SDK), cell(row.Installed), cellPtr(row.Requested), cellPtr(row.Wanted),
				cellPtr(row.Latest), cell(row.Scope), statusCell(row))
		}
		if err := table.Flush(); err != nil {
			return err
		}
	}

	counts := make(map[outdatedStatus]int)
	for _, row := range checked {
		counts[row.Status]++
	}
	fmt.Fprintf(&out, "Checked %s in effect: %d outdated, %d newer, %d not checked, %d current.\n",
		plural(len(checked), "version"), counts[statusOutdated], counts[statusNewer],
		counts[statusUnchecked], counts[statusCurrent])
	_, err := io.WriteString(w, out.String())
	return err
}

// statusCell is the status column; an unchecked row says why.
func statusCell(row checkedVersion) string {
	if row.Status == statusUnchecked && row.Reason != nil {
		return cell(fmt.Sprintf("unchecked (%s)", *row.Reason))
	}
	return cell(string(row.Status))
}

// cell keeps a table cell on one line without control characters, so that a
// multi-line hook error does not break the table.
func cell(text string) string {
	return util.WithoutControls(strings.Join(strings.Fields(text), " "))
}

// cellPtr is cell for an optional value: "-" when there is none.
func cellPtr(value *string) string {
	if value == nil {
		return "-"
	}
	return cell(*value)
}

// ptr returns a pointer to a copy of s.
func ptr(s string) *string {
	return &s
}
