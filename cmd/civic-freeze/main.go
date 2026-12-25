package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type receipt struct {
	ID string `json:"freeze_sha256"`
}

func read(path string, limit int64) ([]byte, error) {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > limit {
		return nil, errors.New("expected a bounded regular file")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(b)) != st.Size() {
		return nil, errors.New("unable to read complete file")
	}
	return b, nil
}

func encode(value any) ([]byte, error) {
	b, e := json.MarshalIndent(value, "", "  ")
	if e != nil {
		return nil, e
	}
	return append(b, '\n'), nil
}

func persist(dir, want string, f freeze) ([]byte, error) {
	b, e := encode(f)
	if e != nil {
		return nil, e
	}
	pin := snapshot.Hash(b)
	r, e := encode(receipt{pin})
	if e != nil {
		return nil, e
	}
	files := []struct {
		name string
		data []byte
	}{{"freeze.json", b}, {"receipt.json", r}}
	if want != "" {
		if pin != want {
			return nil, errors.New("recomputed freeze differs from detached SHA-256")
		}
		st, e := os.Lstat(dir)
		if e != nil || !st.IsDir() {
			return nil, errors.New("expected an operator freeze directory")
		}
		entries, e := os.ReadDir(dir)
		if e != nil || len(entries) != len(files) {
			return nil, errors.New("unexpected freeze directory contents")
		}
		for _, item := range files {
			actual, e := read(filepath.Join(dir, item.name), int64(len(item.data)))
			if e != nil || !bytes.Equal(actual, item.data) {
				return nil, fmt.Errorf("%s differs from recomputed bytes", item.name)
			}
		}
		return r, nil
	}
	// Exclusively reserve a new directory. A receipt is written last and
	// successful verification always requires both files and a detached pin.
	if e = os.Mkdir(dir, 0700); e != nil {
		return nil, e
	}
	for _, item := range files {
		file, e := os.OpenFile(filepath.Join(dir, item.name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0400)
		if e != nil {
			return nil, e
		}
		_, e = file.Write(item.data)
		if e = errors.Join(e, file.Sync(), file.Close()); e != nil {
			return nil, e
		}
	}
	return r, nil
}

func run(args []string) ([]byte, error) {
	flags := flag.NewFlagSet("civic-freeze", flag.ContinueOnError)
	store := flags.String("store", "", "private P0 store")
	quality := flags.String("quality-store", "", "private P1 report directory")
	plan := flags.String("plan", "", "explicit monthly assignment file")
	out := flags.String("out", "", "new private destination")
	verify := flags.String("verify", "", "existing freeze directory to verify instead")
	expected := flags.String("freeze-sha256", "", "independently retained SHA-256, required for verification")
	if e := flags.Parse(args); e != nil {
		return nil, e
	}
	if flags.NArg() != 0 || *store == "" || *quality == "" || *plan == "" || (*out == "") == (*verify == "") ||
		*verify != "" && !snapshot.DigestPattern.MatchString(*expected) || *out != "" && *expected != "" {
		return nil, errors.New("expected -store DIR -quality-store DIR -plan FILE and either -out NEW_DIR or -verify DIR -freeze-sha256 SHA256")
	}
	raw, e := read(*plan, 64<<10)
	if e != nil {
		return nil, e
	}
	f, e := build(context.Background(), *store, *quality, raw)
	if e != nil {
		return nil, e
	}
	if *verify != "" {
		return persist(filepath.Clean(*verify), *expected, f)
	}
	return persist(filepath.Clean(*out), "", f)
}

func main() {
	r, e := run(os.Args[1:])
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	if _, e = os.Stdout.Write(r); e != nil {
		os.Exit(1)
	}
}
