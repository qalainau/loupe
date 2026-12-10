package main

import (
	"encoding/json"
	"html/template"
	"net/http"
	"path"
	"sync"
)

type validationRecord struct{ Code, Memo string }

type fixtureState struct {
	sync.Mutex
	rows        map[string]string
	copies      map[string][]string
	validation  []validationRecord
	autosave    map[string]string
	attachments map[string][]string
	uploadNames []string
}

func registerRecords(mux *http.ServeMux, broken bool) {
	db := &fixtureState{
		rows:        map[string]string{"A": "Oak", "B": "Pine", "C": "Willow", "D": "Maple", "E": "Birch"},
		copies:      map[string][]string{},
		autosave:    map[string]string{"first": "Draft A", "second": "Draft B"},
		attachments: map[string][]string{},
	}
	pages := template.Must(template.ParseFS(files, "*.html"))
	serve := func(name string, data func(*http.Request) any) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			db.Lock()
			defer db.Unlock()
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if err := pages.ExecuteTemplate(w, name+".html", data(r)); err != nil {
				panic(err)
			}
		}
	}
	mux.HandleFunc("GET /rows", serve("rows", func(*http.Request) any { return db.rows }))
	mux.HandleFunc("POST /api/rows", func(w http.ResponseWriter, r *http.Request) {
		db.Lock()
		defer db.Unlock()
		key := r.FormValue("key")
		if _, ok := db.rows[key]; !ok {
			http.Error(w, "unknown record", 400)
			return
		}
		db.rows[key] = r.FormValue("value")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /drag", serve("drag", func(*http.Request) any { return nil }))
	mux.HandleFunc("GET /copy/{variant}", serve("copy", func(r *http.Request) any {
		return db.copies[r.PathValue("variant")]
	}))
	mux.HandleFunc("POST /api/copy/{variant}", func(w http.ResponseWriter, r *http.Request) {
		db.Lock()
		defer db.Unlock()
		variant := r.PathValue("variant")
		db.copies[variant] = append(db.copies[variant], "Sample item")
		if broken && variant == "keyboard" {
			db.copies[variant] = append(db.copies[variant], "Sample item")
		}
		json.NewEncoder(w).Encode(db.copies[variant])
	})
	mux.HandleFunc("GET /validation", serve("validation", func(*http.Request) any {
		var last validationRecord
		if len(db.validation) > 0 {
			last = db.validation[len(db.validation)-1]
		}
		return struct {
			Count int
			Last  validationRecord
		}{len(db.validation), last}
	}))
	mux.HandleFunc("POST /api/validation", func(w http.ResponseWriter, r *http.Request) {
		db.Lock()
		defer db.Unlock()
		row := validationRecord{Code: r.FormValue("code"), Memo: r.FormValue("memo")}
		if row.Code != "QA-42" {
			if broken {
				db.validation = append(db.validation, row)
			}
			http.Error(w, "Use QA-42 for the test record", http.StatusUnprocessableEntity)
			return
		}
		db.validation = append(db.validation, row)
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("GET /autosave/{key}", serve("autosave", func(r *http.Request) any {
		key := r.PathValue("key")
		return struct{ Key, Value string }{key, db.autosave[key]}
	}))
	mux.HandleFunc("GET /api/autosave/{key}", func(w http.ResponseWriter, r *http.Request) {
		db.Lock()
		defer db.Unlock()
		json.NewEncoder(w).Encode(db.autosave[r.PathValue("key")])
	})
	mux.HandleFunc("POST /api/autosave/{key}", func(w http.ResponseWriter, r *http.Request) {
		db.Lock()
		defer db.Unlock()
		key := r.PathValue("key")
		if _, ok := db.autosave[key]; !ok {
			http.NotFound(w, r)
			return
		}
		db.autosave[key] = r.FormValue("value")
		json.NewEncoder(w).Encode(db.autosave[key])
	})
	mux.HandleFunc("GET /upload/{variant}", serve("upload", func(r *http.Request) any {
		return db.attachments[r.PathValue("variant")]
	}))
	mux.HandleFunc("POST /api/upload", func(w http.ResponseWriter, r *http.Request) {
		f, header, err := r.FormFile("file")
		if err != nil {
			http.Error(w, "file required", 400)
			return
		}
		defer f.Close()
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		name := path.Base(header.Filename)
		db.Lock()
		db.uploadNames = append(db.uploadNames, name)
		db.Unlock()
		json.NewEncoder(w).Encode(map[string]string{"name": name})
	})
	mux.HandleFunc("GET /api/attachments/{variant}", func(w http.ResponseWriter, r *http.Request) {
		db.Lock()
		defer db.Unlock()
		json.NewEncoder(w).Encode(db.attachments[r.PathValue("variant")])
	})
	mux.HandleFunc("POST /api/attachments/{variant}", func(w http.ResponseWriter, r *http.Request) {
		db.Lock()
		defer db.Unlock()
		var names []string
		if n := r.FormValue("name"); n != "" {
			names = []string{n}
		}
		db.attachments[r.PathValue("variant")] = names
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		db.Lock()
		defer db.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"rows": db.rows, "copies": db.copies, "validation": db.validation, "autosave": db.autosave, "attachments": db.attachments, "uploads": db.uploadNames})
	})
}
