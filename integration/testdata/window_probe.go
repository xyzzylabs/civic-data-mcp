// Run through scripts/research_window_macos.sh against a disposable test view.
// This diagnostic exits unsuccessfully if the profile is missing or permissive.
package main

import (
	"errors"
	"fmt"
	"net"
	"os"
)

func main() {
	if len(os.Args) != 2 || len(os.Environ()) != 0 {
		os.Exit(1)
	}
	if data, e := os.ReadFile("allowed"); e != nil || string(data) != "fixture" {
		os.Exit(1)
	}
	if _, e := os.ReadFile(os.Args[1]); !errors.Is(e, os.ErrPermission) {
		os.Exit(2)
	}
	if e := os.WriteFile("probe", nil, 0600); !errors.Is(e, os.ErrPermission) {
		os.Exit(3)
	}
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e == nil {
		listener.Close()
		os.Exit(4)
	}
	if !errors.Is(e, os.ErrPermission) {
		os.Exit(5)
	}
	fmt.Println("Only the fixture was readable. Private input, writes and a loopback listener were denied.")
}
