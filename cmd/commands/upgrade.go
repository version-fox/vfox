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
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/shared/util"
)

const (
	SelfUpgradeName         = "upgrade"
	maxReleaseResponseBytes = 1 << 20
	defaultGitHubAPIBase    = "https://api.github.com"

	checksumsFile = "checksums.txt"
	// The files of a release from firstBundledRelease on include a Sigstore bundle,
	// which is the signature that the release workflow makes for checksums.txt.
	checksumsBundleFile = checksumsFile + ".sigstore.json"
	firstBundledRelease = "1.0.10"
	// The certificate in the bundle names the workflow that signed, at the tag of
	// the release, and the service that vouched for it.
	releaseSignerIdentity = `^https://github[.]com/version-fox/vfox/[.]github/workflows/go-releaser[.]yml@refs/tags/v.+$`
	releaseSignerIssuer   = "https://token.actions.githubusercontent.com"
)

var releaseTagPattern = regexp.MustCompile(`^v[0-9.]+$`)

var Upgrade = &cli.Command{
	Name:   SelfUpgradeName,
	Usage:  "upgrade vfox to the latest version",
	Action: upgradeCmd,
}

func fetchLatestVersion(c *http.Client, github *config.GitHub) (string, error) {
	apiBase := strings.TrimSuffix(github.APIBase(), "/")
	releaseURL := apiBase + "/repos/version-fox/vfox/releases/latest"
	req, err := http.NewRequest(http.MethodGet, releaseURL, nil)
	if err != nil {
		return "", util.RedactError(err)
	}
	if token := os.Getenv("GITHUB_TOKEN"); token != "" && apiBase == defaultGitHubAPIBase {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", util.RedactError(err)
	}
	defer resp.Body.Close()

	if err = util.UnexpectedStatusError(resp, releaseURL); err != nil {
		return "", err
	}

	var release struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReleaseResponseBytes)).Decode(&release); err != nil {
		return "", err
	}
	if release.Tag == "" {
		return "", fmt.Errorf("latest release has no tag_name")
	}
	if !releaseTagPattern.MatchString(release.Tag) {
		return "", fmt.Errorf("invalid release tag %q", release.Tag)
	}
	return release.Tag, nil
}

// constructBinaryNameForPlatform mirrors the archive names and supported builds
// in .goreleaser.yaml. Go's arm build is published for GOARM=7.
func constructBinaryNameForPlatform(tagName, goos, goarch string) (string, error) {
	osType, extName := goos, "tar.gz"
	supported := false
	switch goos {
	case "linux":
		supported = goarch == "386" || goarch == "amd64" || goarch == "arm" || goarch == "arm64" || goarch == "loong64"
	case "darwin":
		osType = "macos"
		supported = goarch == "amd64" || goarch == "arm64"
	case "windows":
		extName = "zip"
		supported = goarch == "386" || goarch == "amd64" || goarch == "arm64"
	}
	if !supported {
		return "", fmt.Errorf("vfox has no prebuilt release archive for %s/%s", goos, goarch)
	}

	archType := goarch
	switch goarch {
	case "arm64":
		archType = "aarch64"
	case "amd64":
		archType = "x86_64"
	case "386":
		archType = "i386"
	case "arm":
		archType = "armv7"
	}
	return fmt.Sprintf("vfox_%s_%s_%s.%s", tagName[1:], osType, archType, extName), nil
}

func generateUrls(currVersion, tagName, goos, goarch string, github *config.GitHub) (string, string, error) {
	fileName, err := constructBinaryNameForPlatform(tagName, goos, goarch)
	if err != nil {
		return "", "", err
	}
	binURL := github.WebBase() + fmt.Sprintf("/version-fox/vfox/releases/download/%s/%s", tagName, fileName)
	diffURL := github.WebBase() + fmt.Sprintf("/version-fox/vfox/compare/%s...%s", currVersion, tagName)
	return binURL, diffURL, nil
}

func downloadFile(c *http.Client, filepath string, url string) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return util.RedactError(err)
	}
	util.KeepContentEncoding(req)
	resp, err := c.Do(req)
	if err != nil {
		return util.RedactError(err)
	}
	defer resp.Body.Close()

	if err = util.UnexpectedStatusError(resp, url); err != nil {
		return err
	}

	out, err := os.Create(filepath)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

var runUpgradeForPlatform = upgradeForPlatform

// fetchReleaseFile returns the content of a small file of a release.
func fetchReleaseFile(c *http.Client, url string) ([]byte, error) {
	resp, err := c.Get(url)
	if err != nil {
		return nil, util.RedactError(err)
	}
	defer resp.Body.Close()

	if err = util.UnexpectedStatusError(resp, url); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxReleaseResponseBytes))
}

