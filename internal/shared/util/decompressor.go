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
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/bodgit/sevenzip"
	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"

	"github.com/version-fox/vfox/internal/shared/logger"
)

type Decompressor interface {
	Decompress(dest string) error
}

// DecompressOption changes how NewDecompressor extracts.
type DecompressOption func(*entryTimes)

// KeepModTimes gives files and directories the modification time the archive
// stores for them, as tar -x does, instead of the time of the extraction.
func KeepModTimes(t *entryTimes) { t.keep = true }

// entryTimes sets the modification times of extracted entries. A time that
// cannot be set does not fail the extraction.
type entryTimes struct {
	keep bool
	dirs []dirTime
}

type dirTime struct {
	path    string
	modTime time.Time
}

func (t *entryTimes) restoreFile(path string, modTime time.Time) {
	if !t.keep || modTime.IsZero() {
		return
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		logger.Debugf("Failed to set the modification time of %s: %v\n", path, err)
	}
}

// addDir remembers the time of a directory for restoreDirs, because every entry
// written into the directory changes it.
func (t *entryTimes) addDir(path string, modTime time.Time) {
	t.dirs = append(t.dirs, dirTime{path, modTime})
}

// restoreDirs runs once every entry is in place. It leaves dest alone, whose
// entry is the root folder that was removed, and a directory that a later entry
// replaced with a link.
func (t *entryTimes) restoreDirs(dest string) {
	for _, d := range t.dirs {
		if filepath.Clean(d.path) == filepath.Clean(dest) {
			continue
		}
		if fi, err := os.Lstat(d.path); err == nil && fi.IsDir() {
			t.restoreFile(d.path, d.modTime)
		}
	}
}

type symlink struct {
	oldname, newname string
}

// hardlink is a tar hard link entry: newname is another name for oldname, a
// file that the archive lists before it.
type hardlink struct {
	oldname, newname string
}

// createHardLinks creates the hard links of a tar archive in dest. It runs
// last, after the symlinks, because a hard link may name a symlink as well as
// a file. The links are made through an os.Root, which refuses a name or a
// target that leaves dest through one of those symlinks. The files that
// setAside moved for the links are removed once the links are made.
func createHardLinks(dest string, links []hardlink, asides []string) error {
	if err := linkAll(dest, links); err != nil {
		return err
	}
	for _, aside := range asides {
		if err := os.Remove(aside); err != nil {
			return err
		}
	}
	return nil
}

