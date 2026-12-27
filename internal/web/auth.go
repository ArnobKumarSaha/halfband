package web

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ArnobKumarSaha/halfband/internal/store"
)

const (
	hashIterations  = 600_000
	hashLength      = 32
	sessionCookie   = "halfband_session"
	sessionLifetime = 60 * 24 * time.Hour
	minPassword     = 6
	maxPassword     = 200
)

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{3,30}$`)

// Each hash costs a noticeable slice of CPU, so concurrent logins are bounded.
var hashSlots = make(chan struct{}, 4)

func HashSecret(secret string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := derive(secret, salt, hashIterations)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", hashIterations, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

func derive(secret string, salt []byte, iterations int) ([]byte, error) {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return pbkdf2.Key(sha256.New, secret, salt, iterations, hashLength)
}

func verifySecret(encoded, secret string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false, errors.New("unknown password hash format")
	}
	iterations, err1 := strconv.Atoi(parts[1])
	salt, err2 := base64.RawStdEncoding.DecodeString(parts[2])
	want, err3 := base64.RawStdEncoding.DecodeString(parts[3])
	if err := errors.Join(err1, err2, err3); err != nil {
		return false, err
	}
	got, err := derive(secret, salt, iterations)
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1, err
}

var dummyHash = sync.OnceValues(func() (string, error) { return HashSecret("no such account") })

// checkCredentials spends the same effort on unknown usernames, so timing does not reveal which accounts exist.
func (s *Server) checkCredentials(ctx context.Context, username, secret string, pick func(store.User) string) (store.User, bool, error) {
	u, err := s.store.UserByName(ctx, username)
	if errors.Is(err, store.ErrNotFound) {
		dummy, err := dummyHash()
		if err != nil {
			return u, false, err
		}
		_, err = verifySecret(dummy, secret)
		return u, false, err
	}
	if err != nil {
		return u, false, err
	}
	ok, err := verifySecret(pick(u), secret)
	return u, ok, err
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, uid int64) error {
	token := rand.Text()
	expires := time.Now().Add(sessionLifetime)
	if err := s.store.CreateSession(r.Context(), uid, hashToken(token), expires); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: s.cfg.SecureCookies, SameSite: http.SameSiteLaxMode})
	return nil
}

func (s *Server) currentUser(r *http.Request) (store.User, bool, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return store.User{}, false, nil
	}
	u, err := s.store.UserBySession(r.Context(), hashToken(c.Value))
	if errors.Is(err, store.ErrNotFound) {
		return u, false, nil
	}
	return u, err == nil, err
}

type limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string][]time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, hits: map[string][]time.Time{}}
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := time.Now().Add(-l.window)
	if len(l.hits) > 10_000 {
		for k, times := range l.hits {
			if times[len(times)-1].Before(cutoff) {
				delete(l.hits, k)
			}
		}
	}
	recent := l.hits[key]
	for len(recent) > 0 && recent[0].Before(cutoff) {
		recent = recent[1:]
	}
	if len(recent) >= l.max {
		l.hits[key] = recent
		return false
	}
	l.hits[key] = append(recent, time.Now())
	return true
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		hops := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		if ip := strings.TrimSpace(hops[len(hops)-1]); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func validPassword(p string) bool {
	return utf8.RuneCountInString(p) >= minPassword && len(p) <= maxPassword
}

func (s *Server) signupForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "signup", page{Title: "Create an account", Data: map[string]string{}})
}

func (s *Server) signup(w http.ResponseWriter, r *http.Request) {
	username, password := field(r, "username"), r.FormValue("password")
	fail := func(status int, msg string) {
		s.render(w, r, status, "signup", page{Title: "Create an account", Error: msg, Data: map[string]string{"Username": username}})
	}
	switch {
	case !s.cfg.AllowSignup:
		fail(http.StatusForbidden, "New accounts are closed on this server.")
		return
	case !usernameRe.MatchString(username):
		fail(http.StatusUnprocessableEntity, "Choose a username of 3 to 30 letters, numbers, dots, dashes or underscores.")
		return
	case !validPassword(password):
		fail(http.StatusUnprocessableEntity, "Use a password of at least 6 characters.")
		return
	case !s.signups.allow(s.clientIP(r)):
		fail(http.StatusTooManyRequests, "Too many new accounts from this network. Try again in an hour.")
		return
	}
	recovery := rand.Text()
	passwordHash, err1 := HashSecret(password)
	recoveryHash, err2 := HashSecret(recovery)
	if err := errors.Join(err1, err2); err != nil {
		s.fail(w, r, err)
		return
	}
	uid, err := s.store.CreateUser(r.Context(), username, passwordHash, recoveryHash, validTimezone(r.FormValue("timezone")))
	if errors.Is(err, store.ErrDuplicate) {
		fail(http.StatusConflict, "That username is taken. Choose another one.")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.startSession(w, r, uid); err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "recovery", page{Title: "Save your recovery code", Data: recovery})
}

func (s *Server) loginForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "login", page{Title: "Log in", Data: map[string]string{}})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	username := field(r, "username")
	key := strings.ToLower(username) + "|" + s.clientIP(r)
	fail := func(status int, msg string) {
		s.render(w, r, status, "login", page{Title: "Log in", Error: msg, Data: map[string]string{"Username": username}})
	}
	if len(r.FormValue("password")) > maxPassword || !s.logins.allow(key) || !s.loginsByName.allow(strings.ToLower(username)) {
		fail(http.StatusTooManyRequests, "Too many attempts. Wait 15 minutes, then try again.")
		return
	}
	u, ok, err := s.checkCredentials(r.Context(), username, r.FormValue("password"), func(u store.User) string { return u.PasswordHash })
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		fail(http.StatusUnauthorized, "That username and password don't match.")
		return
	}
	s.logins.reset(key)
	s.loginsByName.reset(strings.ToLower(username))
	if err := s.startSession(w, r, u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) recoverForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "recover", page{Title: "Reset your password", Data: map[string]string{}})
}

func (s *Server) recover(w http.ResponseWriter, r *http.Request) {
	username, password := field(r, "username"), r.FormValue("password")
	code := strings.ToUpper(strings.Join(strings.Fields(r.FormValue("code")), ""))
	fail := func(status int, msg string) {
		s.render(w, r, status, "recover", page{Title: "Reset your password", Error: msg, Data: map[string]string{"Username": username}})
	}
	if !validPassword(password) {
		fail(http.StatusUnprocessableEntity, "Use a new password of at least 6 characters.")
		return
	}
	if len(code) > maxPassword || !s.logins.allow("recover|"+s.clientIP(r)) {
		fail(http.StatusTooManyRequests, "Too many attempts. Wait 15 minutes, then try again.")
		return
	}
	u, ok, err := s.checkCredentials(r.Context(), username, code, func(u store.User) string { return u.RecoveryHash })
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		fail(http.StatusUnauthorized, "That username and recovery code don't match.")
		return
	}
	next := rand.Text()
	passwordHash, err1 := HashSecret(password)
	recoveryHash, err2 := HashSecret(next)
	if err := errors.Join(err1, err2); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.store.ResetCredentials(r.Context(), u.ID, passwordHash, recoveryHash); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.startSession(w, r, u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "recovery", page{Title: "Save your new recovery code", Data: next})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.store.DeleteSession(r.Context(), hashToken(c.Value)); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.cfg.SecureCookies, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
