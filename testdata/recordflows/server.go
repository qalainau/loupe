// Run with go run ./testdata/recordflows --listen 127.0.0.1:0 [--broken].
package main

import (
	"embed"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
)

//go:embed *.html manifest.json
var files embed.FS

func main() {
	address := flag.String("listen", "127.0.0.1:8424", "HTTP listen address")
	broken := flag.Bool("broken", false, "enable the fixture regressions")
	flag.Parse()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /_loupe/manifest.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		http.ServeFileFS(w, r, files, "manifest.json")
	})
	mux.HandleFunc("GET /mode.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprintf(w, "const broken = %t;", *broken)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "<title>Record tests</title><h1>Record operation fixtures</h1>")
	})
	registerRecords(mux, *broken)

	listener, err := net.Listen("tcp", *address)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("http://" + listener.Addr().String())
	log.Fatal(http.Serve(listener, mux))
}
