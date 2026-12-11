// Command ct-gateway runs the Community Tokens gateway (serve) and changes its database from the
// server's shell (admin).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/store"
)

const (
	defaultDB       = "/var/lib/ct/ct.db"
	shutdownTimeout = 15 * time.Second
)

const usage = `usage:
  ct-gateway serve [--db PATH] [--listen 127.0.0.1:8080] [--internal-listen 127.0.0.1:8081] [--dl DIR] [--domain communitytokens.org]
  ct-gateway admin [--db PATH] COMMAND (run "ct-gateway admin" for the commands)`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(os.Args[2:])
	case "admin":
		err = admin(os.Args[2:])
	case "help", "-h", "--help":
		fmt.Println(usage)
		return
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ct-gateway:", err)
		os.Exit(1)
	}
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	db := fs.String("db", defaultDB, "SQLite database")
	listen := fs.String("listen", "127.0.0.1:8080", "public listener, behind Caddy")
	internalListen := fs.String("internal-listen", "127.0.0.1:8081", "internal listener: Caddy's on-demand TLS ask")
	dl := fs.String("dl", "", "directory holding install.sh and the agent binaries")
	domain := fs.String("domain", "communitytokens.org", "apex domain; boxes are <box>.<domain>")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("serve takes no arguments, got %q", fs.Args())
	}

	st, err := store.Open(*db)
	if err != nil {
		return err
	}
	hub := gateway.NewHub(st, time.Now)
	proxy := gateway.NewProxy(hub)
	proxy.Domain, proxy.AllowOrigin = *domain, "https://"+*domain
	gw := gateway.NewGateway(hub, proxy)
	gw.DLDir = *dl

	pubLn, err := net.Listen("tcp", *listen)
	if err != nil {
		st.Close()
		return err
	}
	intLn, err := net.Listen("tcp", *internalListen)
	if err != nil {
		pubLn.Close()
		st.Close()
		return err
	}
	pub, internal := newServer(gw), newServer(gw.Internal())
	errc := make(chan error, 2)
	go func() { errc <- pub.Serve(pubLn) }()
	go func() { errc <- internal.Serve(intLn) }()
	log.Printf("serving %s on %s, internal on %s", *domain, pubLn.Addr(), intLn.Addr())

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	var serveErr error
	select {
	case <-ctx.Done():
		log.Printf("shutting down")
	case serveErr = <-errc:
		log.Printf("listener stopped: %v", serveErr)
	}
	// Agents first: relays still running end with "box went offline" and write their ledger rows.
	// Then the listeners wait for their handlers. Then the store, which nothing uses any more.
	hub.Close()
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	for _, s := range []*http.Server{pub, internal} {
		if err := s.Shutdown(sctx); err != nil {
			log.Printf("shutdown: %v", err)
			s.Close()
		}
	}
	if err := st.Close(); err != nil {
		log.Printf("closing the database: %v", err)
	}
	log.Printf("stopped")
	return serveErr
}

// newServer leaves WriteTimeout at zero: a relayed answer streams for up to 10 minutes.
func newServer(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
}

func admin(args []string) error {
	fs := flag.NewFlagSet("admin", flag.ContinueOnError)
	db := fs.String("db", defaultDB, "SQLite database the gateway serves from")
	fs.Usage = func() { fmt.Fprintln(fs.Output(), gateway.AdminUsage) }
	if err := fs.Parse(args); err != nil {
		return err
	}
	if _, err := os.Stat(*db); err != nil { // never create a fresh database from a mistyped path
		return fmt.Errorf("no database at %s: %w", *db, err)
	}
	st, err := store.Open(*db)
	if err != nil {
		return err
	}
	defer st.Close()
	return gateway.Admin(st, fs.Args(), os.Stdout)
}