func linkAll(dest string, links []hardlink) error {
	if len(links) == 0 {
		return nil
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, l := range links {
		oldname, err := filepath.Rel(dest, l.oldname)
		if err != nil {
			return err
		}
		newname, err := filepath.Rel(dest, l.newname)
		if err != nil {
			return err
		}
		if err := root.MkdirAll(filepath.Dir(newname), 0755); err != nil {
			return err
		}
		// Like GNU tar, skip a hard link to itself, which tar writes when it
		// is given a file twice, and replace any other file of that name.
		if existing, err := root.Lstat(newname); err == nil {
			if target, err := root.Lstat(oldname); err == nil && os.SameFile(target, existing) {
				continue
			}
			if err := root.Remove(newname); err != nil {
				return err
			}
		}
		if err := root.Link(oldname, newname); err != nil {
			return err
		}
	}
	return nil
}

// setAside keeps the content that earlier hard links point to when a later
// entry replaces their target file, as GNU tar does: it moves the file at
// target to a new name and points those links there. createHardLinks makes
// the links and then removes the file.
func setAside(target string, links []hardlink, asides []string) ([]string, error) {
	toTarget := func(l hardlink) bool { return l.oldname == target }
	if !slices.ContainsFunc(links, toTarget) {
		return asides, nil
	}
	if _, err := os.Lstat(target); err != nil {
		return asides, nil
	}
	aside := fmt.Sprintf("%s.vfox%d", target, len(asides))
	if err := os.Rename(target, aside); err != nil {
		return nil, err
	}
	for i := range links {
		if toTarget(links[i]) {
			links[i].oldname = aside
		}
	}
	return append(asides, aside), nil
}

// tarEntryTarget returns where the gzip, xz and bzip2 tar extractors put the
// entry or hard link target name: in dest, without rootFolder, the folder that
// holds every entry of the archive (findRootFolderInTar), if there is one.
func tarEntryTarget(dest, name, rootFolder string) (string, error) {
	// Split the file name into a slice
	parts := strings.Split(name, "/")
	if len(parts) > 1 && rootFolder != "" && parts[0] == rootFolder {
		// Remove the root folder
		parts = parts[1:]
	}
	// Join the remaining elements to get the new file name
	target := filepath.Join(dest, strings.Join(parts, "/"))
	if err := ensureWithinDest(dest, target); err != nil {
		return "", err
	}
	return target, nil
}

type GzipTarDecompressor struct {
	entryTimes
	src string
}

func (g *GzipTarDecompressor) Decompress(dest string) (err error) {
	pre, err := destLinks(dest)
	if err != nil {
		return err
	}
	// A refused archive leaves nothing behind: every link the archive added is
	// removed, found by walking the tree rather than by the names it spelled,
	// because a name can stop reaching the link it wrote.
	defer func() {
		if err != nil {
			removeNewLinks(dest, pre)
		}
	}()
	rootFolder := findRootFolderInTar(g.src, gzipReader)
	file, err := os.Open(g.src)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	gzr, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer func() { _ = gzr.Close() }()

	tr := tar.NewReader(gzr)
	var symlinks []symlink
	var hardlinks []hardlink
	var asides []string
loop:
	for {
		header, err := tr.Next()
		switch {
		case err == io.EOF:
			break loop
		case err != nil:
			return err
		case header == nil:
			continue
		}
		target, err := tarEntryTarget(dest, header.Name, rootFolder)
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeLink {
			// A later entry takes the name over from an earlier hard link.
			hardlinks = slices.DeleteFunc(hardlinks, func(l hardlink) bool { return l.newname == target })
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if _, err := os.Stat(target); err != nil {
				if err := os.MkdirAll(target, 0755); err != nil {
					return err
				}
			}
			g.addDir(target, header.ModTime)
		case tar.TypeReg, tar.TypeGNUSparse:
			if asides, err = setAside(target, hardlinks, asides); err != nil {
				return err
			}
			_ = os.MkdirAll(filepath.Dir(target), 0755)
			f, err := os.OpenFile(target, os.O_CREATE|os.O_RDWR|os.O_TRUNC, os.FileMode(header.Mode))
			if err != nil {
				return err
			}

			if _, err := io.Copy(f, tr); err != nil {
				_ = f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
			g.restoreFile(target, header.ModTime)
		case tar.TypeSymlink:
			symlinks = append(symlinks, symlink{header.Linkname, target})
		case tar.TypeLink:
			oldname, err := tarEntryTarget(dest, header.Linkname, rootFolder)
			if err != nil {
				return err
			}
			hardlinks = append(hardlinks, hardlink{oldname, target})
		}
	}
	err = writeTarSymlinks(dest, symlinks)
	if err != nil {
		return err
	}
	// A tar hard link may name a symlink, and then it is the same link under
	// another name, with its target read from the directory the new name is in
	// rather than the one the link was written to. The walk finds those names on
	// disk like any other link.
	if err := createHardLinks(dest, hardlinks, asides); err != nil {
		return err
	}
	if err := verifyLinksWithinDest(dest, pre); err != nil {
		return err
	}
	g.restoreDirs(dest)
	return nil
}

type XZTarDecompressor struct {
	entryTimes
	src string
}

func (g *XZTarDecompressor) Decompress(dest string) (err error) {
	pre, err := destLinks(dest)
	if err != nil {
		return err
	}
	// A refused archive leaves nothing behind: every link the archive added is
	// removed, found by walking the tree rather than by the names it spelled,
	// because a name can stop reaching the link it wrote.
	defer func() {
		if err != nil {
			removeNewLinks(dest, pre)
		}
	}()
	rootFolder := findRootFolderInTar(g.src, xzReader)
	file, err := os.Open(g.src)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	xzr, err := xz.NewReader(bufio.NewReader(file))
	if err != nil {
		return err
	}

	tr := tar.NewReader(xzr)
	var symlinks []symlink
	var hardlinks []hardlink
	var asides []string
loop:
	for {
		header, err := tr.Next()
		switch {
		case err == io.EOF:
			break loop
		case err != nil:
			return err
		case header == nil:
			continue
		}
		target, err := tarEntryTarget(dest, header.Name, rootFolder)
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeLink {
			// A later entry takes the name over from an earlier hard link.
			hardlinks = slices.DeleteFunc(hardlinks, func(l hardlink) bool { return l.newname == target })
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if _, err := os.Stat(target); err != nil {
				if err := os.MkdirAll(target, 0755); err != nil {
					return err
				}
			}
			g.addDir(target, header.ModTime)
		case tar.TypeReg, tar.TypeGNUSparse:
			if asides, err = setAside(target, hardlinks, asides); err != nil {
				return err
			}
			_ = os.MkdirAll(filepath.Dir(target), 0755)
			f, err := os.OpenFile(target, os.O_CREATE|os.O_RDWR|os.O_TRUNC, os.FileMode(header.Mode))
			if err != nil {
				return err
			}

			if _, err := io.Copy(f, tr); err != nil {
				_ = f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
			g.restoreFile(target, header.ModTime)
		case tar.TypeSymlink:
			symlinks = append(symlinks, symlink{header.Linkname, target})
		case tar.TypeLink:
			oldname, err := tarEntryTarget(dest, header.Linkname, rootFolder)
			if err != nil {
				return err
			}
			hardlinks = append(hardlinks, hardlink{oldname, target})
		}
	}
	err = writeTarSymlinks(dest, symlinks)
	if err != nil {
		return err
	}
	// A tar hard link may name a symlink, and then it is the same link under
	// another name, with its target read from the directory the new name is in
	// rather than the one the link was written to. The walk finds those names on
	// disk like any other link.
	if err := createHardLinks(dest, hardlinks, asides); err != nil {
		return err
	}
	if err := verifyLinksWithinDest(dest, pre); err != nil {
		return err
	}
	g.restoreDirs(dest)
	return nil
}

type Bzip2TarDecompressor struct {
	entryTimes
	src string
}

func (b *Bzip2TarDecompressor) Decompress(dest string) (err error) {
	pre, err := destLinks(dest)
	if err != nil {
		return err
	}
	// A refused archive leaves nothing behind: every link the archive added is
	// removed, found by walking the tree rather than by the names it spelled,
	// because a name can stop reaching the link it wrote.
	defer func() {
		if err != nil {
			removeNewLinks(dest, pre)
		}
	}()
	rootFolder := findRootFolderInTar(b.src, bzip2Reader)
	file, err := os.Open(b.src)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	bzr := bzip2.NewReader(file)
	tr := tar.NewReader(bzr)

	var symlinks []symlink
	var hardlinks []hardlink
	var asides []string

loop:
	for {
		header, err := tr.Next()
		switch {
		case err == io.EOF:
			break loop
		case err != nil:
			return err
		case header == nil:
			continue
		}

		target, err := tarEntryTarget(dest, header.Name, rootFolder)
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeLink {
			// A later entry takes the name over from an earlier hard link.
			hardlinks = slices.DeleteFunc(hardlinks, func(l hardlink) bool { return l.newname == target })
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if _, err := os.Stat(target); err != nil {
				if err := os.MkdirAll(target, 0755); err != nil {
					return err
				}
			}
			b.addDir(target, header.ModTime)
		case tar.TypeReg, tar.TypeGNUSparse:
			if asides, err = setAside(target, hardlinks, asides); err != nil {
				return err
			}
			_ = os.MkdirAll(filepath.Dir(target), 0755)
			f, err := os.OpenFile(target, os.O_CREATE|os.O_RDWR|os.O_TRUNC, os.FileMode(header.Mode))
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				_ = f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
			b.restoreFile(target, header.ModTime)
		case tar.TypeSymlink:
			symlinks = append(symlinks, symlink{header.Linkname, target})
		case tar.TypeLink:
			oldname, err := tarEntryTarget(dest, header.Linkname, rootFolder)
			if err != nil {
				return err
			}
			hardlinks = append(hardlinks, hardlink{oldname, target})
		}
	}

	err = writeTarSymlinks(dest, symlinks)
	if err != nil {
		return err
	}
	// A tar hard link may name a symlink, and then it is the same link under
	// another name, with its target read from the directory the new name is in
	// rather than the one the link was written to. The walk finds those names on
	// disk like any other link.
	if err := createHardLinks(dest, hardlinks, asides); err != nil {
		return err
	}
	if err := verifyLinksWithinDest(dest, pre); err != nil {
		return err
	}
	b.restoreDirs(dest)
	return nil
}

type ZstdTarDecompressor struct {
	entryTimes
	src string
}

func (z *ZstdTarDecompressor) Decompress(dest string) (err error) {
	pre, err := destLinks(dest)
	if err != nil {
		return err
	}
	// A refused archive leaves nothing behind: every link the archive added is
	// removed, found by walking the tree rather than by the names it spelled,
	// because a name can stop reaching the link it wrote.
	defer func() {
		if err != nil {
			removeNewLinks(dest, pre)
		}
	}()
	rootFolderInTar := findRootFolderInTar(z.src, zstdReader)
	file, err := os.Open(z.src)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	zr, err := zstd.NewReader(file)
	if err != nil {
		return err
	}
	defer zr.Close()

	tr := tar.NewReader(zr)
	var symlinks []symlink
	var hardlinks []hardlink
	var asides []string

loop:
	for {
		header, err := tr.Next()
		switch {
		case err == io.EOF:
			break loop
		case err != nil:
			return err
		case header == nil:
			continue
		}

		target, err := safeZstdTarTarget(dest, header.Name, rootFolderInTar)
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeLink {
			// A later entry takes the name over from an earlier hard link.
			hardlinks = slices.DeleteFunc(hardlinks, func(l hardlink) bool { return l.newname == target })
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if _, err := os.Stat(target); err != nil {
				if err := os.MkdirAll(target, 0755); err != nil {
					return err
				}
			}
			z.addDir(target, header.ModTime)
		case tar.TypeReg, tar.TypeGNUSparse:
			if asides, err = setAside(target, hardlinks, asides); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_RDWR|os.O_TRUNC, os.FileMode(header.Mode))
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				_ = f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
			z.restoreFile(target, header.ModTime)
		case tar.TypeSymlink:
			symlinks = append(symlinks, symlink{header.Linkname, target})
		case tar.TypeLink:
			oldname, err := safeZstdTarTarget(dest, header.Linkname, rootFolderInTar)
			if err != nil {
				return err
			}
			hardlinks = append(hardlinks, hardlink{oldname, target})
		}
	}

	err = writeTarSymlinks(dest, symlinks)
	if err != nil {
		return err
	}
	// A tar hard link may name a symlink, and then it is the same link under
	// another name, with its target read from the directory the new name is in
	// rather than the one the link was written to. The walk finds those names on
	// disk like any other link.
	if err := createHardLinks(dest, hardlinks, asides); err != nil {
		return err
	}
	if err := verifyLinksWithinDest(dest, pre); err != nil {
		return err
	}
	z.restoreDirs(dest)
	return nil
}

// The readers of the tar compressions, for findRootFolderInTar.
func gzipReader(r io.Reader) (io.ReadCloser, error) {
	gzr, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	return gzr, nil
}

func xzReader(r io.Reader) (io.ReadCloser, error) {
	xzr, err := xz.NewReader(bufio.NewReader(r))
	if err != nil {
		return nil, err
	}
	return io.NopCloser(xzr), nil
}

func bzip2Reader(r io.Reader) (io.ReadCloser, error) {
	return io.NopCloser(bzip2.NewReader(r)), nil
}

func zstdReader(r io.Reader) (io.ReadCloser, error) {
	zr, err := zstd.NewReader(r)
	if err != nil {
		return nil, err
	}
	return zr.IOReadCloser(), nil
}

// findRootFolderInTar returns the folder that holds every entry of the tar
// archive at tarFilePath, read through decompress, or "" if there is none.
func findRootFolderInTar(tarFilePath string, decompress func(io.Reader) (io.ReadCloser, error)) string {
	file, err := os.Open(tarFilePath)
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()

	dr, err := decompress(file)
	if err != nil {
		return ""
	}
	defer func() { _ = dr.Close() }()

	tr := tar.NewReader(dr)
	var firstElement string

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil || header == nil {
			return ""
		}
		// git archive, and so the source tarballs of GitHub, starts with a
		// pax_global_header entry, which is not a file of the archive.
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}

		normalizedPath := strings.Trim(strings.ReplaceAll(header.Name, "\\", "/"), "/")
		if normalizedPath == "" || strings.HasPrefix(normalizedPath, ".DS_Store") || strings.HasPrefix(normalizedPath, "__MACOSX") {
			continue
		}

		currentFirstElement := strings.Split(normalizedPath, "/")[0]
		if firstElement != "" && firstElement != currentFirstElement {
			return ""
		}
		if firstElement == "" {
			firstElement = currentFirstElement
		}
	}
	return firstElement
}

