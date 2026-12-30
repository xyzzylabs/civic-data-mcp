// Command civic-index installs an operator-reviewed public resource inventory.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/xyzzylabs/civic-data-mcp/internal/resources"
)

func main() {
	root := flag.String("store", "", "private store")
	path := flag.String("manifest", "", "reviewed resource-index/v1 JSON file")
	files := flag.String("files", "", "directory of files named by SHA-256")
	approved := flag.String("authorize-sha256", "", "pin exact manifest bytes to authorize its reviewed acquisition addresses")
	ckan := flag.String("ckan", "", "complete offline package_search result")
	sparql := flag.String("sparql", "", "distribution bindings")
	base := flag.String("base", "", "CKAN site base")
	day := flag.String("date", "", "common access date")
	replay := flag.String("replay", "", "installed resource index to compare with saved portal samples")
	listing := flag.String("listing", "", "catalog name in the resource index")
	catalog := flag.String("catalog-id", "", "saved portal catalog ID")
	portal := flag.String("portal-store", "", "separate store for saved portal pages, defaults to -store")
	gpkg := flag.String("gpkg", "", "offline mode, emit a reviewed manifest fragment for a local GeoPackage")
	layer := flag.String("layer", "", "exact GeoPackage layer, default first registered layer of the selected kind")
	raster := flag.Bool("raster", false, "sample the first supported raster tile instead of features")
	limit := flag.Int("layer-limit", 128, "GeoPackage records or pixels, 1 to 256")
	flag.Parse()
	if *gpkg != "" {
		if flag.NArg() != 0 || *root != "" || *approved != "" || *replay != "" || *listing != "" || *catalog != "" || *portal != "" || *path != "" || *ckan != "" || *sparql != "" || *base != "" {
			flag.Usage()
			os.Exit(1)
		}
		fragment, err := sampleLayer(*gpkg, *files, *day, *layer, *raster, *limit)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if _, err = os.Stdout.Write(append(fragment, '\n')); err != nil {
			os.Exit(1)
		}
		return
	}
	if *layer != "" || *raster || *limit != 128 {
		flag.Usage()
		os.Exit(1)
	}
	pair := *ckan != "" || *sparql != "" || *base != "" || *day != ""
	if *replay != "" || *listing != "" || *catalog != "" || *portal != "" {
		if pair || *path != "" || *files != "" || *approved != "" || *root == "" || flag.NArg() != 0 {
			flag.Usage()
			os.Exit(1)
		}
		if *portal == "" {
			*portal = *root
		}
		result, err := resources.Replay(context.Background(), *root, *replay, *portal, *catalog, *listing)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if json.NewEncoder(os.Stdout).Encode(result) != nil {
			os.Exit(1)
		}
		return
	}
	if flag.NArg() != 0 || *root == "" || (!pair && *path == "") || (pair && (*ckan == "" || *sparql == "" || *base == "" || *day == "" || *approved != "" || *files != "" || *path != "")) {
		flag.Usage()
		os.Exit(1)
	}
	var id string
	var err error
	if pair {
		id, err = resources.Federated(context.Background(), *root, *base, *day, *ckan, *sparql)
	} else {
		id, err = resources.Install(context.Background(), *root, *path, *files, *approved)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if json.NewEncoder(os.Stdout).Encode(map[string]string{"index_id": id}) != nil {
		os.Exit(1)
	}
}
