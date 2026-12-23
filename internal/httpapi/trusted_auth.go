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
	"strings"
	"time"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
	"golang.org/x/crypto/argon2"
)

const trustedSessionCookie = "aiosources_trusted_session"
const trustedPasswordPrefix = "$argon2id$v=19$m=65536,t=3,p=1$"

// Fixed PHC parameters prevent corrupted storage from requesting unbounded
// memory. Password work also shares the bounded administrator admission queue.
func hashTrustedPassword(password string) (string, error) {
	if !utf8.ValidString(password) || utf8.RuneCountInString(password) < 12 || len(password) > 1024 {
		return "", model.ErrInvalid
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
	defer clear(key)
	return trustedPasswordPrefix + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key), nil
}

func checkTrustedPassword(encoded, password string) bool {
	validLength := utf8.ValidString(password) && utf8.RuneCountInString(password) >= 12 && len(password) <= 1024
	if len(password) > 1024 {
		password = "invalid password"
	}
	parts := strings.Split(strings.TrimPrefix(encoded, trustedPasswordPrefix), "$")
	if !strings.HasPrefix(encoded, trustedPasswordPrefix) || len(parts) != 2 {
		return false
	}
	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[0])
	if err != nil || len(salt) != 16 {
		return false
	}
	expected, err := base64.RawStdEncoding.Strict().DecodeString(parts[1])
	if err != nil || len(expected) != 32 {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
	defer clear(actual)
	return subtle.ConstantTimeCompare(actual, expected) == 1 && validLength
}

type trustedSession struct {
	User    model.TrustedUser
	ID      string
	CSRF    string
	Expires time.Time
}
type trustedSessionKey struct{}

func currentTrustedSession(r *http.Request) trustedSession {
	return r.Context().Value(trustedSessionKey{}).(trustedSession)
}

func (a *authentication) lookupTrusted(r *http.Request) (trustedSession, error) {
	cookie, err := singleCookie(r, trustedSessionCookie)
	if err != nil || len(cookie.Value) != 43 {
		return trustedSession{}, store.ErrAuthentication
	}
	hash := sha256.Sum256([]byte(cookie.Value))
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	user, id, expires, err := a.db.TrustedSession(ctx, hash[:])
	return trustedSession{User: user, ID: id, CSRF: csrfForToken(cookie.Value), Expires: expires}, err
}

func (a *authentication) trustedCookie(w http.ResponseWriter, value string, expires time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: trustedSessionCookie, Value: value, Path: "/", HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteStrictMode, Expires: expires, MaxAge: maxAge})
}

func (a *authentication) protectTrusted(feature string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		value, err := a.lookupTrusted(r)
		if errors.Is(err, store.ErrAuthentication) {
			writeError(w, http.StatusUnauthorized, "Sign in with your trusted user account")
			return
		}
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "Authentication storage is unavailable")
			return
		}
		if feature != "" && !value.User.Allows(feature) {
			writeError(w, http.StatusForbidden, "This feature is not enabled for your account")
			return
		}
		if !a.validCSRF(r, value.CSRF) {
			writeError(w, http.StatusForbidden, "Invalid form session. Reload the page.")
			return
		}
		ctx := context.WithValue(r.Context(), trustedSessionKey{}, value)
		ctx = outbound.WithActor(ctx, model.NetworkActor{Role: model.NetworkAudienceTrusted, UserID: value.User.ID})
		next(w, r.WithContext(ctx))
	}
}

func (s *server) trustedLogin(w http.ResponseWriter, r *http.Request) {
	a := s.auth
	if !a.allowedOrigin(r) {
		writeError(w, http.StatusForbidden, "Request origin is not allowed")
		return
	}
	// Read the body before taking a slot, which a slow client could hold.
	var input struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeJSONWithLimit(w, r, &input, maxPasswordProofBytes) {
		return
	}
	release, ok := a.admitPasswordRequestFor(w, true)
	if !ok {
		return
	}
	defer release()
	if !a.allowRoleAttempt(r, true) {
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, "Authentication is temporarily unavailable or rate limited. Try again in one minute.")
		return
	}
	email, emailErr := store.NormalizeTrustedEmail(input.Email)
	accountKey := email
	if emailErr != nil {
		accountKey = strings.ToLower(strings.TrimSpace(input.Email))
	}
	accountHash := sha256.Sum256([]byte("aiosources/trusted-login/v1\x00" + accountKey))
	allowed, admissionErr := a.db.AllowTrustedAccountAttempt(r.Context(), hex.EncodeToString(accountHash[:]))
	if admissionErr != nil || !allowed {
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, "Authentication is temporarily unavailable or rate limited. Try again in one minute.")
		return
	}
	user, hash, err := a.db.TrustedLogin(r.Context(), email)
	if err != nil && !errors.Is(err, store.ErrAuthentication) {
		writeError(w, http.StatusServiceUnavailable, "Authentication storage is unavailable")
		return
	}
	// Unknown and disabled accounts perform the same password work. The dummy
	// hash is instance-independent and cannot authenticate an account.
	if hash == "" {
		hash = trustedPasswordPrefix + "AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	}
	var valid bool
	if !a.runPasswordWork(r.Context(), true, func() {
		valid = checkTrustedPassword(hash, input.Password)
	}) {
		writeError(w, http.StatusServiceUnavailable, "Authentication is temporarily unavailable. Try again shortly.")
		return
	}
	input.Password = ""
	if !valid || err != nil {
		writeError(w, http.StatusUnauthorized, "Incorrect email or password")
		return
	}
	token, err := randomToken()
	if err != nil {
		respondError(w, err)
		return
	}
	tokenHash := sha256.Sum256([]byte(token))
	hours, err := a.db.Runtime.RuntimeValue(r.Context(), "trusted_security", "session_hours")
	if err != nil {
		respondError(w, err)
		return
	}
	_, expires, err := a.db.CreateTrustedSession(r.Context(), model.TrustedGrant{UserID: user.ID, Generation: user.Generation}, tokenHash[:], time.Duration(hours)*time.Hour, requestSessionReplacements(r))
	if errors.Is(err, store.ErrAuthentication) {
		writeError(w, http.StatusUnauthorized, "Incorrect email or password")
		return
	}
	if errors.Is(err, store.ErrSecurityLimit) {
		writeError(w, http.StatusConflict, "Your session limit has been reached. Sign out another session or contact the administrator.")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Sign-in could not be completed. Check service availability and retry.")
		return
	}
	a.trustedCookie(w, token, expires, max(1, int(time.Until(expires).Seconds())))
	a.cookie(w, "", time.Unix(1, 0), -1)
	writeJSON(w, http.StatusOK, sessionResponse{Authenticated: true, Role: "trusted", CSRFToken: csrfForToken(token), User: &user})
}

func (s *server) trustedLogout(w http.ResponseWriter, r *http.Request) {
	value := currentTrustedSession(r)
	if err := s.options.Store.RevokeTrustedSession(r.Context(), value.ID); err != nil {
		respondError(w, err)
		return
	}
	s.auth.trustedCookie(w, "", time.Unix(1, 0), -1)
	w.WriteHeader(http.StatusNoContent)
}