// ensureWithinDest verifies that target does not escape dest, guarding against
// archive path traversal (Zip Slip). The check is lexical, for ".." path
// components, and physical, for symbolic links that earlier entries of the same
// archive put on the way to target.
func ensureWithinDest(dest, target string) error {
	if err := ensureLexicalWithin(dest, target); err != nil {
		return err
	}
	return ensureNoSymlinkEscape(dest, target)
}

// ensureLexicalWithin verifies that target does not escape dest via ".." path
// components.
func ensureLexicalWithin(dest, target string) error {
	rel, err := filepath.Rel(dest, target)
	if err != nil {
		// filepath.Rel fails when the paths share no common base (for
		// example different volumes or UNC paths on Windows). Treat that as
		// an escape rather than leaking the low-level error to the caller.
		return fmt.Errorf("archive entry %q is outside destination", target)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("archive entry %q is outside destination", target)
	}
	return nil
}

// splitFromDest returns the physical path of dest and the components of target
// below it, of which there are none when target is dest itself.
func splitFromDest(dest, target string) (string, []string, error) {
	destReal, err := resolveDest(dest)
	if err != nil {
		return "", nil, err
	}
	destAbs, err := filepath.Abs(dest)
	if err != nil {
		return "", nil, err
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return "", nil, err
	}
	rel, err := filepath.Rel(destAbs, targetAbs)
	if err != nil {
		return "", nil, err
	}
	if rel == "." {
		return destReal, nil, nil
	}
	return destReal, strings.Split(rel, string(os.PathSeparator)), nil
}

