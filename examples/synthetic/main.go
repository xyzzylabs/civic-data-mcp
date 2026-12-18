// Command synthetic creates isolated demo inputs and prints their directory.
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
)

func main() {
	dir, err := os.MkdirTemp("", "civic-example-")
	if err != nil {
		log.Fatal(err)
	}
	if err = fixture.Write(dir, fixture.Rows); err != nil {
		log.Fatal(err)
	}
	fmt.Println(dir)
}
