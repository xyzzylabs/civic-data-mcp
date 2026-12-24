//go:build darwin || linux

package main

import (
	"errors"
	"os"
	"syscall"
)

func guard(root string) (func(), uint64, error) {
	f, err := os.Open(root)
	if err != nil {
		return nil, 0, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, 0, errors.New("cannot lock collection directory")
	}
	var st syscall.Statfs_t
	if err = syscall.Statfs(root, &st); err != nil {
		f.Close()
		return nil, 0, err
	}
	return func() { f.Close() }, uint64(st.Bavail) * uint64(st.Bsize), nil
}