// resolveDest returns the physical path of dest, which does not have to exist.
// Entries are resolved the same way by [resolveEntryPath], so both sides of a
// comparison resolve a Windows junction above dest the same way and keep the
// same spelling of dest (neither expands 8.3 short names). Unlike there, a
// component that cannot be looked up is an error, unless it is only missing.
// [filepath.EvalSymlinks] fails for a missing dest and for one below a junction.
func resolveDest(dest string) (string, error) {
	destAbs, err := filepath.Abs(dest)
	if err != nil {
		return "", fmt.Errorf("cannot resolve destination %q: %w", dest, err)
	}
	destReal, err := resolveEntryParts(destAbs, 0, true)
	if err != nil {
		return "", fmt.Errorf("cannot resolve destination %q: %w", dest, err)
	}
	if fi, err := os.Lstat(destReal); err == nil && fi.Mode()&os.ModeIrregular != 0 && !fi.IsDir() {
		return "", fmt.Errorf("cannot resolve destination %q: unsupported reparse point", dest)
	}
	return destReal, nil
}

// resolveWithin walks parts below destReal and resolves every component that
// already exists on disk through symbolic links, so a chain of links is
// followed to its end. A component that resolves outside destReal is refused.
// Components that do not exist yet are appended as they are, because a missing
// path cannot hold a link.
func resolveWithin(destReal string, parts []string) (string, error) {
	current := destReal
	for _, part := range parts {
		current = filepath.Join(current, part)
		if fi, err := os.Lstat(current); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			resolved, evalErr := resolveEntryPath(current)
			if evalErr == nil {
				// A link to nothing is refused: there is no directory to write into.
				_, evalErr = os.Stat(current)
			}
			if evalErr != nil {
				return "", fmt.Errorf("archive entry %q is outside destination", current)
			}
			current = resolved
		}
		if err := ensureLexicalWithin(destReal, current); err != nil {
			return "", fmt.Errorf("archive entry %q is outside destination", current)
		}
	}
	return current, nil
}

// ensureNoSymlinkEscape verifies that the part of target that already exists on
// disk does not resolve outside dest through a symbolic link. An archive can
// create a link inside dest that points out of it and then write later entries
// through that link, which a lexical check alone cannot see. Links may also be
// chained, so every existing component is resolved rather than the first one.
func ensureNoSymlinkEscape(dest, target string) error {
	destReal, parts, err := splitFromDest(dest, target)
	if err != nil {
		return err
	}
	if _, err := resolveWithin(destReal, parts); err != nil {
		return fmt.Errorf("archive entry %q is outside destination", target)
	}
	return nil
}