// findChecksum returns the SHA-256 that checksums, the checksums.txt from url, lists for fileName.
// A "*" before the name marks binary mode, as sha256sum -b writes it.
func findChecksum(checksums []byte, url string, fileName string) (string, error) {
	scanner := bufio.NewScanner(bytes.NewReader(checksums))
	for scanner.Scan() {
		if fields := strings.Fields(scanner.Text()); len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == fileName {
			return fields[0], nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("no checksum for %s in %s", fileName, util.RedactSourceURL(url))
}

// verifyArchive compares the SHA-256 of the archive downloaded from archiveURL
// with the one in the checksums.txt published next to it, and then checks the
// signature of that checksums.txt.
func verifyArchive(c *http.Client, archivePath, archiveURL, tag string) error {
	releaseURL, fileName := path.Split(archiveURL)
	checksums, err := fetchReleaseFile(c, releaseURL+checksumsFile)
	if err != nil {
		return err
	}
	want, err := findChecksum(checksums, releaseURL+checksumsFile, fileName)
	if err != nil {
		return err
	}

	archive, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer func() { _ = archive.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, archive); err != nil {
		return err
	}
	if got := hex.EncodeToString(hash.Sum(nil)); !strings.EqualFold(got, want) {
		return fmt.Errorf("SHA-256 of %s is %s, but checksums.txt lists %s", fileName, got, want)
	}
	return verifySignature(c, filepath.Dir(archivePath), releaseURL, tag, checksums)
}

// verifySignature lets cosign check that the release workflow of vfox signed
// checksums, the checksums.txt of the release. It puts the files for cosign in dir.
func verifySignature(c *http.Client, dir, releaseURL, tag string, checksums []byte) error {
	// This vfox is newer than the releases without a bundle, so only a mirror that
	// wants to skip the signature check can call one of them the latest.
	if util.CompareVersion(strings.TrimPrefix(tag, "v"), firstBundledRelease) < 0 {
		return fmt.Errorf("%s is not signed: releases before v%s have no %s", tag, firstBundledRelease, checksumsBundleFile)
	}
	// A release without the bundle is refused even when there is no cosign to read it.
	bundle, err := fetchReleaseFile(c, releaseURL+checksumsBundleFile)
	if err != nil {
		return fmt.Errorf("no signature for %s: %w", checksumsFile, err)
	}

	cosign, err := exec.LookPath("cosign")
	if errors.Is(err, exec.ErrNotFound) {
		fmt.Printf("cosign is not on PATH, so the signature of %s was not checked.\n", checksumsFile)
		return nil
	}
	if err != nil {
		return err
	}

	checksumsPath := filepath.Join(dir, checksumsFile)
	if err := os.WriteFile(checksumsPath, checksums, 0644); err != nil {
		return err
	}
	bundlePath := filepath.Join(dir, checksumsBundleFile)
	if err := os.WriteFile(bundlePath, bundle, 0644); err != nil {
		return err
	}
	cmd, err := util.ProgramCommand(cosign, []string{
		"verify-blob", checksumsPath,
		"--bundle", bundlePath,
		"--certificate-identity-regexp", releaseSignerIdentity,
		"--certificate-oidc-issuer", releaseSignerIssuer,
	})
	if err != nil {
		return err
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		hint := ""
		if bytes.Contains(output, []byte("bundle does not contain cert")) {
			hint = "\nThis cosign is too old to read the signature: use 2.4.2 or later."
		}
		return fmt.Errorf("%s could not verify the signature of %s (%w):\n%s%s", cosign, checksumsFile, err, bytes.TrimSpace(output), hint)
	}
	fmt.Printf("cosign verified the signature of %s.\n", checksumsFile)
	return nil
}

func upgradeCmd(ctx context.Context, cmd *cli.Command) error {
	// upgrade replaces vfox itself and takes no argument. A command that was
	// not parsed has no arguments at all.
	if args := cmd.Args(); args != nil && args.Len() > 0 {
		return cli.Exit("usage: vfox upgrade", 1)
	}
	return runUpgradeForPlatform(runtime.GOOS, runtime.GOARCH, RequestPermission)
}

// Keep platform selection and permission checks explicit so unsupported
// platforms can be tested without attempting to elevate or replace the executable.
func upgradeForPlatform(goos, goarch string, requestPermission func() error) error {
	exePath, err := os.Executable()
	if err != nil {
		return cli.Exit("Failed to get executable path: "+err.Error(), 1)
	}
	// An MSIX-installed vfox lives in the read-only WindowsApps directory;
	// self-upgrading cannot replace the binary there.
	if runtime.GOOS == "windows" && strings.Contains(strings.ToLower(exePath), `\windowsapps\`) {
		return cli.Exit("vfox was installed as an MSIX package and cannot self-upgrade. Install a newer .msixbundle to upgrade.", 1)
	}
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()
	httpClient, err := manager.RuntimeEnvContext.HttpClient()
	if err != nil {
		return cli.Exit("Failed to create the HTTP client: "+err.Error(), 1)
	}

	currVersion := fmt.Sprintf("v%s", internal.RuntimeVersion)
	github := manager.RuntimeEnvContext.UserConfig.GitHub
	latestVersion, err := fetchLatestVersion(httpClient, github)
	if err != nil {
		return cli.Exit("Failed to fetch the latest version: "+err.Error(), 1)
	}
	fmt.Println("Current version: ", currVersion)
	fmt.Println("Latest available:", latestVersion)
	if currVersion == latestVersion {
		return cli.Exit("vfox is already up to date.", 0)
	}
	// A mirror or a cached "latest" answer can name a release older than the
	// running one. Installing it would silently downgrade vfox.
	if util.CompareVersion(currVersion, latestVersion) > 0 {
		return cli.Exit(fmt.Sprintf("vfox %s is newer than the latest release %s; not downgrading.", currVersion, latestVersion), 0)
	}
	binURL, diffURL, err := generateUrls(currVersion, latestVersion, goos, goarch, github)
	if err != nil {
		return cli.Exit(err.Error(), 1)
	}
	if err = requestPermission(); err != nil {
		return err
	}
	return installRelease(httpClient, exePath, binURL, diffURL, latestVersion)
}

// installRelease replaces the executable at exePath with the one of the
// latestVersion release.
func installRelease(httpClient *http.Client, exePath, binURL, diffURL, latestVersion string) error {
	exeDir, exeName := filepath.Split(exePath)
	tempFile := "vfox_latest.tar.gz"
	if runtime.GOOS == "windows" {
		tempFile = "vfox_latest.zip"
	}
	tempDir := filepath.Join(exeDir, "vfox_upgrade")
	tempFile = filepath.Join(tempDir, tempFile)

	// create tempDir if not exist
	if _, err := os.Stat(tempDir); os.IsNotExist(err) {
		if err := os.Mkdir(tempDir, 0755); err != nil {
			return cli.Exit("Failed to create directory: "+err.Error(), 1)
		}
	} else if err != nil {
		return cli.Exit("Error checking directory: "+err.Error(), 1)
	} else {
		fmt.Println("Directory already exists")
	}

	defer func() {
		if err := os.RemoveAll(tempDir); err != nil {
			fmt.Println("Error removing directory: ", err)
		}
	}()

	fmt.Println("Fetching", util.RedactSourceURL(binURL))

	if err := downloadFile(httpClient, tempFile, binURL); err != nil {
		return cli.Exit("Failed to download file: "+err.Error(), 1)
	}
	if err := verifyArchive(httpClient, tempFile, binURL, latestVersion); err != nil {
		return cli.Exit("Failed to verify file: "+err.Error(), 1)
	}
	decompressor := util.NewDecompressor(tempFile)
	if err := decompressor.Decompress(tempDir); err != nil {
		return cli.Exit("Failed to extract file: "+err.Error(), 1)
	}
	tempExePath := filepath.Join(tempDir, exeName)
	if _, err := os.Stat(tempExePath); err != nil {
		return cli.Exit("Failed to find valid executable: "+err.Error(), 1)
	}

	if runtime.GOOS == "windows" {
		backupExePath := filepath.Join(exeDir, "."+exeName)
		batchFile := filepath.Join(exeDir, ".upgrade.bat")
		if err := os.Rename(exePath, backupExePath); err != nil {
			return cli.Exit("Failed to backup: "+err.Error(), 1)
		}
		if err := os.Rename(tempExePath, exePath); err != nil {
			if restoreErr := os.Rename(backupExePath, exePath); restoreErr != nil {
				return cli.Exit(fmt.Sprintf("Failed to replace executable: %v; restoring it from %s also failed: %v", err, backupExePath, restoreErr), 1)
			}
			return cli.Exit("Failed to replace executable: "+err.Error(), 1)
		}
		batchContent := fmt.Sprintf(":Repeat\n"+
			"del \"%s\"\n"+
			"if exist \"%s\" goto Repeat\n"+
			"del \"%s\"", backupExePath, backupExePath, batchFile)
		if err := os.WriteFile(batchFile, []byte(batchContent), 0666); err != nil {
			return cli.Exit("Failed to clear: "+err.Error(), 1)
		}
		cmd := util.PowerShellCommand(upgradeBatchCommand(batchFile))
		if err := cmd.Start(); err != nil {
			return cli.Exit("Failed to launch shell: "+err.Error(), 1)
		}
	} else {
		if err := os.Rename(tempExePath, exePath); err != nil {
			return cli.Exit("Failed to replace executable: "+err.Error(), 1)
		}
		if err := os.Chmod(exePath, 0755); err != nil {
			return cli.Exit("Failed to make executable: "+err.Error(), 1)
		}
	}

	fmt.Printf("Updated to version: %s\nSee the diff at: %s\n", latestVersion, util.RedactSourceURL(diffURL))

	if runtime.GOOS == "windows" {
		fmt.Println("Press any key to continue...")
		var b = make([]byte, 1)
		_, _ = os.Stdin.Read(b)
	}
	return nil
}

// upgradeBatchCommand builds the PowerShell command line that launches the
// Windows post-upgrade cleanup batch file literally, even when its path holds
// ASCII or typographic single quotes.
func upgradeBatchCommand(batchFile string) string {
	return "& " + util.PowerShellQuote(batchFile)
}
