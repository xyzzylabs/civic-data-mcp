//go:build !darwin && !linux

package main

import "errors"

func guard(string) (func(), uint64, error) {
	return nil, 0, errors.New("scheduled collection requires macOS or Linux")
}
