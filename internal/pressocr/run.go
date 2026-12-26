package pressocr

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type runner struct{ dir, tessdata string }
type tool struct{ name, path, version string }

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }

type limitedOutput struct {
	buf      bytes.Buffer
	limit    int
	exceeded bool
	cancel   context.CancelFunc
}

func (o *limitedOutput) Write(p []byte) (int, error) {
	if len(p) > o.limit-o.buf.Len() {
		o.exceeded = true
		o.cancel()
		return 0, fail("budget_exceeded", "converter output limit reached")
	}
	return o.buf.Write(p)
}

// Commands read stdin in an empty private directory. Only explicitly named
// local tools are resolved. Neither input names nor publisher content is
// passed to a shell, used as arguments or interpolated into errors.
func (r runner) command(ctx context.Context, t tool, input []byte, limit int, args ...string) ([]byte, []byte, error) {
	child, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(child, t.path, args...)
	cmd.Dir = r.dir
	cmd.Env = []string{"LC_ALL=C", "TZ=UTC", "HOME=" + r.dir, "TMPDIR=" + r.dir, "OMP_THREAD_LIMIT=1"}
	if t.name == "tesseract" && r.tessdata != "" {
		cmd.Env = append(cmd.Env, "TESSDATA_PREFIX="+r.tessdata)
	}
	cmd.WaitDelay = 2 * time.Second
	out, diag := limitedOutput{limit: limit, cancel: cancel}, limitedOutput{limit: 64 << 10, cancel: cancel}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(input), &out, &diag
	err := cmd.Run()
	if ctx.Err() == context.Canceled {
		return nil, nil, ctx.Err()
	}
	if out.exceeded || diag.exceeded {
		return nil, nil, fail("budget_exceeded", t.name+" output is too large")
	}
	if child.Err() != nil {
		return nil, nil, fail("budget_exceeded", t.name+" timed out")
	}
	if err != nil {
		if cmd.Process == nil {
			return nil, nil, fail("missing_dependency", "could not start "+t.name)
		}
		return nil, nil, fail("extraction_failed", t.name+" failed, check the selected pages, format and local installation")
	}
	return out.buf.Bytes(), diag.buf.Bytes(), nil
}

var (
	release       = regexp.MustCompile(`^[0-9][0-9A-Za-z.+_-]{0,47}$`)
	visionRelease = regexp.MustCompile(`^[0-9]{1,3} macOS [0-9.]{1,18} revision [0-9]{1,4}$`)
)

func (r runner) resolve(ctx context.Context, name string) (tool, error) {
	var arg, prefix string
	switch name {
	case "tesseract":
		arg, prefix = "--version", "tesseract "
	case "civic-press-vision":
		arg, prefix = "--version", "civic-press-vision "
	case "pdftotext", "pdftoppm":
		arg, prefix = "-v", name+" version "
	default:
		return tool{}, fail("invalid_request", "unsupported converter")
	}
	notFound := fail("missing_dependency", "install "+name+" on an absolute PATH outside the working directory")
	path, err := exec.LookPath(name)
	if err != nil || !filepath.IsAbs(path) {
		return tool{}, notFound
	}
	cwd, err := os.Stat(".")
	if err != nil {
		return tool{}, notFound
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return tool{}, notFound
	}
	for _, candidate := range []string{path, real} {
		parent, err := os.Stat(filepath.Dir(candidate))
		if err != nil || os.SameFile(cwd, parent) {
			return tool{}, notFound
		}
	}
	t := tool{name: name, path: real}
	out, diag, err := r.command(ctx, t, nil, 16<<10, arg)
	if err != nil {
		return tool{}, err
	}
	if name == "pdftotext" || name == "pdftoppm" {
		out = diag
	}
	first, _, _ := strings.Cut(string(out), "\n")
	v, ok := strings.CutPrefix(strings.TrimSpace(first), prefix)
	if !ok || name == "civic-press-vision" && !visionRelease.MatchString(v) || name != "civic-press-vision" && !release.MatchString(v) {
		return tool{}, fail("missing_dependency", "unexpected "+name+" version response")
	}
	t.version = v
	return t, nil
}

func (r runner) checkLanguages(ctx context.Context, t tool, language string) error {
	arg := "--list-langs"
	if t.name == "civic-press-vision" {
		arg = "--languages"
	}
	out, _, err := r.command(ctx, t, nil, 64<<10, arg)
	if err != nil {
		return err
	}
	available := strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
	for _, s := range strings.Split(language, "+") {
		if !slices.Contains(available, s) {
			return fail("missing_dependency", "requested language is unavailable in "+t.name)
		}
	}
	return nil
}
