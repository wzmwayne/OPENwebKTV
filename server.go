package main

import (
	"embed"
	"net/http"
	"strings"
)

//go:embed all:web
var webFS embed.FS

type Server struct {
	cfg  Config
	core *Core
	mux  *http.ServeMux
}

func NewServer(cfg Config, core *Core) *Server {
	s := &Server{cfg: cfg, core: core, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/mv/", http.StatusFound)
			return
		}
		http.NotFound(w, r)
	})
	s.mux.HandleFunc("/mv", s.handleMVPage)
	s.mux.HandleFunc("/mv/", s.handleMVPage)
	s.mux.HandleFunc("/mobile", s.handleMobilePage)
	s.mux.HandleFunc("/mobile/", s.handleMobilePage)
	s.mux.HandleFunc("/legal", s.handleLegalPage)
	s.mux.HandleFunc("/legal/", s.handleLegalPage)
	s.mux.HandleFunc("/static/", s.handleStatic)
	s.mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte("{\"ok\":true}"))
	})
	s.mux.HandleFunc("/qr/mobile.png", func(w http.ResponseWriter, r *http.Request) {
		if s.core == nil || s.core.media == nil {
			http.NotFound(w, r)
			return
		}
		p := s.core.media.QRPath()
		if p == "" || !fileExists(p) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, p)
	})
	_, finalDir, _, _ := s.cfg.Dirs()
	mvDir, _, _, _ := s.cfg.Dirs()
	s.mux.Handle("/media/final/", http.StripPrefix("/media/final/", mediaFileHandler(finalDir)))
	s.mux.Handle("/media/mv/", http.StripPrefix("/media/mv/", mediaFileHandler(mvDir)))
	s.mux.HandleFunc("/ws/mv", s.handleMVWS)
	s.mux.HandleFunc("/ws/mobile", s.handleMobileWS)
}

func serveEmbeddedHTML(w http.ResponseWriter, r *http.Request, name string) {
	b, err := webFS.ReadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}

func (s *Server) handleMVPage(w http.ResponseWriter, r *http.Request) {
	serveEmbeddedHTML(w, r, "web/mv/index.html")
}

func (s *Server) handleLegalPage(w http.ResponseWriter, r *http.Request) {
	serveEmbeddedHTML(w, r, "web/legal/index.html")
}

func (s *Server) handleMobilePage(w http.ResponseWriter, r *http.Request) {
	cookieVal := ""
	if ck, err := r.Cookie("owk_cid"); err == nil {
		cookieVal = ck.Value
	}
	tok, _, isNew := s.core.AssignController(cookieVal)
	if isNew || cookieVal != tok {
		http.SetCookie(w, &http.Cookie{
			Name:     "owk_cid",
			Value:    tok,
			Path:     "/",
			MaxAge:   31536000,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
	}
	serveEmbeddedHTML(w, r, "web/mobile/index.html")
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	var (
		name string
		ct   string
	)
	switch r.URL.Path {
	case "/static/noll-ui.min.css":
		name, ct = "web/noll-ui.min.css", "text/css; charset=utf-8"
	case "/static/noll.js":
		name, ct = "web/noll.js", "application/javascript; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	b, err := webFS.ReadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(b)
}

func mediaFileHandler(dir string) http.Handler {
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		fs.ServeHTTP(w, r)
	})
}
