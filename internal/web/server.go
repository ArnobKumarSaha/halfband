package web

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ArnobKumarSaha/halfband/internal/markdown"
	"github.com/ArnobKumarSaha/halfband/internal/scoring"
	"github.com/ArnobKumarSaha/halfband/internal/store"
)

//go:embed templates static official-rules.json
var files embed.FS

const (
	maxBody    = 2 << 20
	maxField   = 20_000
	pageSize   = 15
	dateLayout = "2006-01-02"
)

type Config struct {
	AllowSignup   bool
	SecureCookies bool
	TrustProxy    bool
}

type officialRule struct {
	Slug string `json:"slug"`
	store.Rule
}

type Server struct {
	cfg          Config
	store        *store.Store
	pages        map[string]*template.Template
	official     []officialRule
	logins       *limiter
	loginsByName *limiter
	signups      *limiter
}

type page struct {
	Title  string
	Nav    string
	User   *store.User
	Notice string
	Error  string
	Signup bool
	Name   string
	Bare   bool
	Left   int
	Data   any
}

// These pages place the notice themselves, beside their form.
var barePages = []string{"login", "signup", "recover", "recovery"}

var notices = map[string]string{
	"saved":    "Saved.",
	"deleted":  "Deleted.",
	"repeated": "Counted. It's back in today's review.",
	"resumed":  "Back in your reviews.",
	"imported": "Added to your error log.",
	"added":    "Added to your library.",
}

type criterion struct {
	Label, Name string
	Value       float64
}

var funcs = template.FuncMap{
	"chartHeight": func() float64 { return chartHeight },
	"markdown":    markdown.Render,
	"icon":        icon,
	"asset":       asset,
	"modules":     func() []scoring.Module { return scoring.Modules },
	"qtypes":      func() []string { return questionTypes },
	"kinds":       func() []kindName { return itemKinds },
	"kindName": func(k string) string {
		for _, n := range itemKinds {
			if n.Value == k {
				return n.Label
			}
		}
		return k
	},
	"band": func(v float64) string {
		if v == 0 {
			return ""
		}
		return strconv.FormatFloat(v, 'f', 1, 64)
	},
	"num": func(v int) string {
		if v == 0 {
			return ""
		}
		return strconv.Itoa(v)
	},
	"day":      formatDay,
	"noAnswer": func() store.WrongAnswer { return store.WrongAnswer{} },
	"criteria": func(m scoring.Module, a store.Attempt) []criterion {
		var out []criterion
		for i, name := range m.Criteria() {
			c := criterion{Label: name, Name: fmt.Sprintf("%s_c%d", m, i+1)}
			if a.Module == m {
				c.Value = a.Criteria[i]
			}
			out = append(out, c)
		}
		return out
	},
	"isURL": func(s string) bool { return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") },
	"plural": func(n int, one, many string) string {
		if n == 1 {
			return fmt.Sprintf("%d %s", n, one)
		}
		return fmt.Sprintf("%d %s", n, many)
	},
}

// asset adds a content hash, so a new release never pairs its pages with a cached old stylesheet.
func asset(name string) (string, error) {
	b, err := files.ReadFile("static/" + name)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("/static/%s?v=%x", name, crc32.ChecksumIEEE(b)), nil
}

func formatDay(s string) string {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return s
	}
	return t.Format("2 Jan 2006")
}

func New(st *store.Store, cfg Config) (*Server, error) {
	s := &Server{cfg: cfg, store: st, pages: map[string]*template.Template{},
		logins: newLimiter(10, 15*time.Minute), loginsByName: newLimiter(50, 15*time.Minute), signups: newLimiter(20, time.Hour)}
	raw, err := files.ReadFile("official-rules.json")
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.official); err != nil {
		return nil, fmt.Errorf("parse official rules: %w", err)
	}
	names, err := fs.Glob(files, "templates/*.html")
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if name == "templates/layout.html" || name == "templates/parts.html" {
			continue
		}
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(files, "templates/layout.html", "templates/parts.html", name)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", name, err)
		}
		s.pages[strings.TrimSuffix(strings.TrimPrefix(name, "templates/"), ".html")] = t
	}
	return s, nil
}