// ensureSymlinkTargetWithinDest verifies that a symbolic link created at
// linkPath with the given target cannot resolve outside dest. The directory
// that will hold the link is resolved first, so a link created through another
// link is checked at the place it actually lands, and a relative target is
// resolved against that directory the way the filesystem resolves it.
func ensureSymlinkTargetWithinDest(dest, linkPath, target string) error {
	outside := fmt.Errorf("archive entry %q links to %q, which is outside destination", linkPath, target)
	if target == "" {
		return fmt.Errorf("archive entry %q is an empty symbolic link", linkPath)
	}
	destReal, parts, err := splitFromDest(dest, linkPath)
	if err != nil {
		return err
	}
	if len(parts) == 0 {
		return fmt.Errorf("archive entry %q would replace the destination with a symbolic link", linkPath)
	}
	parent, err := resolveWithin(destReal, parts[:len(parts)-1])
	if err != nil {
		return outside
	}
	resolved := target
	if !isRootedTarget(resolved) {
		// Concatenated rather than joined: Join cancels a name against a
		// following "..", and the name it cancels may be a link.
		resolved = parent + string(os.PathSeparator) + resolved
	} else if runtime.GOOS == "windows" && filepath.VolumeName(resolved) == "" {
		// A drive-less rooted target on Windows resolves against a volume
		// root rather than inside dest; refuse it instead of letting Lstat
		// resolve it against the current working directory's drive.
		return outside
	}
	targetPath, err := resolveEntryPath(resolved)
	if err != nil {
		return err
	}
	if err := ensureLexicalWithin(destReal, targetPath); err != nil {
		return outside
	}
	return nil
}

// maxLinkFollows bounds how many symbolic links [resolveEntryPath] follows, as
// the kernel bounds the links one lookup may follow.
const maxLinkFollows = 255

// resolveEntryPath returns the path an entry at path reaches, resolving every
// component the way the filesystem does: a component that is a link or a Windows
// junction is replaced by the place it points at, a ".." steps up from the place
// it was reached rather than cancelling a name that is a link, and a component
// that does not exist is appended as it is, because a missing path holds no
// link. So is one that cannot exist, such as a name that is too long or a path
// below a file: a link to it is an ordinary dangling link. Any other failed
// lookup, such as permission denied, is an error, because it may hide a link.
// [filepath.EvalSymlinks] cannot answer this for a link whose own target does
// not exist yet: it fails, and a caller that reads that failure as "nothing to
// resolve" leaves the link it was asked about. path must be absolute.
func resolveEntryPath(path string) (string, error) {
	return resolveEntryParts(path, 0, false)
}

func resolveEntryParts(path string, followed int, strict bool) (string, error) {
	if followed > maxLinkFollows {
		return "", fmt.Errorf("archive entry %q follows more than %d symbolic links", path, maxLinkFollows)
	}
	path = filepath.FromSlash(path)
	volume := filepath.VolumeName(path)
	rest := strings.TrimPrefix(path, volume)
	if !isRootedTarget(rest) || (runtime.GOOS == "windows" && volume == "") {
		return "", fmt.Errorf("archive entry %q is not an absolute path", path)
	}
	resolved := volume + string(os.PathSeparator)
	for _, part := range strings.Split(rest, string(os.PathSeparator)) {
		switch part {
		case "", ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}
		next := filepath.Join(resolved, part)
		fi, err := os.Lstat(next)
		if err != nil {
			if strict {
				if !os.IsNotExist(err) {
					return "", err
				}
			} else if !pathCannotExist(next, err) {
				return "", err
			}
			resolved = next
			continue
		}
		isSymlink := fi.Mode()&os.ModeSymlink != 0
		if isSymlink || (fi.Mode()&os.ModeIrregular != 0 && !fi.IsDir()) {
			target, err := os.Readlink(next)
			if err != nil {
				if !isSymlink && errors.Is(err, syscall.ENOENT) {
					// Irregular, but Go's Readlink only decodes symlinks and
					// mount points and returns ENOENT for all other reparse
					// tags (such as cloud files and AppExecLinks).
					resolved = next
					continue
				}
				return "", err
			}
			if !isRootedTarget(target) {
				target = filepath.Dir(next) + string(os.PathSeparator) + target
			} else if filepath.VolumeName(target) == "" {
				// On Windows a rooted target without a drive is on the volume
				// of the link. Elsewhere there is no volume to add.
				target = filepath.VolumeName(next) + target
			}
			resolved, err = resolveEntryParts(target, followed+1, strict)
			if err != nil {
				return "", err
			}
			continue
		}
		resolved = next
	}
	return resolved, nil
}

// pathCannotExist reports whether err, which [os.Lstat] gave for path, proves
// that there is nothing at path. Any other error leaves open whether path is a
// link. ENAMETOOLONG is no proof by itself: it is also what a lookup gives when
// each name is fine but the path as a whole is too long.
func pathCannotExist(path string, err error) bool {
	if os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR) {
		return true
	}
	if runtime.GOOS == "windows" {
		// ERROR_INVALID_NAME, also for a name that is too long.
		return errors.Is(err, syscall.Errno(123))
	}
	return errors.Is(err, syscall.ENAMETOOLONG) &&
		slices.ContainsFunc(strings.Split(path, string(os.PathSeparator)), func(name string) bool {
			// The usual filesystems have no names of more than 255 characters.
			return utf8.RuneCountInString(name) > 255
		})
}

// isRootedTarget reports whether target is resolved from a root rather than
// from the directory holding the link. On Windows a path such as "/Users" has
// no drive letter, so filepath.IsAbs is false for it, but a link made with it
// points at the root of the current volume.
func isRootedTarget(target string) bool {
	if target == "" {
		return false
	}
	return filepath.IsAbs(target) || filepath.VolumeName(target) != "" || os.IsPathSeparator(target[0])
}

