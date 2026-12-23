package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/theo-bnts/aiosources/internal/inbound"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
)

func (s *server) registerSessionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/session", s.auth.sessionHandler)
	mux.HandleFunc("POST /api/login", s.auth.loginHandler)
	mux.HandleFunc("POST /api/logout", s.auth.protect(s.auth.logoutHandler))
}

const sessionCookie = "aiosources_session"
const maxPasswordProofBytes = 4096

type session struct {
	id      string
	csrf    string
	expires time.Time
}

type sessionContextKey struct{}

type loginWindow struct {
	attempts int
	until    time.Time
}

type authentication struct {
	mu                      sync.Mutex
	passwordHash            []byte
	origin                  string
	secure                  bool
	db                      *store.Store
	attempts                map[string]loginWindow
	trustedAttempts         map[string]loginWindow
	lastAttemptSweep        time.Time
	lastTrustedAttemptSweep time.Time
	passwordChecks          chan struct{}
	passwordRequests        chan struct{}
	trustedPasswordChecks   chan struct{}
	trustedPasswordRequests chan struct{}
	clientAddress           func(*http.Request) string
}

// Only a configured origin can be used for session checks or client links.
// Reject empty query and fragment delimiters too, before appending a path.
func configuredOrigin(value string) string {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil ||
		strings.ContainsAny(value, "?#") || (u.Path != "" && u.EscapedPath() != "/") {
		return ""
	}
	// Browsers send a lowercase origin without its default port.
	defaultPort := map[string]string{"https": ":443", "http": ":80"}[u.Scheme]
	return u.Scheme + "://" + strings.TrimSuffix(strings.ToLower(u.Host), defaultPort)
}

func newAuthentication(password, publicURL string, db *store.Store) (*authentication, error) {
	if len(password) < 12 || len(password) > 72 {
		return nil, errors.New("ADMIN_PASSWORD must contain 12 to 72 bytes")
	}
	if db == nil {
		return nil, errors.New("persistent authentication dependencies are required")
	}
	origin := configuredOrigin(publicURL)
	if publicURL != "" && origin == "" {
		return nil, errors.New("PUBLIC_URL must be an HTTP(S) origin without credentials, query or path")
	}
	secure := strings.HasPrefix(origin, "https://")
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, errors.New("could not initialize administrator authentication")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hash, err = db.InitializeAdminPassword(ctx, password, hash)
	if err != nil {
		return nil, errors.New("could not initialize persistent administrator authentication")
	}
	return &authentication{passwordHash: hash, origin: origin, secure: secure, db: db, attempts: make(map[string]loginWindow), trustedAttempts: make(map[string]loginWindow), passwordChecks: make(chan struct{}, 2), passwordRequests: make(chan struct{}, 8), trustedPasswordChecks: make(chan struct{}, 2), trustedPasswordRequests: make(chan struct{}, 8)}, nil
}

func randomToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func csrfForToken(token string) string {
	sum := sha256.Sum256([]byte("scraper/session-csrf/v1\x00" + token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func singleCookie(r *http.Request, name string) (*http.Cookie, error) {
	var found *http.Cookie
	for _, candidate := range r.Cookies() {
		if candidate.Name == name {
			if found != nil {
				return nil, store.ErrAuthentication
			}
			found = candidate
		}
	}
	if found == nil {
		return nil, http.ErrNoCookie
	}
	return found, nil
}

func requestSessionCookie(r *http.Request) (*http.Cookie, error) {
	return singleCookie(r, sessionCookie)
}

func (a *authentication) lookup(r *http.Request) (session, error) {
	cookie, err := requestSessionCookie(r)
	if err != nil || len(cookie.Value) != 43 {
		return session{}, store.ErrAuthentication
	}
	key := sha256.Sum256([]byte(cookie.Value))
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	value, err := a.db.AdminSession(ctx, key[:], a.passwordHash)
	if err != nil {
		return session{}, err
	}
	return session{id: value.ID, csrf: csrfForToken(cookie.Value), expires: value.ExpiresAt}, nil
}

// current deliberately performs a fresh durable check for long-lived SSE streams.
func (a *authentication) current(r *http.Request) (session, bool) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	value, err := a.lookup(r.WithContext(ctx))
	return value, err == nil
}

func (a *authentication) allowedOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) > 1 {
		return false
	}
	origin := ""
	if len(origins) == 1 {
		origin = origins[0]
	}
	if origin == "" {
		site := r.Header.Get("Sec-Fetch-Site")
		return site == "" || site == "same-origin" || site == "none"
	}
	expected := a.origin
	if expected == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		expected = scheme + "://" + r.Host
	}
	return origin == expected
}

