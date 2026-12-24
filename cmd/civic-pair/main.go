// Command civic-pair runs a model-free comparison using independent sandboxed
// processes with anonymous pipes. It is operated outside the blind context.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/window"
)

// drain counts bytes without retaining child diagnostics.
type trace struct{ seen bool }

func (t *trace) Write(b []byte) (int, error) {
	if len(b) > 0 {
		t.seen = true
	}
	return len(b), nil
}

func exchange(ctx context.Context, view, pin, tools, mode string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	args := []string{pin, "pinned-mcp"}
	if mode == "direct" {
		args[1] = "direct"
	} else if mode != "mcp" {
		return nil, refused
	}
	server := child(ctx, filepath.Join(tools, "reader"), view, true, args...)
	client := child(ctx, filepath.Join(tools, "client"), filepath.Join(tools, "client-dir"), false, mode)
	var closeFiles []*os.File
	defer func() {
		for _, f := range closeFiles {
			f.Close()
		}
	}()
	pipe := func() (*os.File, *os.File, error) {
		r, w, e := os.Pipe()
		if e == nil {
			closeFiles = append(closeFiles, r, w)
		}
		return r, w, e
	}
	reqIn, reqOut, e := pipe()
	if e != nil {
		return nil, e
	}
	respIn, respOut, e := pipe()
	if e != nil {
		return nil, e
	}
	resultIn, resultOut, e := pipe()
	if e != nil {
		return nil, e
	}
	var a, b trace
	server.Stdin, server.Stdout, server.Stderr = reqIn, respOut, &a
	client.Stdin, client.Stdout, client.Stderr = respIn, reqOut, &b
	client.ExtraFiles = []*os.File{resultOut}
	if e = server.Start(); e != nil {
		return nil, e
	}
	if e = client.Start(); e != nil {
		cancel()
		server.Wait()
		return nil, e
	}
	for _, f := range []*os.File{reqIn, reqOut, respIn, respOut, resultOut} {
		f.Close()
	}
	// No transcript goes through the supervisor. It accepts one small summary
	// on a separate pipe after both processes exit without diagnostics.
	raw, e := io.ReadAll(io.LimitReader(resultIn, 4097))
	resultIn.Close()
	if e != nil || len(raw) > 4096 {
		cancel()
	}
	ce := client.Wait()
	if ce != nil {
		cancel()
	}
	se := server.Wait()
	if e != nil || len(raw) < 2 || len(raw) > 4096 || raw[len(raw)-1] != '\n' || ce != nil || se != nil || a.seen || b.seen {
		return nil, fmt.Errorf("%s exchange failed (reader %v, client %v)", mode, se, ce)
	}
	var hdr struct {
		Schema string `json:"schema"`
		Rows   int    `json:"rows"`
		Digest string `json:"measurements_sha256"`
	}
	if json.Unmarshal(raw, &hdr) != nil || hdr.Schema != "civic-rehearsal/v1" || hdr.Rows < 1 || hdr.Rows > 2000000 || len(hdr.Digest) != 64 {
		return nil, refused
	}
	return raw, nil
}

func execute(args []string) error {
	if len(args) == 4 && args[0] == "probe" {
		return probe(args[1:])
	}
	if len(args) != 1 || args[0] != "check" {
		if len(args) != 2 {
			return errors.New("usage: civic-pair check | VIEW SHA256")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 13*time.Minute)
	defer cancel()
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	tmp, e := os.MkdirTemp("", "pair-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	tmp, e = filepath.EvalSymlinks(tmp)
	if e != nil {
		return e
	}
	if e = preflight(ctx, tmp, exe); e != nil {
		return e
	}
	if len(args) == 1 {
		fmt.Println("Reader and client probes passed. No private reads, writes, helper execution or network listener.")
		return nil
	}
	if info, e := os.Lstat(args[0]); e != nil || !info.IsDir() {
		return refused
	}
	view, e := filepath.Abs(args[0])
	if e != nil {
		return e
	}
	view, e = filepath.EvalSymlinks(view)
	if e != nil {
		return e
	}
	pin := args[1]
	r, e := window.Open(view, pin)
	if e != nil {
		return e
	}
	if _, e = r.Pinned(); e != nil {
		return e
	}
	if e = os.Mkdir(filepath.Join(tmp, "client-dir"), 0700); e != nil {
		return e
	}
	for _, pair := range [][2]string{{"civic-window", "reader"}, {"civic-rehearse", "client"}} {
		if e = stageBinary(filepath.Join(filepath.Dir(exe), pair[0]), filepath.Join(tmp, pair[1])); e != nil {
			return e
		}
	}
	mcp, e := exchange(ctx, view, pin, tmp, "mcp")
	if e != nil {
		return e
	}
	direct, e := exchange(ctx, view, pin, tmp, "direct")
	if e != nil {
		return e
	}
	if !bytes.Equal(mcp, direct) {
		return errors.New("control and MCP summaries differ")
	}
	if _, e = os.Stdout.Write(mcp); e != nil {
		return e
	}
	return nil
}
func main() {
	if e := execute(os.Args[1:]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