// destLink is a symbolic link a destination already holds: where it points,
// whether it led out of the destination before the archive started, and whether
// it could be resolved at all then. A link that did not resolve is not the same
// as one that led out: an entry of the archive can give it a target, and then
// where it leads is the archive's doing.
type destLink struct {
	target     string
	ledOut     bool
	unresolved bool
}

// destLinks returns the symbolic links a destination holds, keyed by their path
// below the destination as it resolves. A link that is already there when an
// archive starts is not the archive's to answer for, so this is taken before
// extraction and compared with the tree afterwards. WalkDir does not follow a
// destination that is itself a link, so the walk runs on the resolved path.
func destLinks(dest string) (map[string]destLink, error) {
	links := make(map[string]destLink)
	destReal, err := resolveDest(dest)
	if err != nil {
		return nil, err
	}
	_ = filepath.WalkDir(destReal, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		rel, err := filepath.Rel(destReal, path)
		if err != nil {
			return nil
		}
		target, err := os.Readlink(path)
		if err != nil {
			return nil
		}
		link := destLink{target: target}
		if resolved, err := resolveEntryPath(path); err != nil {
			link.unresolved = true
		} else if err := ensureLexicalWithin(destReal, resolved); err != nil {
			link.ledOut = true
		}
		links[rel] = link
		return nil
	})
	return links, nil
}

// removeNewLinks undoes the links an archive added, so a refused archive leaves
// the destination the way it found it. It walks the tree rather than a list of
// names, because a link can end up where its name no longer reaches it: an entry
// that replaces a directory on the way with a link changes what the name means,
// while the link itself is still on disk. A link the destination already held is
// left alone unless the archive replaced it, and then its own target goes back.
func removeNewLinks(dest string, pre map[string]destLink) {
	destReal, err := resolveDest(dest)
	if err != nil {
		return
	}
	var made []string
	var replaced []string
	_ = filepath.WalkDir(destReal, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		rel, err := filepath.Rel(destReal, path)
		if err != nil {
			return nil
		}
		old, existed := pre[rel]
		if !existed {
			made = append(made, path)
			return nil
		}
		if target, err := os.Readlink(path); err == nil && target == old.target {
			return nil
		}
		replaced = append(replaced, rel)
		made = append(made, path)
		return nil
	})
	// Deepest first, so a link written inside a directory the archive made goes
	// before anything that would make its name unreachable.
	sort.Slice(made, func(i, j int) bool { return len(made[i]) > len(made[j]) })
	for _, path := range made {
		_ = os.Remove(path)
	}
	for _, rel := range replaced {
		_ = os.Symlink(pre[rel].target, filepath.Join(destReal, rel))
	}
}

// verifyLinksWithinDest refuses the tree dest holds when a symbolic link the
// archive added reaches outside it. It runs once every entry is in place, so
// what it checks is the tree the extraction produced rather than the order its
// entries arrived in or the names this code remembered to keep: a link can be
// given a new meaning by an entry that comes after it, by a hard link that
// copies it, or by a link that only reaches its target once a later entry fills
// it in. Checking each step instead means finding one shape at a time, because
// every shape it does not enumerate is a way through.
//
// The walk runs on the destination as it resolves, so a destination that is
// itself a link is checked as the tree it points at. A link the destination
// already held is skipped only while it still points where it did and already
// led out before the archive started: then its state is the destination's and
// not the archive's doing. A link that did not resolve before is skipped only
// while it still does not resolve, because an entry that gives it a target
// decides where it leads. A link the archive replaced, or one an entry of the
// archive made lead out, is checked like any other.
func verifyLinksWithinDest(dest string, pre map[string]destLink) error {
	destReal, err := resolveDest(dest)
	if err != nil {
		return err
	}
	var refused error
	_ = filepath.WalkDir(destReal, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || refused != nil {
			return nil
		}
		if entry.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		rel, err := filepath.Rel(destReal, path)
		if err != nil {
			return nil
		}
		if old, existed := pre[rel]; existed && (old.ledOut || old.unresolved) {
			if target, err := os.Readlink(path); err == nil && target == old.target {
				if !old.unresolved {
					return nil
				}
				// A link that did not resolve when the archive started is the
				// destination's only while it still does not resolve. An entry
				// that gives it a target makes where it leads the archive's to
				// answer for, so it is checked like a new one.
				if _, err := resolveEntryPath(path); err != nil {
					return nil
				}
			}
		}
		resolved, resolveErr := resolveEntryPath(path)
		if resolveErr != nil {
			refused = resolveErr
			return fs.SkipAll
		}
		if err := ensureLexicalWithin(destReal, resolved); err != nil {
			refused = fmt.Errorf("archive entry %q links to %q, which is outside destination", path, resolved)
			return fs.SkipAll
		}
		return nil
	})
	return refused
}

// writeTarSymlinks creates the symbolic links collected while walking a tar
// archive. A link whose target resolves outside dest is refused, because a
// later write through it would land outside the destination.
func writeTarSymlinks(dest string, symlinks []symlink) error {
	created := make(map[symlink]bool, len(symlinks))
	for _, s := range symlinks {
		// tar lists a symlink once for each time it is named. The first one
		// counts, because a later symlink may lead through it.
		if created[s] {
			continue
		}
		created[s] = true
		if err := ensureSymlinkTargetWithinDest(dest, s.newname, s.oldname); err != nil {
			return err
		}
		dir := filepath.Dir(s.newname)
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			if err := os.MkdirAll(dir, 0755); err != nil {
				return err
			}
		}
		if err := os.Symlink(s.oldname, s.newname); err != nil {
			return err
		}
	}
	return nil
}