func (a *authentication) cookie(w http.ResponseWriter, value string, expires time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: value, Path: "/", HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteStrictMode, Expires: expires, MaxAge: maxAge})
}

type sessionResponse struct {
	Authenticated bool               `json:"authenticated"`
	Role          string             `json:"role,omitempty"`
	CSRFToken     string             `json:"csrf_token,omitempty"`
	User          *model.TrustedUser `json:"user,omitempty"`
}

func (a *authentication) sessionHandler(w http.ResponseWriter, r *http.Request) {
	value, err := a.lookup(r)
	if errors.Is(err, store.ErrAuthentication) {
		trusted, trustedErr := a.lookupTrusted(r)
		if trustedErr == nil {
			writeJSON(w, http.StatusOK, sessionResponse{Authenticated: true, Role: "trusted", CSRFToken: trusted.CSRF, User: &trusted.User})
			return
		}
		if !errors.Is(trustedErr, store.ErrAuthentication) {
			writeError(w, http.StatusServiceUnavailable, "Authentication storage is unavailable")
			return
		}
		writeJSON(w, http.StatusOK, sessionResponse{})
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Authentication storage is unavailable")
		return
	}
	writeJSON(w, http.StatusOK, sessionResponse{Authenticated: true, CSRFToken: value.csrf})
}

func (a *authentication) allowAttempt(r *http.Request) bool {
	return a.allowRoleAttempt(r, "")
}

// allowRoleAttempt charges an administrator sign-in, or a trusted one when the
// hash of its account is given.
func (a *authentication) allowRoleAttempt(r *http.Request, trustedAccount string) bool {
	trusted := trustedAccount != ""
	section, domain := "security", "aiosources/login-client/v1\x00"
	if trusted {
		section, domain = "trusted_security", "aiosources/trusted-login-client/v1\x00"
	}
	limit, err := a.db.Runtime.RuntimeValue(r.Context(), section, "login_per_minute")
	if err != nil {
		return false
	}
	address := inbound.Direct(r)
	if a.clientAddress != nil {
		address = a.clientAddress(r)
	}
	key := sha256.Sum256([]byte(domain + inbound.RateLimitKey(address)))
	client := hex.EncodeToString(key[:])
	now := time.Now()
	a.mu.Lock()
	attempts := a.attempts
	lastSweep := &a.lastAttemptSweep
	if trusted {
		if a.trustedAttempts == nil {
			a.trustedAttempts = make(map[string]loginWindow)
		}
		attempts = a.trustedAttempts
		lastSweep = &a.lastTrustedAttemptSweep
	}
	if now.Sub(*lastSweep) >= time.Second || len(attempts) >= 4096 {
		for key, window := range attempts {
			if !now.Before(window.until) {
				delete(attempts, key)
			}
		}
		*lastSweep = now
	}
	window, exists := attempts[client]
	if exists && !now.Before(window.until) {
		delete(attempts, client)
		exists = false
		window = loginWindow{}
	}
	if !exists {
		window.until = now.Add(time.Minute)
	}
	if window.attempts >= limit {
		a.mu.Unlock()
		return false
	}
	window.attempts++
	// This table only spares the database. Once it is full, the durable counters
	// still limit every new address.
	if exists || len(attempts) < 4096 {
		attempts[client] = window
	}
	a.mu.Unlock()
	var allowed bool
	if trusted {
		allowed, err = a.db.AllowTrustedSecurityAttempt(r.Context(), client, trustedAccount)
	} else {
		allowed, err = a.db.AllowSecurityAttempt(r.Context(), client)
	}
	return err == nil && allowed
}

