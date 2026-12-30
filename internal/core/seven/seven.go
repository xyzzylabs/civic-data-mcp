// Package seven streams one pinned 7z member through the operator's bsdtar.
// Replay uses only the stored index, so it never starts a subprocess.
package seven

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	maxCSV     = 1 << 30
	maxListing = 4096
)

var csvName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*\.csv$`)

func invalid() error {
	return &snapshot.Error{Code: "unsupported_format", Message: "expected a valid 7z with one regular CSV member of the requested name and size"}
}

func binary() (string, error) {
	const system = "/usr/bin/bsdtar"
	if info, err := os.Stat(system); err == nil && info.Mode().IsRegular() {
		return system, nil
	}
	path, err := exec.LookPath("bsdtar")
	if err != nil || !filepath.IsAbs(path) {
		return "", &snapshot.Error{Code: "missing_dependency", Message: "7z import requires bsdtar with 7z support"}
	}
	return path, nil
}

// Read rewinds the verified, private, seekable file before each invocation.
// consume must read the entire CSV or return an error. The caller owns f.
func Read(f *os.File, expectedCSV string, consume func(io.Reader) error) (int64, error) {
	return read(f, expectedCSV, false, consume)
}

// Sample permits an alternative flat CSV name in a dated archive. It
// certifies a sample of the sole member only. Imports still require Read.
func Sample(f *os.File, expectedCSV string, consume func(io.Reader) error) (int64, error) {
	return read(f, expectedCSV, true, consume)
}

var dated = regexp.MustCompile(`^[0-9]{4}_(?:0[1-9]|1[0-2])_`)
var flatCSV = regexp.MustCompile(`^[0-9][\pL\pM0-9_-]+\.csv$`)

func sameMonth(expected, listed string) bool {
	stamp := dated.FindString(expected)
	if stamp == "" || !strings.HasPrefix(listed, stamp) || len(listed) > 255 {
		return false
	}
	// bsdtar in the C locale represents non-ASCII UTF-8 bytes in octal.
	name, err := strconv.Unquote(`"` + listed + `"`)
	return err == nil && flatCSV.MatchString(name)
}

func read(f *os.File, expectedCSV string, sample bool, consume func(io.Reader) error) (int64, error) {
	var sig [6]byte
	if _, err := f.ReadAt(sig[:], 0); err != nil || string(sig[:]) != "7z\xbc\xaf\x27\x1c" || len(expectedCSV) > 255 || !csvName.MatchString(expectedCSV) {
		return 0, invalid()
	}
	bin, err := binary()
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	// Use a plain listing for exact name equality, including whitespace.
	// In the verbose listing, numeric ownership and C locale fix the size column.
	names, err := listing(ctx, bin, f, "-tf")
	if err != nil {
		return 0, err
	}
	if sample && sameMonth(expectedCSV, strings.TrimSuffix(names, "\n")) {
		expectedCSV = strings.TrimSuffix(names, "\n")
	}
	if names != expectedCSV+"\n" {
		return 0, invalid()
	}
	detail, err := listing(ctx, bin, f, "-tvf")
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(detail)
	if len(fields) != 9 || fields[0][0] != '-' || fields[8] != expectedCSV {
		return 0, invalid()
	}
	size, err := strconv.ParseInt(fields[4], 10, 64)
	if err != nil || size < 0 {
		return 0, invalid()
	}
	if size > maxCSV {
		return 0, &snapshot.Error{Code: "budget_exceeded", Message: "7z member exceeds 1 GiB"}
	}

	err = stream(ctx, bin, f, "-xOf", func(r io.Reader) error {
		body := &io.LimitedReader{R: r, N: size}
		if err := consume(body); err != nil {
			return err
		}
		if body.N != 0 {
			return invalid()
		}
		// Force the decoder to finish checking the member and reject
		// undeclared bytes even when consume stops exactly at the limit.
		var extra [1]byte
		if _, err := io.ReadFull(r, extra[:]); err != io.EOF {
			return invalid()
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return size, nil
}

func listing(ctx context.Context, bin string, f *os.File, mode string) (string, error) {
	var b []byte
	err := stream(ctx, bin, f, mode, func(r io.Reader) error {
		var err error
		b, err = io.ReadAll(io.LimitReader(r, maxListing+1))
		if err != nil {
			return invalid()
		}
		if len(b) > maxListing {
			return &snapshot.Error{Code: "budget_exceeded", Message: "archive listing exceeds 4 KiB"}
		}
		return nil
	})
	return string(b), err
}

func stream(ctx context.Context, bin string, f *os.File, mode string, consume func(io.Reader) error) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return invalid()
	}
	// No shell, paths or client-supplied arguments. -O sends data only
	// to stdout. A fixed passphrase prevents an interactive prompt.
	cmd := exec.CommandContext(ctx, bin, mode, "-", "--numeric-owner", "--passphrase=unsupported")
	cmd.Env = []string{"LC_ALL=C"}
	cmd.Stdin = f
	out, err := cmd.StdoutPipe()
	if err != nil {
		return invalid()
	}
	if err = cmd.Start(); err != nil {
		return &snapshot.Error{Code: "missing_dependency", Message: "could not start bsdtar"}
	}
	readErr := consume(out)
	if readErr != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return &snapshot.Error{Code: "budget_exceeded", Message: "archive import timed out"}
	}
	if readErr != nil {
		return readErr
	}
	if waitErr != nil {
		return invalid()
	}
	return nil
}