func safeZstdTarTarget(dest string, name string, rootFolderInTar string) (string, error) {
	normalizedPath := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(normalizedPath, "/") {
		return "", fmt.Errorf("archive entry %q is outside destination", name)
	}
	if strings.Trim(normalizedPath, "/") == "" {
		return "", fmt.Errorf("archive entry %q is empty", name)
	}

	// Split with the trailing "/" of a directory kept, as tarEntryTarget does, so
	// that the entry of the root folder ("sdk-1.0/", or the "./" that
	// `tar -C dir -cf archive.tar .` writes) is the destination itself.
	parts := strings.Split(normalizedPath, "/")
	if len(parts) > 1 && rootFolderInTar != "" && parts[0] == rootFolderInTar {
		parts = parts[1:]
	}
	fname := filepath.Clean(strings.Join(parts, "/"))
	if fname == "." {
		return dest, nil
	}
	if !filepath.IsLocal(fname) {
		return "", fmt.Errorf("archive entry %q is outside destination", name)
	}

	target := filepath.Join(dest, fname)
	rel, err := filepath.Rel(dest, target)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("archive entry %q is outside destination", name)
	}
	return target, nil
}

type ZipDecompressor struct {
	entryTimes
	src string
}

func (z *ZipDecompressor) Decompress(dest string) (err error) {
	pre, err := destLinks(dest)
	if err != nil {
		return err
	}
	// A refused archive leaves nothing behind: every link the archive added is
	// removed, found by walking the tree rather than by the names it spelled,
	// because a name can stop reaching the link it wrote.
	defer func() {
		if err != nil {
			removeNewLinks(dest, pre)
		}
	}()
	rootFolderInZip := findRootFolderInZip(z.src)
	r, err := zip.OpenReader(z.src)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	for _, f := range r.File {
		err := z.processZipFile(f, dest, rootFolderInZip)
		if err != nil {
			return err
		}
	}
	if err := verifyLinksWithinDest(dest, pre); err != nil {
		return err
	}
	z.restoreDirs(dest)
	return nil
}

func findRootFolderInZip(zipFilePath string) string {
	r, err := zip.OpenReader(zipFilePath)
	if err != nil {
		return ""
	}
	defer func() { _ = r.Close() }()

	var firstElement string

	for _, f := range r.File {
		normalizedPath := strings.ReplaceAll(f.Name, "\\", "/")

		if strings.HasPrefix(normalizedPath, ".DS_Store") || strings.HasPrefix(normalizedPath, "__MACOSX") {
			continue
		}

		currentFirstElement := strings.Split(normalizedPath, "/")[0]

		if firstElement != "" && firstElement != currentFirstElement {
			return ""
		}

		if firstElement == "" {
			firstElement = currentFirstElement
		}
	}
	return firstElement
}

func isDir(path string) bool {
	return strings.HasSuffix(path, "/")
}

// zipModTime returns the zero time for an entry without a time, for which
// archive/zip returns the date that an empty MS-DOS date field spells.
func zipModTime(f *zip.File) time.Time {
	if f.Modified.Equal(time.Date(1980, 0, 0, 0, 0, 0, 0, time.UTC)) {
		return time.Time{}
	}
	return f.Modified
}

func (z *ZipDecompressor) processZipFile(f *zip.File, dest string, rootFolderInZip string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	normalizedPath := strings.ReplaceAll(f.Name, "\\", "/")

	if strings.HasPrefix(normalizedPath, ".DS_Store") || strings.HasPrefix(normalizedPath, "__MACOSX") {
		return nil
	}

	// Split the file name into a slice
	parts := strings.Split(normalizedPath, "/")
	if len(parts) > 1 && rootFolderInZip != "" {
		// Remove the first element
		parts = parts[1:]
	}
	// Join the remaining elements to get the new file name
	fname := strings.Join(parts, "/")

	fpath := filepath.Join(dest, fname)
	if err := ensureWithinDest(dest, fpath); err != nil {
		return err
	}
	if f.FileInfo().IsDir() || isDir(fname) {
		err := os.MkdirAll(fpath, os.ModePerm)
		if err != nil {
			return err
		}
		z.addDir(fpath, zipModTime(f))
	} else if isSymlink(f.FileInfo()) {
		// symlink target is the contents of the file
		buf := new(bytes.Buffer)
		_, err := io.Copy(buf, rc)
		if err != nil {
			return fmt.Errorf("%s: reading symlink target: %v", f.Name, err)
		}
		if err := writeNewSymbolicLink(dest, fpath, strings.TrimSpace(buf.String())); err != nil {
			return err
		}
		return nil
	} else {
		err = os.MkdirAll(filepath.Dir(fpath), os.ModePerm)
		if err != nil {
			return err
		}
		modTime := zipModTime(f)
		f, err := os.OpenFile(
			fpath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, rc); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		z.restoreFile(fpath, modTime)
	}
	return nil
}

func isSymlink(fi os.FileInfo) bool {
	return fi.Mode()&os.ModeSymlink != 0
}