func (a *authentication) checkPassword(r *http.Request, password string) (valid, completed bool) {
	if len(password) > 72 || len(password) < 12 {
		return false, true
	}
	if !a.runPasswordWork(r.Context(), false, func() {
		valid = bcrypt.CompareHashAndPassword(a.passwordHash, []byte(password)) == nil
	}) {
		return false, false
	}
	return valid, true
}

func (a *authentication) admitPasswordRequest(w http.ResponseWriter) (func(), bool) {
	return a.admitPasswordRequestFor(w, false)
}

func (a *authentication) admitPasswordRequestFor(w http.ResponseWriter, trusted bool) (func(), bool) {
	queue := a.passwordRequests
	if trusted && a.trustedPasswordRequests != nil {
		queue = a.trustedPasswordRequests
	}
	select {
	case queue <- struct{}{}:
		return func() { <-queue }, true
	default:
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, "Authentication is temporarily busy. Try again shortly.")
		return nil, false
	}
}

func (a *authentication) runPasswordWork(ctx context.Context, trusted bool, work func()) bool {
	checks := a.passwordChecks
	if trusted && a.trustedPasswordChecks != nil {
		checks = a.trustedPasswordChecks
	}
	select {
	case checks <- struct{}{}:
		defer func() { <-checks }()
	case <-ctx.Done():
		return false
	}
	work()
	return true
}

func (a *authentication) loginHandler(w http.ResponseWriter, r *http.Request) {
	if !a.allowedOrigin(r) {
		writeError(w, http.StatusForbidden, "Request origin is not allowed")
		return
	}
	// Read the body before taking a slot, which a slow client could hold.
	var input struct {
		Password string `json:"password"`
	}
	if !decodeJSONWithLimit(w, r, &input, maxPasswordProofBytes) {
		return
	}
	release, ok := a.admitPasswordRequest(w)
	if !ok {
		return
	}
	defer release()
	if !a.allowAttempt(r) {
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, "Authentication is temporarily unavailable or rate limited. Try again in one minute.")
		return
	}
	valid, completed := a.checkPassword(r, input.Password)
	if !completed {
		writeError(w, http.StatusServiceUnavailable, "Authentication is temporarily unavailable. Try again shortly.")
		return
	}
	if !valid {
		writeError(w, http.StatusUnauthorized, "Incorrect administrator password")
		return
	}
	token, err := randomToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not create the session")
		return
	}
	var rawID [16]byte
	if _, err = rand.Read(rawID[:]); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not create the session")
		return
	}
	hash := sha256.Sum256([]byte(token))
	hours, err := a.db.Runtime.RuntimeValue(r.Context(), "security", "session_hours")
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Authentication settings are unavailable")
		return
	}
	lifetime := time.Duration(hours) * time.Hour
	next := &store.SecuritySessionCreate{ID: hex.EncodeToString(rawID[:]), TokenHash: hash[:], UserAgent: safeUserAgent(r.UserAgent()), ExpiresAt: time.Now().Add(lifetime)}
	next.Replaces = requestSessionReplacements(r)
	err = a.db.CreateAdminSession(r.Context(), a.passwordHash, next)
	if errors.Is(err, store.ErrSecurityLimit) {
		writeError(w, http.StatusConflict, "The administrator session limit has been reached. Sign out another session or increase the limit.")
		return
	}
	if errors.Is(err, store.ErrAuthentication) {
		writeError(w, http.StatusUnauthorized, "Incorrect administrator password")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Could not create the session. Check service availability and retry.")
		return
	}
	a.cookie(w, token, next.ExpiresAt, int(lifetime.Seconds()))
	if _, err := r.Cookie(trustedSessionCookie); err == nil {
		a.trustedCookie(w, "", time.Unix(1, 0), -1)
	}
	writeJSON(w, http.StatusOK, sessionResponse{Authenticated: true, CSRFToken: csrfForToken(token)})
}

