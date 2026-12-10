package main

import (
	_ "embed"
	"flag"
	"fmt"
	"html/template"
	"log"
	"net"
	"net/http"
	"sync"
)

//go:embed manifest.json
var manifest []byte

func main() {
	addr := flag.String("listen", "127.0.0.1:8423", "listen address")
	broken := flag.Bool("broken", false, "enable duplicate creation, lost update, history and sequence regressions")
	flag.Parse()
	var mu sync.Mutex
	amount, note, count := "12", "Draft", 0
	seen := map[string]bool{}
	edit := template.Must(template.New("edit").Parse(`<title>Edit</title><h1>Edit</h1>
 <label>Amount <input id=amount type=number value="{{.Amount}}"></label><label>Note <input id=note value="{{.Note}}"></label>
 <button id=save>Save</button><span hidden id=saved>Saved</span>
 <script>const dirty=new Set();for(const el of [amount,note])el.oninput=()=>dirty.add(el);
 save.onclick=async()=>{const data=new URLSearchParams();for(const el of ({{.Broken}}?[amount,note]:dirty))data.set(el.id,el.value);await fetch('/edit',{method:'POST',body:data});saved.hidden=false}</script>`))
	http.HandleFunc("/_loupe/manifest.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(manifest)
	})
	http.HandleFunc("/orders", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "POST" {
			key := r.FormValue("key")
			if !seen[key] || *broken {
				count++
			}
			seen[key] = true
			w.WriteHeader(201)
			return
		}
		fmt.Fprintf(w, `<title>Orders</title><h1>Create an order and verify its receipt</h1><label>Name <input id=name></label><output id=count>%d</output><button id=create>Create</button><span id=lost hidden>Connection lost <button id=again>Retry</button></span><span id=saved hidden>Saved</span>
  <script>const key=crypto.randomUUID();create.onclick=again.onclick=async()=>{try{const r=await fetch('/orders',{method:'POST',body:new URLSearchParams({key,name:document.querySelector('#name').value})});if(!r.ok)throw Error();saved.hidden=false}catch{lost.hidden=false}}</script>`, count)
	})
	http.HandleFunc("/edit", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "POST" {
			r.ParseForm()
			if r.PostForm.Has("amount") {
				amount = r.FormValue("amount")
			}
			if r.PostForm.Has("note") {
				note = r.FormValue("note")
			}
			w.WriteHeader(204)
			return
		}
		edit.Execute(w, struct {
			Amount, Note string
			Broken       bool
		}{amount, note, *broken})
	})
	http.HandleFunc("/list", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<title>List</title><h1>Filter the inventory list</h1><input id=filter aria-label=Filter><a id=detail rel=bookmark href="/details">Item</a><script>filter.oninput=()=>sessionStorage.setItem('filter',filter.value);addEventListener('pageshow',()=>filter.value=%t?'':sessionStorage.getItem('filter')||'')</script>`, *broken)
	})
	http.HandleFunc("/details", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<title>Item</title><h1 id=item>Inventory item details and availability</h1>`)
	})
	http.HandleFunc("/toggles", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<title>Options</title><h1>Notification preferences for this account</h1><label><input id=a type=checkbox>A</label><label><input id=b type=checkbox>B</label><script>let previous='';document.onclick=e=>{if(!e.target.matches('input'))return;if(%t && previous==='a' && e.target.id==='b')e.preventDefault();previous=e.target.id}</script>`, *broken)
	})
	http.HandleFunc("/reset", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			w.WriteHeader(405)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		count = 0
		seen = map[string]bool{}
		amount, note = "12", "Draft"
		w.WriteHeader(204)
	})
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("http://" + l.Addr().String())
	log.Fatal(http.Serve(l, nil))
}
