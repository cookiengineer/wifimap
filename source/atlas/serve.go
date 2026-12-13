package atlas

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/protomaps/go-pmtiles/pmtiles"
)

// Server serves one local PMTiles archive over loopback HTTP. libshumate can
// consume the MVT tiles through a normal URL template.
type Server struct {
	Atlas   *Atlas
	URL     string
	TileURL string
	http    *http.Server
	ln      net.Listener
}

// Serve starts a loopback tile server for path. address defaults to
// 127.0.0.1:0.
func Serve(path, address string) (*Server, error) {
	if !strings.HasSuffix(strings.ToLower(path), ".pmtiles") {
		return nil, fmt.Errorf("atlas serve: expected a .pmtiles file")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(abs); err != nil {
		return nil, err
	}
	atlas, err := Load(abs)
	if err != nil {
		return nil, err
	}
	if address == "" {
		address = "127.0.0.1:0"
	}
	dir := filepath.Dir(abs)
	name := strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs))
	logger := log.New(io.Discard, "", 0)
	pmServer, err := pmtiles.NewServer("file://"+filepath.ToSlash(dir), "", logger, 64, "")
	if err != nil {
		return nil, err
	}
	pmServer.Start()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		pmServer.ServeHTTP(w, r)
	})
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	httpServer := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = httpServer.Serve(ln)
	}()

	server := &Server{
		Atlas: atlas,
		URL:   "http://" + ln.Addr().String() + "/" + name + "/",
		http:  httpServer,
		ln:    ln,
	}
	server.TileURL = server.URL + "{z}/{x}/{y}." + atlas.TileExtension()
	return server, nil
}

// Close shuts down the tile server.
func (s *Server) Close() error {
	if s == nil || s.http == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return s.http.Shutdown(ctx)
}
