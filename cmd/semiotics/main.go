// Command semiotics publishes a Git repository of Markdown notes as a web site.
// The specification is SPEC.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // the image has no time zone files

	"github.com/loganrf/semiotics/internal/build"
	"github.com/loganrf/semiotics/internal/certs"
	"github.com/loganrf/semiotics/internal/config"
	"github.com/loganrf/semiotics/internal/gitsync"
	"github.com/loganrf/semiotics/internal/lfs"
	"github.com/loganrf/semiotics/internal/logging"
	"github.com/loganrf/semiotics/internal/preview"
	"github.com/loganrf/semiotics/internal/server"
	"github.com/loganrf/semiotics/internal/service"
	"github.com/loganrf/semiotics/internal/version"
)

// Exit codes (section 16.5).
const (
	exitOK    = 0
	exitBuild = 1
	exitUsage = 2
)

const usage = `semiotics publishes a Git repository of Markdown notes as a web site.

Usage:
  semiotics serve                     Run the full service (default).
  semiotics build --source <dir> --out <dir> [--domain <d>] [--strict]
                                      Make one build from a local folder.
  semiotics check --source <dir> [--strict]
                                      Do a build without output files.
  semiotics preview --source <dir> [--port <p>] [--host <addr>]
                                      Serve a local folder. Make a new build
                                      when a file changes.
  semiotics healthcheck               Exit with 0 if the server is healthy.
  semiotics version                   Write the version.

The configuration comes from SEMIOTICS_* environment variables (SPEC.md, section 6).
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "serve":
		return serve(stderr, stdout)
	case "build":
		return localBuild(args, true, stdout, stderr)
	case "check":
		return localBuild(args, false, stdout, stderr)
	case "preview":
		return runPreview(args, stderr)
	case "healthcheck":
		return healthcheck(stderr)
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, "semiotics", version.Version)
		return exitOK
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
		return exitOK
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", cmd, usage)
		return exitUsage
	}
}

func serve(stdout, _ io.Writer) int {
	env, errs := config.LoadEnv(config.OSLookup, config.ModeServe)
	log := logging.New(stdout, envOr(env, func(e *config.Env) string { return e.LogFormat }),
		envOr(env, func(e *config.Env) string { return e.LogLevel }))
	if len(errs) > 0 {
		// CFG-7: write all problems, then stop.
		for _, err := range errs {
			log.Error(err.Error(), "component", "config")
		}
		return exitUsage
	}
	log.Info("semiotics start", "component", "config", "version", version.Version,
		"repo", config.RedactURL(env.RepoURL), "domain", env.Domain, "port", env.Port)

	for _, d := range []string{env.DataDir, filepath.Join(env.DataDir, "state")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			log.Error("cannot make the data folder: the user ID 65532 must be able to write to it",
				"component", "config", "path", d, "err", err)
			return exitUsage
		}
	}
	store, err := build.NewStore(filepath.Join(env.DataDir, "builds"), env.Retention)
	if err != nil {
		log.Error("cannot open the build folder", "component", "config", "err", err)
		return exitUsage
	}
	srv := &server.Server{Env: env, Log: log, Store: store}
	// OPS-7: serve the previous live build at once.
	if live, err := server.LoadLive(store); err == nil {
		srv.SetLive(live)
		log.Info("serving the previous build", "component", "build", "build_id", live.ID, "commit", live.Manifest.Commit)
	}
	svc := service.New(env, log, store, srv)

	newServer := func(h http.Handler) *http.Server {
		return &http.Server{
			Handler:           h,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       60 * time.Second,
			IdleTimeout:       120 * time.Second,
			MaxHeaderBytes:    64 << 10,
			ErrorLog:          slog.NewLogLogger(log.With("component", "http").Handler(), slog.LevelWarn),
		}
	}
	// HTTP-1: all addresses.
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(env.Port))
	if err != nil {
		log.Error("cannot listen", "component", "http", "port", env.Port, "err", err)
		return exitUsage
	}
	hs := newServer(srv)
	var tlsServer *http.Server
	var tlsLn net.Listener
	if env.TLSMode == "acme" {
		// Section 15.1: HTTPS on SEMIOTICS_TLS_PORT, and HTTP redirects to HTTPS.
		mgr, err := certs.New(env, log)
		if err != nil {
			log.Error("cannot make the certificate folder", "component", "tls", "err", err)
			return exitUsage
		}
		if tlsLn, err = net.Listen("tcp", ":"+strconv.Itoa(env.TLSPort)); err != nil {
			log.Error("cannot listen", "component", "http", "port", env.TLSPort, "err", err)
			return exitUsage
		}
		hs.Handler = mgr.HTTPHandler(srv)
		tlsServer = newServer(srv)
		tlsServer.TLSConfig = mgr.TLSConfig()
		srv.Status = func() any {
			st := svc.Status()
			st.TLS = mgr.Status()
			return st
		}
		go mgr.Prepare()
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	httpDone := make(chan error, 2)
	go func() { httpDone <- hs.Serve(ln) }()
	log.Info("listening", "component", "http", "addr", ln.Addr().String())
	if tlsServer != nil {
		go func() { httpDone <- tlsServer.ServeTLS(tlsLn, "", "") }()
		log.Info("listening for HTTPS", "component", "http", "addr", tlsLn.Addr().String())
	}
	shutdown := func() {
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var wg sync.WaitGroup
		for _, s := range []*http.Server{hs, tlsServer} {
			if s != nil {
				wg.Add(1)
				go func() { defer wg.Done(); s.Shutdown(sctx) }()
			}
		}
		wg.Wait()
	}

	svcDone := make(chan struct{})
	go func() {
		svc.Run(ctx)
		close(svcDone)
	}()

	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	for {
		select {
		case sig := <-sigs:
			if sig == syscall.SIGHUP {
				log.Info("SIGHUP: sync and build", "component", "sync")
				svc.Trigger("signal", true) // TRIG-4
				continue
			}
			log.Info("stopping", "component", "http", "signal", sig.String())
			stop()
			shutdown()
			<-svcDone
			log.Info("stopped", "component", "http")
			return exitOK
		case err := <-httpDone:
			if errors.Is(err, http.ErrServerClosed) {
				return exitOK
			}
			log.Error("HTTP server stopped", "component", "http", "err", err)
			stop()
			shutdown()
			<-svcDone
			return exitBuild
		}
	}
}

func envOr(env *config.Env, f func(*config.Env) string) string {
	if env == nil {
		return ""
	}
	return f(env)
}

// localBuild runs "semiotics build" (write=true) and "semiotics check".
func localBuild(args []string, write bool, stdout, stderr io.Writer) int {
	name := "check"
	if write {
		name = "build"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	source := fs.String("source", "", "folder with the notes (a Git working tree or a plain folder)")
	strict := fs.Bool("strict", false, "change warnings into errors")
	var out, domain *string
	if write {
		out = fs.String("out", "", "output folder: semiotics writes site/ and manifest.json into it")
		domain = fs.String("domain", "", "domain for absolute URLs (default localhost)")
	}
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}
	if *source == "" || write && *out == "" {
		fmt.Fprintf(stderr, "semiotics %s: --source is necessary", name)
		if write {
			fmt.Fprint(stderr, ", and --out is necessary")
		}
		fmt.Fprintln(stderr)
		return exitUsage
	}
	env, errs := config.LoadEnv(config.OSLookup, config.ModeLocal)
	if len(errs) > 0 {
		for _, err := range errs {
			fmt.Fprintln(stderr, "config:", err)
		}
		return exitUsage
	}
	if write && *domain != "" {
		env.Domain = *domain
	}
	if *strict {
		env.Strict = true
	}
	log := logging.New(stderr, env.LogFormat, env.LogLevel)
	src, err := filepath.Abs(*source)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitUsage
	}
	if st, err := os.Stat(src); err != nil || !st.IsDir() {
		fmt.Fprintf(stderr, "--source %s is not a folder\n", *source)
		return exitUsage
	}

	in := build.Input{RepoRoot: src, Env: env, Write: write, Logger: log, BuildKey: "local"}
	if env.GitLFS {
		in.LFS = lfs.LocalFetcher(src) // LFS-11: no network
	}
	// DATE-3: dates come from Git only if the source is in a Git working tree.
	dates := gitsync.NewDates()
	if err := dates.Update(context.Background(), src); err == nil {
		in.Dates = dates.Lookup
		in.Commit = dates.Head()
	} else {
		log.Debug("no Git history: notes without date properties have no dates", "component", "build", "err", err)
	}
	if write {
		dir, err := filepath.Abs(*out)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return exitUsage
		}
		if err := prepareOut(dir, src); err != nil {
			fmt.Fprintln(stderr, err)
			return exitUsage
		}
		in.OutDir = dir
	}
	in.BuildID = (&build.Store{}).NewID(in.Commit, time.Now())
	start := time.Now()
	res := build.Run(in)
	blog := log.With("component", "build")
	prefix := ""
	if !write {
		prefix = "check "
	}
	service.LogDiagnostics(blog, res)
	if !res.OK() {
		blog.Error(prefix+"failed", "errors", len(res.Errors), "warnings", len(res.Warnings),
			"duration_ms", time.Since(start).Milliseconds())
		return exitBuild
	}
	blog.Info(prefix+"complete", "notes", res.Manifest.Notes, "attachments", res.Manifest.Attachments,
		"pages", res.Manifest.Pages, "warnings", len(res.Warnings), "duration_ms", time.Since(start).Milliseconds())
	if write {
		fmt.Fprintln(stdout, filepath.Join(in.OutDir, build.SiteDir))
	}
	return exitOK
}

// prepareOut deletes the files of an earlier build in the output folder. It
// refuses a folder that has other files, and a folder that contains the source.
func prepareOut(dir, src string) error {
	if rel, err := filepath.Rel(dir, src); err == nil && !strings.HasPrefix(rel, "..") {
		return fmt.Errorf("--out %s contains the source folder: use a different folder", dir)
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return os.MkdirAll(dir, 0o755)
	}
	if err != nil {
		return err
	}
	known := map[string]bool{build.SiteDir: true, build.CompressedDir: true, build.ManifestFile: true}
	for _, e := range entries {
		if !known[e.Name()] {
			return fmt.Errorf("--out %s contains %s: use an empty folder or the folder of an earlier build", dir, e.Name())
		}
	}
	for name := range known {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// healthcheck asks the local server for /_semiotics/health (OPS-5).
func healthcheck(stderr io.Writer) int {
	port := 8080
	if v, ok := os.LookupEnv("SEMIOTICS_PORT"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			fmt.Fprintln(stderr, "SEMIOTICS_PORT is not an integer")
			return exitBuild
		}
		port = n
	}
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/_semiotics/health")
	if err != nil {
		fmt.Fprintln(stderr, "unhealthy:", err)
		return exitBuild
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(stderr, "unhealthy: status", resp.StatusCode)
		return exitBuild
	}
	return exitOK
}

// runPreview runs "semiotics preview" (section 16.5).
func runPreview(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	source := fs.String("source", "", "folder with the notes (a Git working tree or a plain folder)")
	port := fs.Int("port", 0, "TCP port (default SEMIOTICS_PORT, or 8080)")
	host := fs.String("host", "127.0.0.1", "address to listen on; use 0.0.0.0 in a container")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected argument %q\n", fs.Arg(0))
		return exitUsage
	}
	if *source == "" {
		fmt.Fprintln(stderr, "semiotics preview: --source is necessary")
		return exitUsage
	}
	env, errs := config.LoadEnv(config.OSLookup, config.ModeLocal)
	if len(errs) > 0 {
		for _, err := range errs {
			fmt.Fprintln(stderr, "config:", err)
		}
		return exitUsage
	}
	if *port != 0 {
		if *port < 1 || *port > 65535 {
			fmt.Fprintf(stderr, "--port %d is not a valid TCP port\n", *port)
			return exitUsage
		}
		env.Port = *port
	}
	// Absolute URLs go to the preview, unless SEMIOTICS_DOMAIN has a value.
	if v, ok := os.LookupEnv("SEMIOTICS_DOMAIN"); !ok || strings.TrimSpace(v) == "" {
		env.Domain = "localhost"
		if env.Port != 80 {
			env.Domain += ":" + strconv.Itoa(env.Port)
		}
	}
	src, err := filepath.Abs(*source)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitUsage
	}
	if st, err := os.Stat(src); err != nil || !st.IsDir() {
		fmt.Fprintf(stderr, "--source %s is not a folder\n", *source)
		return exitUsage
	}
	log := logging.New(stderr, env.LogFormat, env.LogLevel)
	ln, err := net.Listen("tcp", net.JoinHostPort(*host, strconv.Itoa(env.Port)))
	if err != nil {
		fmt.Fprintln(stderr, "cannot listen:", err)
		return exitUsage
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := preview.Run(ctx, preview.Options{Source: src, Env: env, Log: log, Listener: ln}); err != nil {
		fmt.Fprintln(stderr, "preview:", err)
		return exitUsage
	}
	log.Info("stopped", "component", "http")
	return exitOK
}
