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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bodgit/sevenzip"
	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

type Decompressor interface {
	Decompress(dest string) error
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
// entry or hard link target name: in dest, without its first path element.
func tarEntryTarget(dest, name string) (string, error) {
	// Split the file name into a slice
	parts := strings.Split(name, "/")
	if len(parts) > 1 {
		// Remove the first element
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
	src string
}

func (g *GzipTarDecompressor) Decompress(dest string) error {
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
		target, err := tarEntryTarget(dest, header.Name)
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
		case tar.TypeReg:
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
		case tar.TypeSymlink:
			symlinks = append(symlinks, symlink{header.Linkname, target})
		case tar.TypeLink:
			oldname, err := tarEntryTarget(dest, header.Linkname)
			if err != nil {
				return err
			}
			hardlinks = append(hardlinks, hardlink{oldname, target})
		}
	}
	for _, s := range symlinks {
		dir := filepath.Dir(s.newname)
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			if err := os.MkdirAll(dir, 0755); err != nil {
				return err
			}
		}
		if err = os.Symlink(s.oldname, s.newname); err != nil {
			return err
		}
	}
	return createHardLinks(dest, hardlinks, asides)
}

type XZTarDecompressor struct {
	src string
}

func (g *XZTarDecompressor) Decompress(dest string) error {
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
		target, err := tarEntryTarget(dest, header.Name)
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
		case tar.TypeReg:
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
		case tar.TypeSymlink:
			symlinks = append(symlinks, symlink{header.Linkname, target})
		case tar.TypeLink:
			oldname, err := tarEntryTarget(dest, header.Linkname)
			if err != nil {
				return err
			}
			hardlinks = append(hardlinks, hardlink{oldname, target})
		}
	}
	for _, s := range symlinks {
		dir := filepath.Dir(s.newname)
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			if err := os.MkdirAll(dir, 0755); err != nil {
				return err
			}
		}
		if err = os.Symlink(s.oldname, s.newname); err != nil {
			return err
		}
	}
	return createHardLinks(dest, hardlinks, asides)
}

type Bzip2TarDecompressor struct {
	src string
}

func (b *Bzip2TarDecompressor) Decompress(dest string) error {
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

		target, err := tarEntryTarget(dest, header.Name)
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
		case tar.TypeReg:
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
		case tar.TypeSymlink:
			symlinks = append(symlinks, symlink{header.Linkname, target})
		case tar.TypeLink:
			oldname, err := tarEntryTarget(dest, header.Linkname)
			if err != nil {
				return err
			}
			hardlinks = append(hardlinks, hardlink{oldname, target})
		}
	}

	for _, s := range symlinks {
		dir := filepath.Dir(s.newname)
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			if err := os.MkdirAll(dir, 0755); err != nil {
				return err
			}
		}
		if err = os.Symlink(s.oldname, s.newname); err != nil {
			return err
		}
	}
	return createHardLinks(dest, hardlinks, asides)
}

type ZstdTarDecompressor struct {
	src string
}

func (z *ZstdTarDecompressor) Decompress(dest string) error {
	rootFolderInTar := findRootFolderInZstdTar(z.src)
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
		case tar.TypeReg:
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

	for _, s := range symlinks {
		dir := filepath.Dir(s.newname)
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			if err := os.MkdirAll(dir, 0755); err != nil {
				return err
			}
		}
		if err = os.Symlink(s.oldname, s.newname); err != nil {
			return err
		}
	}
	return createHardLinks(dest, hardlinks, asides)
}

func findRootFolderInZstdTar(tarFilePath string) string {
	file, err := os.Open(tarFilePath)
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()

	zr, err := zstd.NewReader(file)
	if err != nil {
		return ""
	}
	defer zr.Close()

	tr := tar.NewReader(zr)
	var firstElement string

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil || header == nil {
			return ""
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

// ensureWithinDest verifies that target does not escape dest via ".." path
// components, guarding against archive path traversal (Zip Slip).
func ensureWithinDest(dest, target string) error {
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

func safeZstdTarTarget(dest string, name string, rootFolderInTar string) (string, error) {
	normalizedPath := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(normalizedPath, "/") {
		return "", fmt.Errorf("archive entry %q is outside destination", name)
	}
	normalizedPath = strings.Trim(normalizedPath, "/")
	if normalizedPath == "" {
		return "", fmt.Errorf("archive entry %q is empty", name)
	}

	parts := strings.Split(normalizedPath, "/")
	if len(parts) > 1 && rootFolderInTar != "" && parts[0] == rootFolderInTar {
		parts = parts[1:]
	}
	fname := filepath.Clean(strings.Join(parts, "/"))
	if fname == "." {
		return "", fmt.Errorf("archive entry %q is empty", name)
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
	src string
}

func (z *ZipDecompressor) Decompress(dest string) error {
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
	} else if isSymlink(f.FileInfo()) {
		// symlink target is the contents of the file
		buf := new(bytes.Buffer)
		_, err := io.Copy(buf, rc)
		if err != nil {
			return fmt.Errorf("%s: reading symlink target: %v", f.Name, err)
		}
		return writeNewSymbolicLink(fpath, strings.TrimSpace(buf.String()))
	} else {
		err = os.MkdirAll(filepath.Dir(fpath), os.ModePerm)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(
			fpath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, rc); err != nil {
			_ = f.Close()
			return err
		}
		return f.Close()
	}
	return nil
}

func isSymlink(fi os.FileInfo) bool {
	return fi.Mode()&os.ModeSymlink != 0
}

func writeNewSymbolicLink(fpath string, target string) error {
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

func (s *SevenZipDecompressor) Decompress(dest string) error {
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
	} else if isSymlink(f.FileInfo()) {
		// symlink target is the contents of the file
		buf := new(bytes.Buffer)
		_, err := io.Copy(buf, rc)
		if err != nil {
			return fmt.Errorf("%s: reading symlink target: %v", f.Name, err)
		}
		return writeNewSymbolicLink(fpath, strings.TrimSpace(buf.String()))
	} else {
		var fdir string
		if lastIndex := strings.LastIndex(fpath, string(os.PathSeparator)); lastIndex > -1 {
			fdir = fpath[:lastIndex]
		}

		err = os.MkdirAll(fdir, os.ModePerm)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(
			fpath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, rc); err != nil {
			_ = f.Close()
			return err
		}
		return f.Close()
	}
	return nil
}

func NewDecompressor(src string) Decompressor {
	filename := filepath.Base(src)
	if strings.HasSuffix(filename, ".tar.gz") || strings.HasSuffix(filename, ".tgz") {
		return &GzipTarDecompressor{
			src: src,
		}
	}
	if strings.HasSuffix(filename, ".tar.xz") {
		return &XZTarDecompressor{
			src: src,
		}
	}
	if strings.HasSuffix(filename, ".tar.bz2") {
		return &Bzip2TarDecompressor{
			src: src,
		}
	}
	if strings.HasSuffix(filename, ".tar.zst") || strings.HasSuffix(filename, ".tzst") {
		return &ZstdTarDecompressor{
			src: src,
		}
	}
	if strings.HasSuffix(filename, ".zip") {
		return &ZipDecompressor{
			src: src,
		}
	}
	if strings.HasSuffix(filename, ".7z") {
		return &SevenZipDecompressor{
			src: src,
		}
	}
	return nil
}
