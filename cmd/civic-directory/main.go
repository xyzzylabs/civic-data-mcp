// Command civic-directory imports one publisher metadata document.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcedir"
	"os"
)

func main() {
	root := flag.String("store", "", "private local store")
	file := flag.String("file", "", "one JSON metadata document, up to 16 MiB")
	source := flag.String("url", "", "public HTTPS metadata URL without credentials")
	date := flag.String("access-date", "", "original access date YYYY-MM-DD (local file)")
	sha := flag.String("sha256", "", "required for local files, optional for online acquisition")
	online := flag.Bool("online", false, "GET the supplied URL once instead of importing local bytes")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	result, err := sourcedir.Install(context.Background(), *root, *file, *source, *date, *sha, *online)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if json.NewEncoder(os.Stdout).Encode(result) != nil {
		os.Exit(1)
	}
}
