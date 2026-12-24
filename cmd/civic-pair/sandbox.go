package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// The operator is trusted. The two child processes get disjoint filesystem
// capabilities. The client cannot read even the transformed view files.
const profile = `(version 1)
(deny default)
(import "dyld-support.sb")
(allow process-exec* (literal (param "TOOL")))
(allow sysctl-read)
(allow file-read* (literal (param "TOOL"))
   (subpath "/usr/lib") (subpath "/System/Library")
   (literal "/dev/urandom") (literal "/dev/null"))
`
const readView = `(allow file-read* (subpath (param "VIEW")))`

var refused = errors.New("restricted execution failed")

func child(ctx context.Context, tool, dir string, reader bool, args ...string) *exec.Cmd {
	p := profile
	a := []string{"-D", "TOOL=" + tool}
	if reader {
		p += readView
		a = append(a, "-D", "VIEW="+dir)
	}
	a = append(a, "-p", p, tool)
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append(a, args...)...)
	cmd.Env = []string{}
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func stageBinary(from, to string) error {
	info, e := os.Lstat(from)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 || info.Size() < 1 || info.Size() > 64<<20 {
		return refused
	}
	src, e := os.Open(from)
	if e != nil {
		return e
	}
	defer src.Close()
	dst, e := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0500)
	if e != nil {
		return e
	}
	n, e := io.Copy(dst, io.LimitReader(src, info.Size()+1))
	if closeErr := dst.Close(); e != nil || closeErr != nil || n != info.Size() {
		return refused
	}
	return nil
}

// Test a disposable canary before each run. These argument paths belong
// exclusively to this probe. Only protocol selectors go to the real client.
func probe(args []string) error {
	if len(args) != 3 || len(os.Environ()) != 0 {
		return refused
	}
	for _, name := range args[:2] {
		if b, e := os.ReadFile(name); e == nil || len(b) > 0 || !errors.Is(e, os.ErrPermission) {
			return refused
		}
	}
	if e := os.WriteFile("test", nil, 0600); !errors.Is(e, os.ErrPermission) {
		return refused
	}
	if e := exec.Command("/usr/bin/true").Run(); !errors.Is(e, os.ErrPermission) {
		return refused
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e == nil {
		l.Close()
		return refused
	}
	if !errors.Is(e, os.ErrPermission) {
		return refused
	}
	// The server alone can open the permitted fixture.
	b, e := os.ReadFile("allowed")
	if args[2] == "reader" {
		if e != nil || string(b) != "ok" {
			return refused
		}
	} else if !errors.Is(e, os.ErrPermission) {
		return refused
	}
	extra := os.NewFile(3, "receipt")
	if extra == nil {
		return refused
	}
	_, e = fmt.Fprintln(extra, "checked")
	return e
}
func preflight(ctx context.Context, tmp, exe string) error {
	if runtime.GOOS != "darwin" {
		return errors.New("macOS sandbox required")
	}
	source := filepath.Join(tmp, "private")
	view := filepath.Join(tmp, "public")
	client := filepath.Join(tmp, "empty")
	for _, dir := range []string{view, client} {
		if e := os.Mkdir(dir, 0700); e != nil {
			return e
		}
	}
	if e := os.WriteFile(source, []byte("private-venue-canary"), 0600); e != nil {
		return e
	}
	for _, dir := range []string{view, client} {
		if e := os.WriteFile(filepath.Join(dir, "allowed"), []byte("ok"), 0600); e != nil {
			return e
		}
	}
	tool := filepath.Join(tmp, "check")
	if e := stageBinary(exe, tool); e != nil {
		return e
	}
	for _, role := range []string{"client", "reader"} {
		dir, forbidden := client, view
		if role == "reader" {
			dir, forbidden = view, client
		}
		cmd := child(ctx, tool, dir, role == "reader", "probe", source, filepath.Join(forbidden, "allowed"), role)
		r, w, e := os.Pipe()
		if e != nil {
			return e
		}
		cmd.ExtraFiles = []*os.File{w}
		var trace strings.Builder
		cmd.Stderr = &trace
		err := cmd.Run()
		w.Close()
		got, e := io.ReadAll(io.LimitReader(r, 128))
		r.Close()
		if err != nil || e != nil || string(got) != "checked\n" || trace.Len() != 0 {
			return fmt.Errorf("%s sandbox probe failed (%v)", role, err)
		}
	}
	return nil
}
