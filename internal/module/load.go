package module

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Info omits operator-controlled paths. The executable digest identifies
// this installation, independently of the provider's self-reported version.
type Info struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	SHA256  string   `json:"sha256"`
	Tools   []string `json:"tools"`
}

const (
	maxModules       = 24
	maxExec          = 256 << 20
	maxTotalManifest = 8 << 20
	maxTotalTools    = 128
)

type executable struct {
	path, digest string
	settings     *settings
}

// pin rejects PATH lookups and non-regular files. Trust in the installed
// executable and its directory is an operator decision. A digest check
// detects accidental replacement, not hostile filesystem races.
func pin(path string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", fmt.Errorf("module must be a clean absolute path")
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 || st.Size() < 1 || st.Size() > maxExec {
		return "", fmt.Errorf("expected a regular executable module of at most 256 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("cannot open module")
	}
	defer f.Close()
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(f, maxExec+1)); err != nil || n != st.Size() {
		return "", fmt.Errorf("cannot verify module size")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Refuse excess output without retaining it or letting a child pipe block.
type boundedBuffer struct {
	buf      bytes.Buffer
	limit    int
	exceeded bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.limit {
		b.exceeded = true
		return 0, fmt.Errorf("provider response too large")
	}
	return b.buf.Write(p)
}

func failure(code, message string) error { return &snapshot.Error{Code: code, Message: message} }

func (e executable) call(ctx context.Context, root, op string, input []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	hash, err := pin(e.path)
	if err != nil || e.digest != hash {
		return nil, failure("module_changed", "module executable changed, restart after reviewing the installation")
	}
	timeout, limit := 5*time.Minute, MaxResponse
	args := []string{"-store", root, op}
	if op == "schemas" {
		timeout, limit = 15*time.Second, MaxManifest
		args = []string{"schemas"}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.path, args...)
	// No shell, inherited login environment, client-supplied flags or store
	// selection. Providers are trusted native software, not sandboxed plugins.
	cmd.Env = []string{"LANG=C", "TZ=UTC"}
	if e.settings != nil {
		raw, err := json.Marshal(e.settings)
		if err != nil || len(raw) > maxSettings {
			return nil, failure("budget_exceeded", "provider configuration exceeds limit")
		}
		cmd.Env = append(cmd.Env, settingsKey+"="+string(raw))
	}
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdin = bytes.NewReader(input)
	out, diag := &boundedBuffer{limit: limit + 1}, &boundedBuffer{limit: 4096}
	cmd.Stdout = out
	cmd.Stderr = diag
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, failure("module_timeout", "module call canceled or timed out")
	}
	if out.exceeded || diag.exceeded || len(bytes.TrimSpace(out.buf.Bytes())) > limit {
		return nil, failure("budget_exceeded", "module exceeded its output limit")
	}
	if err != nil {
		var se snapshot.Error
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && out.buf.Len() == 0 && jsoncheck.UniqueJSON(diag.buf.Bytes()) && json.Unmarshal(diag.buf.Bytes(), &se) == nil && Identifier.MatchString(se.Code) && len(se.Message) > 0 && len(se.Message) <= 512 && !strings.Contains(se.Message, e.path) && (root == "" || !strings.Contains(se.Message, root)) {
			return nil, &se
		}
		return nil, failure("module_error", "module process failed")
	}
	return bytes.TrimSpace(out.buf.Bytes()), nil
}

func (e executable) bind(tool Tool, store string) (Tool, error) {
	if !Identifier.MatchString(tool.Name) || strings.TrimSpace(tool.Description) == "" || len(tool.Description) > 4096 ||
		tool.Input == nil || tool.Input.Type != "object" || tool.Output == nil || tool.Output.Type != "object" {
		return Tool{}, fmt.Errorf("invalid descriptor")
	}
	in, err := tool.Input.Resolve(nil)
	if err != nil {
		return Tool{}, fmt.Errorf("invalid input schema")
	}
	out, err := tool.Output.Resolve(nil)
	if err != nil {
		return Tool{}, fmt.Errorf("invalid output schema")
	}
	name := tool.Name
	invoke := func(ctx context.Context, root string, b []byte) (any, error) {
		if err := ValidateRequest(in, b); err != nil {
			return nil, err
		}
		if store != "" {
			root = store
		}
		response, err := e.call(ctx, root, name, b)
		if err != nil {
			return nil, err
		}
		var data map[string]any
		var rowPath []string
		if name == "preview_dataset" {
			rowPath = []string{"rows"}
		}
		if !jsoncheck.UniqueRecordJSON(response, rowPath...) || json.Unmarshal(response, &data) != nil || data == nil || out.Validate(data) != nil {
			return nil, failure("invalid_module_response", "module result does not match its output schema")
		}
		// Forward verified original bytes, preserving decimal and integer precision.
		return json.RawMessage(response), nil
	}
	tool.RunContext = invoke
	tool.Run = func(root string, b []byte) (any, error) { return invoke(context.Background(), root, b) }
	return tool, nil
}

// Load reads every manifest before publishing any tools. No user arguments
// are used in discovery and unknown store assignments fail startup.
func Load(ctx context.Context, specs []Spec, stores map[string]string, builtins []string) ([]Tool, []Info, error) {
	return load(ctx, specs, stores, builtins, nil, "", nil, nil)
}

// Compose binds provider handlers once the effective store and complete local
// tool selection are known. The shell environment is never forwarded.
func Compose(ctx context.Context, specs []Spec, stores map[string]string, builtin []Tool, root string, packs []PackSpec, derive func([]Tool) []Tool) ([]Tool, []Info, error) {
	var names []string
	for _, t := range builtin {
		names = append(names, t.Name)
	}
	return load(ctx, specs, stores, names, builtin, root, packs, derive)
}

func load(ctx context.Context, specs []Spec, stores map[string]string, builtins []string, builtin []Tool, root string, packs []PackSpec, derive func([]Tool) []Tool) ([]Tool, []Info, error) {
	if len(specs) > maxModules {
		return nil, nil, fmt.Errorf("at most %d modules", maxModules)
	}
	names := map[string]bool{}
	reserved := map[string]bool{"schemas": true, "version": true, "import_table": true, "export_parquet": true, "export_result": true,
		"list_portals": true, "browse_portal": true, "search_portal": true, "query_portal": true, "describe_portal_dataset": true,
		"lock_modules": true, "prepare_dataset": true, "capture_portal": true, "acquire_resources": true, "acquire_source": true, "capture_archive": true, "search_events_online": true, "search_source_alternatives": true, "search_missing_sources": true, "build_source_package": true, "search_archive_images": true, "capture_archive_image": true, "search_orthophotos": true, "capture_orthophoto": true, "capture_cadastre": true, "import_orthophoto": true, "import_cadastre": true, "export_source_handoff": true, "record_archive_permission": true, "import_archive_image": true, "capture_newspaper": true, "import_newspaper": true, "index_newspapers": true, "search_ahcb": true, "search_uab_press": true, "fetch_uab_press": true, "import_uab_press": true, "import_history_reference": true, "prepare_gtfs": true, "capture_gtfs": true}
	for _, name := range builtins {
		reserved[name] = true
	}
	for name, root := range stores {
		if !Identifier.MatchString(name) || !filepath.IsAbs(root) {
			return nil, nil, fmt.Errorf("expected module name and absolute store path")
		}
	}
	var tools []Tool
	modules := []Info{}
	total := 0
	packReaders := 0
	hosts := map[string]*settings{}
	roots := map[string]string{}
	base, err := filepath.Abs(root)
	if err != nil {
		return nil, nil, err
	}
	for _, t := range builtin {
		roots[t.Name] = base
	}
	for i, spec := range specs {
		path := spec.Path
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		sum, err := pin(path)
		if err != nil {
			return nil, nil, fmt.Errorf("module %d: %w", i+1, err)
		}
		if spec.SHA256 != "" && spec.SHA256 != sum {
			return nil, nil, fmt.Errorf("module %d digest mismatch", i+1)
		}
		e := executable{path: path, digest: sum}
		raw, err := e.call(ctx, "", "schemas", nil)
		if err != nil {
			return nil, nil, fmt.Errorf("module %d discovery failed: %w", i+1, err)
		}
		total += len(raw)
		var m Manifest
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if total > maxTotalManifest || !jsoncheck.UniqueJSON(raw) || dec.Decode(&m) != nil || m.Protocol != Protocol || !Identifier.MatchString(m.Name) || len(m.Version) > 64 || strings.TrimSpace(m.Version) == "" || len(m.Tools) == 0 || len(m.Tools) > MaxTools || len(tools)+len(m.Tools) > maxTotalTools {
			return nil, nil, fmt.Errorf("module %d: invalid or incompatible manifest", i+1)
		}
		if spec.Name != "" && m.Name != spec.Name {
			return nil, nil, fmt.Errorf("module %d name mismatch", i+1)
		}
		if names[m.Name] {
			return nil, nil, fmt.Errorf("duplicate module %q", m.Name)
		}
		names[m.Name] = true
		target := base
		if v := stores[m.Name]; v != "" {
			target = filepath.Clean(v)
		}
		if c := m.Capabilities; c != nil {
			e.settings = &settings{}
			if c.Packs {
				packReaders++
				e.settings.Files = packs
				if len(packs) > 0 {
					// Validate with the actual domain decoder before publishing any tools.
					again, err := e.call(ctx, "", "schemas", nil)
					if err != nil {
						return nil, nil, fmt.Errorf("module %s rejected the selected packs: %w", m.Name, err)
					}
					if !bytes.Equal(again, raw) {
						return nil, nil, fmt.Errorf("module %s changed its contract during pack validation", m.Name)
					}
				}
			}
			if c.Host {
				hosts[m.Name] = e.settings
			}
		}

		info := Info{Name: m.Name, Version: m.Version, SHA256: sum}
		for _, t := range m.Tools {
			if reserved[t.Name] || t.Name == "answer_query" || t.Name == "execute_plan" {
				return nil, nil, fmt.Errorf("duplicate or reserved tool %q", t.Name)
			}
			bound, err := e.bind(t, stores[m.Name])
			if err != nil {
				return nil, nil, fmt.Errorf("module %s: %w", m.Name, err)
			}
			reserved[t.Name] = true
			roots[t.Name] = target
			tools = append(tools, bound)
			info.Tools = append(info.Tools, t.Name)
		}
		modules = append(modules, info)
	}
	for name := range stores {
		if !names[name] {
			return nil, nil, fmt.Errorf("store assigned to an unloaded module %q", name)
		}
	}
	if len(packs) != 0 && packReaders == 0 {
		return nil, nil, fmt.Errorf("no selected provider accepts metadata packs")
	}
	// Derived operations are bound to the planner's store. They can
	// dispatch only to tools in the same scope, even for custom providers.
	if derive != nil && roots["plan_query"] != "" {
		target := roots["plan_query"]
		var same []Tool
		for _, t := range tools {
			if roots[t.Name] == target {
				same = append(same, t)
			}
		}
		for _, t := range derive(same) {
			if reserved[t.Name] || len(tools) >= maxTotalTools {
				return nil, nil, fmt.Errorf("cannot register host operation %s", t.Name)
			}
			reserved[t.Name] = true
			roots[t.Name] = target
			tools = append(tools, t)
		}
	}
	for name, s := range hosts {
		target := base
		if v := stores[name]; v != "" {
			target = filepath.Clean(v)
		}
		var same []Tool
		for _, list := range [][]Tool{builtin, tools} {
			for _, t := range list {
				if roots[t.Name] == target {
					s.Tools = append(s.Tools, t.Name)
					same = append(same, t)
				}
			}
		}
		raw, err := json.Marshal(same)
		if err != nil {
			return nil, nil, err
		}
		s.SchemaSHA256 = snapshot.Hash(raw)
		s.RegistrySHA256 = packHash(packs)
		if cfg, err := json.Marshal(s); err != nil || len(cfg) > maxSettings {
			return nil, nil, fmt.Errorf("provider configuration exceeds limit")
		}
	}
	return tools, modules, nil
}
