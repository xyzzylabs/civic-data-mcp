package seven

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T, dir string, names ...string) []byte {
	t.Helper()
	bin, err := binary()
	if err != nil {
		t.Skip(err)
	}
	args := []string{"-cf", "-", "--format=7zip", "--options", "7zip:compression=copy", "--"}
	cmd := exec.Command(bin, append(args, names...)...)
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	b, err := cmd.Output()
	check(t, err)
	return b
}

func staged(t *testing.T, data []byte) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "staged-*.7z")
	check(t, err)
	t.Cleanup(func() { f.Close() })
	_, err = f.Write(data)
	check(t, err)
	return f // importer hands over the open file at EOF
}

func TestRead(t *testing.T) {
	dir := t.TempDir()
	const name = "stations.csv"
	text := "station_id,lat,lon\n" + strings.Repeat("123,41.37,2.1\n", 10000)
	check(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0600))
	archive := fixture(t, dir, name)
	f := staged(t, archive)
	var out bytes.Buffer
	n, err := Read(f, name, func(r io.Reader) error { _, err := io.Copy(&out, r); return err })
	check(t, err)
	if n != int64(len(text)) || out.String() != text {
		t.Fatal("unexpected CSV body or length")
	}
	stop := errors.New("stop reading")
	_, err = Read(f, name, func(io.Reader) error { return stop })
	if err != stop {
		t.Fatalf("lost consumer error: %v", err)
	}
	_, err = Read(f, name, func(io.Reader) error { return nil })
	if err == nil {
		t.Fatal("accepted a partial read")
	}
}

func TestDatedSample(t *testing.T) {
	dir := t.TempDir()
	const member = "2020_04_other.csv"
	const expected = "2020_04_table.csv"
	check(t, os.WriteFile(filepath.Join(dir, member), []byte("x,y\n1,2\n"), 0600))
	check(t, os.WriteFile(filepath.Join(dir, expected), []byte("x,y\n1,2\n"), 0600))
	f := staged(t, fixture(t, dir, member))
	consume := func(rd io.Reader) error { _, e := io.Copy(io.Discard, rd); return e }
	if _, e := Read(f, expected, consume); e == nil {
		t.Fatal("unrelated name accepted for import")
	}
	_, e := Sample(f, expected, consume)
	check(t, e)
	if _, e := Sample(f, "2020_05_table.csv", consume); e == nil {
		t.Fatal("different period accepted")
	}
	if _, e := Sample(staged(t, fixture(t, dir, member, expected)), expected, consume); e == nil {
		t.Fatal("extra CSV accepted")
	}
	if !sameMonth(expected, `2020_04_c\314\247.csv`) {
		t.Fatal("missing Unicode name")
	}
	for _, bad := range []string{"2020_04_bad/name.csv", "2020_04_name.csv\nextra.csv", "2020_04_foo.txt", `2020_04_x\057y.csv`, `2020_04_x\012y.csv`} {
		if sameMonth(expected, bad) {
			t.Fatal(bad)
		}
	}
}

func TestRejectInvalid(t *testing.T) {
	dir := t.TempDir()
	const name = "stations.csv"
	body := []byte("station_id,lat,lon\n123,41.37,2.1\n")
	check(t, os.WriteFile(filepath.Join(dir, name), body, 0600))
	check(t, os.WriteFile(filepath.Join(dir, "extra.csv"), body, 0600))
	check(t, os.Symlink(name, filepath.Join(dir, "link.csv")))
	check(t, os.Mkdir(filepath.Join(dir, "nested"), 0700))
	check(t, os.WriteFile(filepath.Join(dir, "nested", name), body, 0600))
	archive := fixture(t, dir, name)
	corrupt := bytes.Clone(archive)
	pos := bytes.Index(corrupt, body)
	if pos < 0 {
		t.Fatal("expected an uncompressed test payload")
	}
	corrupt[pos] ^= 1
	for _, tc := range []struct {
		name, want string
		data       []byte
	}{
		{"HTML", name, []byte("<html>")},
		{"truncated", name, archive[:pos+len(body)]},
		{"CRC", name, corrupt},
		{"wrong name", "other.csv", archive},
		{"unsafe", "../" + name, archive},
		{"nested", name, fixture(t, dir, "nested/"+name)},
		{"extra", name, fixture(t, dir, name, "extra.csv")},
		{"symlink", "link.csv", fixture(t, dir, "link.csv")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, err := Read(staged(t, tc.data), tc.want, func(r io.Reader) error { _, err := io.Copy(io.Discard, r); return err })
			var e *snapshot.Error
			if n != 0 || !errors.As(err, &e) || e.Code != "unsupported_format" {
				t.Fatalf("got %d, %v", n, err)
			}
		})
	}
}

func TestListingBudget(t *testing.T) {
	dir := t.TempDir()
	var names []string
	for i := 0; i < 24; i++ {
		name := strings.Repeat("a", 180) + string(rune('A'+i)) + ".csv"
		check(t, os.WriteFile(filepath.Join(dir, name), []byte("sample"), 0600))
		names = append(names, name)
	}
	f := staged(t, fixture(t, dir, names...))
	_, err := Read(f, names[0], func(io.Reader) error {
		t.Fatal("started decoding a denied archive")
		return nil
	})
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != "budget_exceeded" {
		t.Fatalf("expected a bounded listing error, got %v", err)
	}
}