type userHandler func(http.ResponseWriter, *http.Request, store.User)

func (s *Server) Handler() (http.Handler, error) {
	static, err := fs.Sub(files, "static")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheStatic(http.FileServerFS(static))))
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /about", s.about)
	mux.HandleFunc("GET /signup", s.signupForm)
	mux.HandleFunc("POST /signup", s.signup)
	mux.HandleFunc("GET /login", s.loginForm)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /recover", s.recoverForm)
	mux.HandleFunc("POST /recover", s.recover)
	mux.HandleFunc("POST /logout", s.logout)

	for pattern, h := range map[string]userHandler{
		"GET /practice":                     s.practiceList,
		"GET /practice/new":                 s.practiceNew,
		"GET /practice/{id}":                s.practiceEdit,
		"POST /practice/save":               s.practiceSave,
		"POST /practice/{id}/delete":        s.deleter("/practice", s.store.DeleteAttempt),
		"GET /errors":                       s.errorList,
		"GET /errors/new":                   s.errorNew,
		"GET /errors/{id}":                  s.errorEdit,
		"POST /errors/save":                 s.errorSave,
		"POST /errors/{id}/repeat":          s.errorRepeat,
		"POST /errors/{id}/delete":          s.deleter("/errors", s.store.DeleteMistake),
		"GET /library":                      s.libraryList,
		"GET /library/new":                  s.libraryNew,
		"GET /library/{id}":                 s.libraryEdit,
		"POST /library/save":                s.librarySave,
		"POST /library/bulk":                s.libraryBulk,
		"POST /library/{id}/delete":         s.deleter("/library", s.store.DeleteItem),
		"GET /rules":                        s.ruleList,
		"GET /rules/new":                    s.ruleNew,
		"GET /rules/{id}":                   s.ruleEdit,
		"POST /rules/save":                  s.ruleSave,
		"POST /rules/official/{slug}/save":  s.ruleAdopt,
		"POST /rules/{id}/delete":           s.deleter("/rules", s.store.DeleteRule),
		"GET /review":                       s.review,
		"POST /review/{id}":                 s.reviewGrade,
		"POST /review/resume/{target}/{id}": s.reviewResume,
		"GET /marking":                      s.marking,
		"POST /marking/prompt":              s.markingPrompt,
		"POST /marking/preview":             s.markingPreview,
		"POST /marking/import":              s.markingImport,
		"GET /settings":                     s.settings,
		"POST /settings":                    s.settingsSave,
		"GET /settings/export":              s.settingsExport,
		"POST /settings/delete":             s.settingsDelete,
	} {
		mux.HandleFunc(pattern, s.requireUser(h))
	}
	return s.logRequests(securityHeaders(http.NewCrossOriginProtection().Handler(limitBody(mux)))), nil
}

func (s *Server) requireUser(h userHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, ok, err := s.currentUser(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), userKey{}, &u)), u)
	}
}