func requestSessionReplacements(r *http.Request) store.SessionReplacements {
	var replaced store.SessionReplacements
	if old, err := requestSessionCookie(r); err == nil && len(old.Value) == 43 {
		hash := sha256.Sum256([]byte(old.Value))
		replaced.Administrator = hash[:]
	}
	if old, err := singleCookie(r, trustedSessionCookie); err == nil && len(old.Value) == 43 {
		hash := sha256.Sum256([]byte(old.Value))
		replaced.Trusted = hash[:]
	}
	return replaced
}

func safeUserAgent(raw string) string {
	// Never persist arbitrary user-agent text, which can contain names, URLs or
	// credentials. Deliberately retain only a coarse browser and OS family.
	browser := "Other browser"
	switch {
	case strings.Contains(raw, "Edg/"):
		browser = "Edge"
	case strings.Contains(raw, "Firefox/"):
		browser = "Firefox"
	case strings.Contains(raw, "Chrome/"):
		browser = "Chrome"
	case strings.Contains(raw, "Safari/"):
		browser = "Safari"
	}
	os := "Unknown OS"
	switch {
	case strings.Contains(raw, "Android"):
		os = "Android"
	case strings.Contains(raw, "iPhone") || strings.Contains(raw, "iPad"):
		os = "iOS"
	case strings.Contains(raw, "Windows"):
		os = "Windows"
	case strings.Contains(raw, "Macintosh"):
		os = "macOS"
	case strings.Contains(raw, "Linux"):
		os = "Linux"
	}
	return browser + " / " + os
}

func (a *authentication) logoutHandler(w http.ResponseWriter, r *http.Request) {
	value := currentSession(r)
	if err := a.db.RevokeAdminSessions(r.Context(), value.id, value.id, false); err != nil {
		securityError(w, err)
		return
	}
	a.cookie(w, "", time.Unix(1, 0), -1)
	w.WriteHeader(http.StatusNoContent)
}

func (a *authentication) validCSRF(r *http.Request, expected string) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return true
	}
	values := r.Header.Values("X-CSRF-Token")
	return len(values) == 1 && a.allowedOrigin(r) && len(values[0]) == len(expected) && subtle.ConstantTimeCompare([]byte(values[0]), []byte(expected)) == 1
}

func (a *authentication) protect(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		value, err := a.lookup(r)
		if errors.Is(err, store.ErrAuthentication) {
			writeError(w, http.StatusUnauthorized, "Authentication required")
			return
		}
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "Authentication storage is unavailable")
			return
		}
		if !a.validCSRF(r, value.csrf) {
			writeError(w, http.StatusForbidden, "Invalid form session. Reload the page.")
			return
		}
		ctx := context.WithValue(r.Context(), sessionContextKey{}, value)
		ctx = outbound.WithActor(ctx, model.NetworkActor{Role: model.NetworkAudienceAdmin})
		next(w, r.WithContext(ctx))
	}
}

func noStorePath(path string) bool {
	if strings.HasPrefix(path, "/stremio/errors/") && strings.HasSuffix(path, ".mp4") {
		return false
	}
	if path == "/healthz" || path == "/manifest.json" || path == "/configure" {
		return true
	}
	for _, prefix := range []string{"/api/", "/stremio/", "/public/stremio/", "/trusted/stremio/", "/torznab/", "/public/torznab/", "/trusted/torznab/", "/public/catalogs/", "/trusted/catalogs/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self'; img-src 'self' data: https://image.tmdb.org https://covers.openlibrary.org https://images.igdb.com https://cdn.winget.microsoft.com/icons/ https://raw.githubusercontent.com/alielsokary/CaskFlow/icons/ https://coverartarchive.org https://archive.org https://*.archive.org; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		if noStorePath(r.URL.Path) {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// allowSameOriginAttachmentFrame relaxes the default DENY framing policy for
// authenticated binary attachment endpoints triggered via a hidden same-origin
// sandboxed iframe. Safari rejects attachments framed under DENY; scripts and
// foreign frames remain forbidden while application pages retain DENY.
func allowSameOriginAttachmentFrame(w http.ResponseWriter) {
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
}
