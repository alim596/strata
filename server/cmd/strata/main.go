// Command strata serves the analysis API and (in production) the built UI.
package main

import (
	"encoding/json"
	"flag"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/gorilla/websocket"

	"github.com/alim596/strata/internal/jobs"
)

var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

func main() {
	addr := flag.String("addr", ":8110", "listen address")
	dataDir := flag.String("data", "data", "analysis cache directory")
	webDir := flag.String("web", "", "serve a built UI from this directory (empty = API only)")
	concurrent := flag.Int("concurrent", 2, "max simultaneous analyses")
	flag.Parse()

	mgr, err := jobs.NewManager(*dataDir, *concurrent)
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]string{"status": "ok"})
	})

	mux.HandleFunc("POST /api/analyze", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			URL   string `json:"url"`
			Force bool   `json:"force"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid JSON"})
			return
		}
		id, cached, err := mgr.Analyze(body.URL, body.Force)
		if err != nil {
			writeJSON(w, 422, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"id": id, "cached": cached})
	})

	mux.HandleFunc("GET /api/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, mgr.Snapshot(r.PathValue("id")))
	})

	mux.HandleFunc("GET /ws/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		cur, ch, cancel := mgr.Subscribe(r.PathValue("id"))
		defer cancel()
		conn.WriteJSON(cur)
		if ch == nil || cur.Status == jobs.StatusDone || cur.Status == jobs.StatusError {
			return
		}
		for u := range chWithTimeout(ch, 10*time.Minute) {
			conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if conn.WriteJSON(u) != nil {
				return
			}
			if u.Status == jobs.StatusDone || u.Status == jobs.StatusError {
				return
			}
		}
	})

	mux.HandleFunc("GET /api/repos", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, mgr.List())
	})

	mux.HandleFunc("GET /api/repos/{id}/{artifact}", func(w http.ResponseWriter, r *http.Request) {
		f, err := mgr.Artifact(r.PathValue("id"), r.PathValue("artifact")+".json")
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/json")
		io.Copy(w, f)
	})

	if *webDir != "" {
		if _, err := os.Stat(*webDir); err == nil {
			mux.Handle("GET /", spaHandler(*webDir))
			log.Printf("strata: serving UI from %s", *webDir)
		}
	}

	log.Printf("strata: listening on %s (cache: %s)", *addr, *dataDir)
	if err := http.ListenAndServe(*addr, cors(mux)); err != nil {
		log.Fatal(err)
	}
}

// spaHandler serves static files, falling back to index.html for routes.
func spaHandler(dir string) http.Handler {
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := os.Stat(dir + r.URL.Path); err != nil && r.URL.Path != "/" {
			http.ServeFile(w, r, dir+"/index.html")
			return
		}
		fs.ServeHTTP(w, r)
	})
}

func chWithTimeout(ch <-chan jobs.Update, d time.Duration) <-chan jobs.Update {
	out := make(chan jobs.Update)
	go func() {
		defer close(out)
		timer := time.NewTimer(d)
		defer timer.Stop()
		for {
			select {
			case u, ok := <-ch:
				if !ok {
					return
				}
				out <- u
			case <-timer.C:
				return
			}
		}
	}()
	return out
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
