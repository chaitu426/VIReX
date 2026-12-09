// virex-server serves the Semantic Video API over HTTP for a directory of .virex files.
//
//	virex-server -dir ./videos -addr 127.0.0.1:8080
//
// Every NAME.virex in the directory is the video "NAME". The API is described by
// api/openapi.yaml, which the server also serves at /openapi.yaml. The server is
// read-only; uploads and background encoding arrive with Phase 4.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"time"

	"virex/api"
)

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	fs := flag.NewFlagSet("virex-server", flag.ContinueOnError)
	var (
		dir  = fs.String("dir", ".", "directory holding the .virex files")
		addr = fs.String("addr", "127.0.0.1:8080", "listen address (loopback by default: the API has no authentication)")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: virex-server [-dir DIR] [-addr HOST:PORT]")
		return 2
	}
	if st, err := os.Stat(*dir); err != nil || !st.IsDir() {
		fmt.Fprintf(os.Stderr, "virex-server: %s is not a directory\n", *dir)
		return 1
	}

	lib := api.NewDirLibrary(*dir)
	defer lib.Close()
	srv := &http.Server{
		Addr:              *addr,
		Handler:           api.New(lib).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      2 * time.Minute, // a frame decode can take a few seconds on a long GOP
		IdleTimeout:       2 * time.Minute,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	ids, _ := lib.List()
	log.Printf("virex-server: %d video(s) in %s, listening on http://%s (spec at /openapi.yaml)", len(ids), *dir, *addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(os.Stderr, "virex-server:", err)
		return 1
	}
	return 0
}