type userKey struct{}

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, maxBody)
			if err := r.ParseForm(); err != nil {
				http.Error(w, "The form could not be read. It may be larger than 2 MB.", http.StatusBadRequest)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; manifest-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func cacheStatic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		slog.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "ms", time.Since(start).Milliseconds())
	})
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, name string, p page) {
	if u, ok := r.Context().Value(userKey{}).(*store.User); ok {
		p.User = u
		q, err := s.store.Queue(r.Context(), *u)
		if err != nil {
			slog.Error("count reviews for navigation", "err", err)
		}
		p.Left = q.Left()
	}
	p.Name = name
	p.Bare = slices.Contains(barePages, name)
	p.Signup = s.cfg.AllowSignup
	if p.Notice == "" {
		p.Notice = notices[r.URL.Query().Get("ok")]
	}
	var buf bytes.Buffer
	if err := s.pages[name].Execute(&buf, p); err != nil {
		slog.Error("render page", "page", name, "err", err)
		http.Error(w, "Something went wrong on the server.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, err := buf.WriteTo(w); err != nil {
		slog.Debug("client went away", "err", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		s.render(w, r, http.StatusNotFound, "message", page{Title: "Not found", Data: "This page doesn't exist, or it was deleted."})
		return
	}
	slog.Error("request failed", "path", r.URL.Path, "err", err)
	s.render(w, r, http.StatusInternalServerError, "message", page{Title: "Something went wrong", Data: "Nothing was saved. Go back and try again."})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	fmt.Fprintln(w, "ok")
}

func (s *Server) deleter(back string, del func(context.Context, int64, int64) error) userHandler {
	return func(w http.ResponseWriter, r *http.Request, u store.User) {
		if err := del(r.Context(), u.ID, pathID(r)); err != nil {
			s.fail(w, r, err)
			return
		}
		http.Redirect(w, r, back+"?ok=deleted", http.StatusSeeOther)
	}
}

func pathID(r *http.Request) int64 {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0
	}
	return id
}

func field(r *http.Request, name string) string { return clip(strings.TrimSpace(r.FormValue(name))) }

func clip(v string) string {
	if len(v) > maxField {
		return strings.ToValidUTF8(v[:maxField], "")
	}
	return v
}

func validTimezone(name string) string {
	if name == "" || name == "Local" {
		return "UTC"
	}
	if _, err := time.LoadLocation(name); err != nil {
		return "UTC"
	}
	return name
}

type formReader struct {
	r    *http.Request
	errs []string
}

func (f *formReader) text(name string) string { return field(f.r, name) }

func (f *formReader) problem(msg string) { f.errs = append(f.errs, msg) }

func (f *formReader) integer(name, label string, lo, hi int) int {
	raw := field(f.r, name)
	if raw == "" {
		return 0
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < lo || v > hi {
		f.problem(fmt.Sprintf("%s must be a whole number from %d to %d.", label, lo, hi))
		return 0
	}
	return v
}

func (f *formReader) id(name string) int64 {
	v, err := strconv.ParseInt(field(f.r, name), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func (f *formReader) bandScore(name, label string) float64 {
	raw := field(f.r, name)
	if raw == "" {
		return 0
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || !scoring.ValidBand(v) {
		f.problem(label + " must be a band from 0 to 9 in steps of 0.5.")
		return 0
	}
	return v
}

func (f *formReader) date(name, label string) string {
	v := field(f.r, name)
	if _, err := time.Parse(dateLayout, v); err != nil {
		f.problem(label + " needs a valid date.")
		return ""
	}
	return v
}

func (f *formReader) module(name string) scoring.Module {
	m := scoring.Module(field(f.r, name))
	if !m.Valid() {
		f.problem("Choose Listening, Reading, Writing or Speaking.")
	}
	return m
}

func (f *formReader) message() string { return strings.Join(f.errs, " ") }

type pager struct {
	Prev, Next string
	Page       int
}

func offset(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("from"))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func paginate[T any](r *http.Request, rows []T) ([]T, pager) {
	var p pager
	from := offset(r)
	p.Page = from/pageSize + 1
	link := func(n int) string {
		q := r.URL.Query()
		q.Del("ok")
		q.Set("from", strconv.Itoa(n))
		return r.URL.Path + "?" + q.Encode()
	}
	if from > 0 {
		p.Prev = link(max(0, from-pageSize))
	}
	if len(rows) > pageSize {
		rows = rows[:pageSize]
		p.Next = link(from + pageSize)
	}
	return rows, p
}

func moduleFilter(r *http.Request) scoring.Module {
	if m := scoring.Module(r.URL.Query().Get("module")); m.Valid() {
		return m
	}
	return ""
}
