package stdio

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

// Transport is configured only by the process owner. Stdio is the zero value.
type Transport struct {
	HTTP string
}

func (t *Transport) Register(fs *flag.FlagSet) {
	fs.Func("http", "serve /mcp at 127.0.0.1:PORT with CIVIC_MCP_TOKEN instead of stdio", func(s string) error {
		ap, err := netip.ParseAddrPort(s)
		if err != nil || ap.Addr().String() != "127.0.0.1" || ap.Port() == 0 || ap.String() != s || t.HTTP != "" {
			return errors.New("expected a single 127.0.0.1:PORT")
		}
		t.HTTP = s
		return nil
	})
}

var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{32,128}$`)

func (t Transport) Serve(ctx context.Context, root string, tools []module.Tool) error {
	if t.HTTP == "" {
		if err := Serve(ctx, root, tools); err != nil {
			return errors.New("stdio server stopped with an error")
		}
		return nil
	}
	token := os.Getenv("CIVIC_MCP_TOKEN")
	if !tokenPattern.MatchString(token) {
		return errors.New("set CIVIC_MCP_TOKEN to a private 32–128 character unpadded base64url token")
	}
	// Recheck before binding, even if a caller did not use Register.
	ap, err := netip.ParseAddrPort(t.HTTP)
	if err != nil || ap.Addr().String() != "127.0.0.1" || ap.Port() == 0 || ap.String() != t.HTTP {
		return errors.New("invalid loopback endpoint")
	}
	l, err := net.Listen("tcp4", t.HTTP)
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %w", t.HTTP, err)
	}
	s := &http.Server{
		Handler:           localHandler(newServer(root, tools), t.HTTP, token),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 6 * time.Minute,
		IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	stop := context.AfterFunc(ctx, func() { s.Close() })
	defer stop()
	err = s.Serve(l)
	if errors.Is(err, http.ErrServerClosed) && ctx.Err() != nil {
		return nil
	}
	return err
}

const maxEnvelope = 64 << 10

func localHandler(server *mcp.Server, addr, token string) http.Handler {
	// Stateless JSON responses use the Streamable HTTP POST transport. No
	// resumable sessions, server-initiated requests or standalone SSE stream.
	rpc := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	// The separate shared reader limit also applies to every tool invocation.
	limit := make(chan struct{}, 8)
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		origin := r.Header.Values("Origin")
		if r.Host != addr || len(origin) > 1 || (len(origin) == 1 && origin[0] != "http://"+addr) {
			http.Error(w, "forbidden origin or host", http.StatusForbidden)
			return
		}
		if r.URL.Path != "/mcp" || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		if len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare(want, []byte(r.Header.Get("Authorization"))) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="civic-data-mcp"`)
			http.Error(w, "bearer token required", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "use POST", http.StatusMethodNotAllowed)
			return
		}
		if r.ContentLength > maxEnvelope {
			http.Error(w, "MCP request too large", http.StatusRequestEntityTooLarge)
			return
		}
		select {
		case limit <- struct{}{}:
			defer func() { <-limit }()
		default:
			http.Error(w, "server busy", http.StatusTooManyRequests)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEnvelope))
		if err != nil {
			var limitErr *http.MaxBytesError
			if errors.As(err, &limitErr) {
				http.Error(w, "MCP request too large", http.StatusRequestEntityTooLarge)
			} else {
				http.Error(w, "invalid MCP body", http.StatusBadRequest)
			}
			return
		}
		// One operation per envelope, including on legacy protocol versions.
		if !bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) || !jsoncheck.UniqueJSON(body) {
			http.Error(w, "expected one JSON-RPC object", http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		rpc.ServeHTTP(w, r)
	})
}
