// Command civic-discover saves or verifies a publisher catalogue and can
// optionally probe a single bounded page per advertised table.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("civic-discover", flag.ContinueOnError)
	dir := flags.String("dir", "", "private discovery directory")
	portal := flags.String("portal", "", "one of cnmc, renfe, valencia, fgc, sncf, occitanie, ine, ree, sepe, miteco")
	download := flags.Bool("download", false, "download current publisher catalogue into fresh files")
	online := flags.Bool("online", false, "allow public network reads")
	retry := flags.Bool("retry", false, "allow up to two smaller Explore pages or alternative CKAN resources after a failed sample")
	sample := flags.Bool("sample", false, "query one page per candidate, saving captures to DIR/store and attempts to stdout")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *retry && !*sample || flags.NArg() != 0 || *dir == "" || (*download || *sample) && !*online {
		return fmt.Errorf("provide -dir, -portal and explicit -online for downloads or sampling")
	}
	seeds := portals.CuratedSeeds(*portal)
	if len(seeds) == 0 {
		if portals.DiscoveryURL(*portal, 0) == "" {
			return fmt.Errorf("unsupported portal")
		}
		if *download {
			if err := downloadCatalog(ctx, *dir, *portal); err != nil {
				return err
			}
		}
		var err error
		seeds, err = portals.LoadDiscovery(*dir, *portal)
		if err != nil {
			return err
		}
	} else if *download {
		return fmt.Errorf("curated catalogues are embedded")
	}
	enc := json.NewEncoder(os.Stdout)
	var engine portals.Engine
	var next time.Time
	pace := func(ctx context.Context) error {
		if t := time.Until(next); t > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(t):
			}
		}
		next = time.Now().Add(time.Second)
		return ctx.Err()
	}
	for _, s := range seeds {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !*sample {
			if err := enc.Encode(s); err != nil {
				return err
			}
			continue
		}
		if len(s.Options) == 0 {
			continue
		}
		for i, q := range s.Options {
			if i >= 3 {
				break
			}
			a := engine.Probe(ctx, filepath.Join(*dir, "store"), s, q, pace)
			if err := enc.Encode(a); err != nil {
				return err
			}
			if a.Code == "rate_limited" {
				return fmt.Errorf("stopped on publisher rate limit")
			}
			if s.Route == "ods_records" && a.Code != "budget_exceeded" && a.Code != "schema_changed" {
				break
			}
			if !*retry || a.Code == "sampled" || a.Code == "empty" || a.Code == "fetch_timeout" || a.Code == "fetch_failed" {
				break
			}
		}
	}
	return nil
}
func writeNew(name string, b []byte) error {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func downloadCatalog(ctx context.Context, dir, p string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	d := portals.Discovery{Portal: p}
	for offset := 0; ; {
		url := portals.DiscoveryURL(p, offset)
		if url == "" {
			return fmt.Errorf("invalid page offset")
		}
		if offset != 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
		b, err := publichttp.ReadPortal(ctx, url, 8<<20)
		if err != nil {
			return err
		}
		src := portals.Source{URL: url, Bytes: len(b), SHA256: snapshot.Hash(b), AccessDate: time.Now().UTC().Format(time.DateOnly)}
		batch, total, err := portals.DiscoveryPage(p, offset, src, b)
		if err != nil {
			return err
		}
		if err = writeNew(filepath.Join(dir, d.File(offset)), b); err != nil {
			return err
		}
		d.Sources = append(d.Sources, src)
		offset += len(batch)
		if offset == total {
			break
		}
		if len(batch) == 0 || offset > total {
			return fmt.Errorf("inconsistent page size")
		}
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return writeNew(filepath.Join(dir, p+"-sources.json"), b)
}
