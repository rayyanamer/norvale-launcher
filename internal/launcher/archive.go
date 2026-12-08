package launcher

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func extractZip(archivePath, dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()

	for _, file := range zr.File {
		if file.Name == "" {
			continue
		}
		target, err := safeJoin(dest, file.Name)
		if err != nil {
			return err
		}
		if file.FileInfo().IsDir() || strings.HasSuffix(file.Name, "/") || strings.HasSuffix(file.Name, "\\") {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := file.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			in.Close()
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		in.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		mode := file.Mode()
		if mode == 0 {
			mode = 0o644
		}
		if runtime.GOOS != "windows" {
			_ = os.Chmod(target, mode)
		}
	}
	return nil
}

func extractTarGz(archivePath, dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if header.Name == "" {
			continue
		}
		target, err := safeJoin(dest, header.Name)
		if err != nil {
			return err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.Create(target)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, tr)
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
			if runtime.GOOS != "windows" {
				mode := os.FileMode(header.Mode)
				if mode == 0 {
					mode = 0o644
				}
				_ = os.Chmod(target, mode)
			}
		case tar.TypeSymlink:
			// Runtime packages can contain symlinks. Recreate only links whose
			// targets remain inside the extraction root; skip unsafe links.
			linkTarget := header.Linkname
			if filepath.IsAbs(linkTarget) || stringsContainsDotDot(linkTarget) {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Symlink(linkTarget, target)
		default:
			// Ignore device nodes, FIFOs, sockets, and other special entries.
		}
	}
	return nil
}

func stringsContainsDotDot(s string) bool {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' })
	for _, part := range parts {
		if part == ".." {
			return true
		}
	}
	return false
}

func findJavaBinary(root string) (string, error) {
	if root == "" {
		return "", fmt.Errorf("empty Java runtime directory")
	}
	binaryName := "java"
	if runtime.GOOS == "windows" {
		binaryName = "java.exe"
	}
	var found string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() || !strings.EqualFold(d.Name(), binaryName) {
			return nil
		}
		parent := filepath.Base(filepath.Dir(path))
		if !strings.EqualFold(parent, "bin") {
			return nil
		}
		found = path
		return errStopWalk
	})
	if err == errStopWalk {
		err = nil
	}
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("Java binary not found under %s", root)
	}
	return found, nil
}

func stringsEqualFold(a, b string) bool {
	return strings.EqualFold(a, b)
}

var errStopWalk = fmt.Errorf("stop walk")
