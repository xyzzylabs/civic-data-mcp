// Package fixture builds the tiny synthetic example shared by tests and the demo.
package fixture

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const Stem = "2026_01Gen_XarxaSoroll_EqMonitor_Dades_1Min"
const Rows = `2026-01-01T23:00:00Z,2026-01-02T00:00:00+01:00,A,41
2026-01-01T23:01:00Z,2026-01-02T00:01:00+01:00,A,42
2026-01-01T23:02:00Z,2026-01-01T23:02:00Z,B,0
2026-01-02T00:00:00Z,2026-01-02T01:00:00+01:00,B,49
2026-01-02T01:00:00Z,2026-01-02T02:00:00+01:00,A,50
`

func Write(dir, rows string) error {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	f, err := z.Create(Stem + ".csv")
	if err != nil {
		return err
	}
	if _, err = io.WriteString(f, "Timestamp_UTC,Timestamp_local,Id_Instal,Nivell_LAeq_1min\n"+rows); err != nil {
		return err
	}
	if err = z.Close(); err != nil {
		return err
	}
	pin, err := json.Marshal(map[string]any{"access_date": "2026-02-01", "inputs": []map[string]any{{
		"file": Stem + ".zip", "synthetic": true, "sha256": fmt.Sprintf("%x", sha256.Sum256(buf.Bytes())),
	}}})
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, Stem+".zip"), buf.Bytes(), 0600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "inputs.json"), pin, 0600)
}
