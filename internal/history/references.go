package history

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func failure(code, message string) error { return &snapshot.Error{Code: code, Message: message} }
func invalid(message string) error       { return failure("invalid_request", message) }

const referenceDir = "history-references"
const referenceLimit = 1 << 20
const streetsID = "d7802fd1-cdfb-4562-9148-d18722d7e2d8"
const centresID = "wpyq-we8x"

// The reviewed exports are optional local inputs. A newer release needs its
// own review, including the street codes and name crosswalk.
type Reference struct {
	Dataset   string `json:"dataset_id"`
	URL       string `json:"url"`
	SHA       string `json:"sha256"`
	Access    string `json:"access_date"`
	Rows      int    `json:"rows"`
	Installed bool   `json:"installed"`
}

var references = []Reference{
	{Dataset: streetsID, URL: "https://opendata-ajuntament.barcelona.cat/data/dataset/" + streetsID + "/resource/2b010e59-6952-4b27-9c4e-47fcaf64c916/download", SHA: "f99f43f2f50fae0719f57481269ffeca36a0ef99dbb45d699fc1328d8c59f0d2", Access: "2026-12-23", Rows: 4770},
	{Dataset: centresID, URL: "https://analisi.transparenciacatalunya.cat/resource/wpyq-we8x.json?$order=codi_municipi&$limit=2000", SHA: "c816fce892c943ae7e13902818a5c9921e28225e811f3748637e345bf703ac7c", Access: "2026-12-23", Rows: 947},
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func readFile(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > referenceLimit {
		return nil, invalid("expected a regular reference file up to 1 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		return nil, invalid("reference changed while opening")
	}
	b, err := io.ReadAll(io.LimitReader(f, referenceLimit+1))
	if err != nil || len(b) > referenceLimit {
		return nil, invalid("cannot read reference within budget")
	}
	return b, nil
}

// ImportReference is only called by the local CLI. The search tool never
// accepts a path or fetches a reference from a URL.
func ImportReference(root, path string) (Reference, error) {
	b, err := readFile(path)
	if err != nil {
		return Reference{}, err
	}
	hash := digest(b)
	for _, ref := range references {
		if ref.SHA != hash {
			continue
		}
		dir := filepath.Join(root, referenceDir)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return Reference{}, err
		}
		if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
			return Reference{}, invalid("expected a private reference directory")
		}
		f, err := os.CreateTemp(dir, ".pending-")
		if err != nil {
			return Reference{}, err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(b)
		if err == nil {
			err = f.Chmod(0400)
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return Reference{}, err
		}
		dest := filepath.Join(dir, hash)
		if err := os.Link(f.Name(), dest); err != nil && !os.IsExist(err) {
			return Reference{}, err
		}
		if saved, err := readFile(dest); err != nil || !bytes.Equal(saved, b) {
			return Reference{}, failure("digest_mismatch", "conflicting history reference")
		}
		ref.Installed = true
		return ref, nil
	}
	return Reference{}, failure("digest_mismatch", "expected a reviewed street or municipality export, see search_history references")
}

type registerRow struct {
	code, name string
	row        int
}
type registers struct {
	references []Reference
	streets    map[string]registerRow
	cities     map[string]registerRow
	places     []Municipality
}

func loadReferences(root string) (registers, error) {
	r := registers{references: append([]Reference(nil), references...), streets: map[string]registerRow{}, cities: map[string]registerRow{}}
	dir := filepath.Join(root, referenceDir)
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return r, nil
	}
	if err != nil || !st.IsDir() {
		return r, failure("store_error", "invalid history reference directory")
	}
	for i, ref := range r.references {
		b, err := readFile(filepath.Join(dir, ref.SHA))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || digest(b) != ref.SHA {
			return r, failure("digest_mismatch", "invalid saved history reference")
		}
		switch ref.Dataset {
		case streetsID:
			rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
			if err != nil || len(rows) != ref.Rows+1 || len(rows[0]) < 5 {
				return r, invalid("unexpected street register")
			}
			for j, v := range rows[1:] {
				r.streets[v[0]] = registerRow{v[0], v[4], j + 1}
			}
		case centresID:
			if err := json.Unmarshal(b, &r.places); err != nil || len(r.places) != ref.Rows {
				return r, invalid("unexpected municipality register")
			}
			for j, v := range r.places {
				r.cities[v.Code] = registerRow{v.Code, v.Name, j + 1}
			}
		}
		r.references[i].Installed = true
	}
	return r, nil
}