func writeNewSymbolicLink(dest string, fpath string, target string) error {
	if err := ensureSymlinkTargetWithinDest(dest, fpath, target); err != nil {
		return err
	}
	err := os.MkdirAll(filepath.Dir(fpath), 0755)
	if err != nil {
		return fmt.Errorf("%s: making directory for file: %v", fpath, err)
	}

	_, err = os.Lstat(fpath)
	if err == nil {
		err = os.Remove(fpath)
		if err != nil {
			return fmt.Errorf("%s: failed to unlink: %+v", fpath, err)
		}
	}

	err = os.Symlink(target, fpath)
	if err != nil {
		return fmt.Errorf("%s: making symbolic link for: %v", fpath, err)
	}
	return nil
}

type SevenZipDecompressor struct {
	entryTimes
	src string
}

func findRootFolderIn7Zip(zipFilePath string) string {
	r, err := sevenzip.OpenReader(zipFilePath)
	if err != nil {
		return ""
	}
	defer func() { _ = r.Close() }()

	var firstElement string

	for _, f := range r.File {

		normalizedPath := strings.ReplaceAll(f.Name, "\\", "/")

		if strings.HasPrefix(normalizedPath, ".DS_Store") || strings.HasPrefix(normalizedPath, "__MACOSX") {
			continue
		}

		currentFirstElement := strings.Split(normalizedPath, "/")[0]

		if firstElement != "" && firstElement != currentFirstElement {
			return ""
		}

		if firstElement == "" {
			firstElement = currentFirstElement
		}
	}
	return firstElement
}

func (s *SevenZipDecompressor) Decompress(dest string) (err error) {
	pre, err := destLinks(dest)
	if err != nil {
		return err
	}
	// A refused archive leaves nothing behind: every link the archive added is
	// removed, found by walking the tree rather than by the names it spelled,
	// because a name can stop reaching the link it wrote.
	defer func() {
		if err != nil {
			removeNewLinks(dest, pre)
		}
	}()
	rootFolderInZip := findRootFolderIn7Zip(s.src)
	r, err := sevenzip.OpenReader(s.src)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()

	for _, f := range r.File {
		if err = s.extractFile(f, dest, rootFolderInZip); err != nil {
			return err
		}
	}

	if err := verifyLinksWithinDest(dest, pre); err != nil {
		return err
	}
	s.restoreDirs(dest)
	return nil
}

func (s *SevenZipDecompressor) extractFile(f *sevenzip.File, dest string, rootFolderInZip string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	normalizedPath := strings.ReplaceAll(f.Name, "\\", "/")

	if strings.HasPrefix(normalizedPath, ".DS_Store") || strings.HasPrefix(normalizedPath, "__MACOSX") {
		return nil
	}

	// Split the file name into a slice
	parts := strings.Split(normalizedPath, "/")
	if len(parts) > 1 && rootFolderInZip != "" {
		// Remove the first element
		parts = parts[1:]
	}
	// Join the remaining elements to get the new file name
	fname := strings.Join(parts, "/")

	fpath := filepath.Join(dest, fname)
	if err := ensureWithinDest(dest, fpath); err != nil {
		return err
	}
	if f.FileInfo().IsDir() || isDir(fname) {
		err := os.MkdirAll(fpath, os.ModePerm)
		if err != nil {
			return err
		}
		s.addDir(fpath, f.Modified)
	} else if isSymlink(f.FileInfo()) {
		// symlink target is the contents of the file
		buf := new(bytes.Buffer)
		_, err := io.Copy(buf, rc)
		if err != nil {
			return fmt.Errorf("%s: reading symlink target: %v", f.Name, err)
		}
		if err := writeNewSymbolicLink(dest, fpath, strings.TrimSpace(buf.String())); err != nil {
			return err
		}
		return nil
	} else {
		var fdir string
		if lastIndex := strings.LastIndex(fpath, string(os.PathSeparator)); lastIndex > -1 {
			fdir = fpath[:lastIndex]
		}

		err = os.MkdirAll(fdir, os.ModePerm)
		if err != nil {
			return err
		}
		modTime := f.Modified
		f, err := os.OpenFile(
			fpath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, rc); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		s.restoreFile(fpath, modTime)
	}
	return nil
}

// NewDecompressor returns the decompressor for the archive type that the name
// of src says, or nil if it is not a supported one.
func NewDecompressor(src string, opts ...DecompressOption) Decompressor {
	var times entryTimes
	for _, opt := range opts {
		opt(&times)
	}
	filename := filepath.Base(src)
	if strings.HasSuffix(filename, ".tar.gz") || strings.HasSuffix(filename, ".tgz") {
		return &GzipTarDecompressor{
			entryTimes: times,
			src:        src,
		}
	}
	if strings.HasSuffix(filename, ".tar.xz") {
		return &XZTarDecompressor{
			entryTimes: times,
			src:        src,
		}
	}
	if strings.HasSuffix(filename, ".tar.bz2") {
		return &Bzip2TarDecompressor{
			entryTimes: times,
			src:        src,
		}
	}
	if strings.HasSuffix(filename, ".tar.zst") || strings.HasSuffix(filename, ".tzst") {
		return &ZstdTarDecompressor{
			entryTimes: times,
			src:        src,
		}
	}
	if strings.HasSuffix(filename, ".zip") {
		return &ZipDecompressor{
			entryTimes: times,
			src:        src,
		}
	}
	if strings.HasSuffix(filename, ".7z") {
		return &SevenZipDecompressor{
			entryTimes: times,
			src:        src,
		}
	}
	return nil
}
