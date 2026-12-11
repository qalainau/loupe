// Run with go run ./testdata/probe --listen 127.0.0.1:8431, then open /?bug=esc-keeps (or drag-commits, menu-stuck,
// undo-broken, throws, ime-enter-commits, drag-commits-late) to see the edit probe catch one broken editing rule.
package main

import (
	_ "embed"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"
)

//go:embed index.html
var page string

func main() {
	address := flag.String("listen", "127.0.0.1:8431", "HTTP listen address")
	flag.Parse()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, page)
	})
	mux.HandleFunc("POST /save", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond) // a server that answers after a moment
		w.WriteHeader(http.StatusNoContent)
	})
	listener, err := net.Listen("tcp", *address)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("http://" + listener.Addr().String())
	log.Fatal(http.Serve(listener, mux))
}
