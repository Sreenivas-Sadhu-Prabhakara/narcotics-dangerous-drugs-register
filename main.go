// Command narcotics-dangerous-drugs-register keeps the running-balance
// register a pharmacy or clinic has to keep for the controlled drugs it holds:
// what came in, what went out, to whom, on whose prescription, and what the
// balance therefore is.
//
// Three things about it are structural rather than decorative.
//
// The balance is never stored. Every figure the tool shows is worked out by
// replaying the entries from the beginning, so there is no balance field for
// anybody to edit into agreement with a shortfall.
//
// The log is append-only and hash-chained. Each entry carries the SHA-256 hash
// of the entry before it together with its own content, so altering or removing
// an entry breaks the chain at a point the tool will name. There is no edit and
// no delete: a mistake is corrected by appending a reversing entry that
// references the original and says why.
//
// It is one binary with no dependencies outside the Go standard library. It
// serves a small web interface on the loopback address and stores everything in
// a plain JSON file on the same machine. It makes no outbound network
// connection of any kind: no telemetry, no update check, no link to any
// regulator's system.
//
// It ships no drug list and asserts no schedule classification. Which
// substances sit in which schedule is set by notification and changes; the list
// is yours to populate from the instrument in front of you.
//
// This is a record-keeping aid. It is not legal advice and it does not make
// anyone compliant.
package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/narcotics-dangerous-drugs-register/internal/register"
)

//go:embed web
var webFiles embed.FS

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on; loopback only unless you deliberately change it")
	data := flag.String("data", "./narcotics-dangerous-drugs-register-data.json", "path to the local data file")
	flag.Parse()

	if err := run(*addr, *data); err != nil {
		log.Fatalf("narcotics-dangerous-drugs-register: %v", err)
	}
}

func run(addr, data string) error {
	store, err := OpenStore(data)
	if err != nil {
		return err
	}

	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		return fmt.Errorf("could not open the embedded interface: %w", err)
	}

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("could not listen on %s: %w", addr, err)
	}

	server := &http.Server{
		Handler:           NewServer(store, ui),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	out := log.New(os.Stdout, "", 0)
	out.Printf("Narcotics and dangerous drugs register")
	out.Printf("  open      http://%s", listener.Addr().String())
	out.Printf("  data file %s", store.Path())

	// The head hash commits to the whole register. Printing it at startup means
	// a keeper who writes it down can afterwards prove nothing was removed from
	// the end of the file.
	var head string
	var entries int
	store.Read(func(r *register.Register) {
		head, entries = r.HeadHash(), len(r.Entries)
	})
	out.Printf("  entries   %d, head hash %s", entries, head)
	out.Printf("  offline   nothing is sent anywhere; stop with Ctrl-C")

	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
