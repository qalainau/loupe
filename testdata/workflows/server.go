// Run with go run ./testdata/workflows. Each port is an independent test instance.
package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
)

//go:embed form.html
var form string

func main() {
	addr := flag.String("listen", "127.0.0.1:8419", "listen address")
	broken := flag.Bool("broken", false, "enable the demonstration regressions")
	flag.Parse()
	var mu sync.Mutex
	var saved string
	var exists bool
	http.HandleFunc("/_loupe/manifest.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, contract)
	})
	http.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.URL.Query().Get("q")) })
	http.HandleFunc("/record", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "GET":
		case "POST":
			exists = true
			saved = r.FormValue("name")
			if *broken {
				saved = ""
			}
		case "DELETE":
			exists = false
			saved = ""
		default:
			w.WriteHeader(405)
			return
		}
		if exists {
			w.Header().Set("X-Record-Exists", "1")
		}
		json.NewEncoder(w).Encode(saved)
	})
	http.HandleFunc("/once", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, "<!doctype html><script>const broken=%t</script>", *broken)
		fmt.Fprint(w, form)
	})
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("http://" + listener.Addr().String())
	log.Fatal(http.Serve(listener, nil))
}

const contract = `{"version":"1","routes":[{"name":"order","path":"/","field_validation":[
{"field":"name","control":"text","selector":"#name","editable":true},
{"field":"qty","control":"number","selector":"#qty","editable":true},
{"field":"price","control":"number","selector":"#price","editable":true},
{"field":"search","control":"search","selector":"#search","editable":true}],
"form":{"order_checks":[{"fields":["qty","price"],"values":{"qty":"3","price":"7"},"output":"#total","expected":"21"}],
"search_races":[{"field":"search","first":"A","latest":"AB","hold_path":"/search?q=A","latest_path":"/search?q=AB","output":"#result","expected":"AB"}],
"tab_order":["#name","#qty","#price"],
"persistence":{"absent":"#absent","fields":["name"],"save":"#save","saved":"#saved","reopen":"/","cleanup":"#remove","cleaned":"#cleaned"},
"actions":[{"name":"details","selector":"#open","modal":true,"dialog":"dialog","close_button":true,"close":"#close","restore_focus":true},{"name":"send","selector":"#once","single_request":{"method":"POST","path":"/once"}}]}}]}`
