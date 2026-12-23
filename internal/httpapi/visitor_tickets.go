package httpapi

import (
	"errors"
	"net/http"

	"github.com/theo-bnts/aiosources/internal/aiosources"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
)

// visitorTicket binds a sealed link to the visitor it was given to and to the
// feature that must still be open to them.
type visitorTicket struct {
	Trusted    *model.TrustedGrant `json:"trusted,omitempty"`
	Session    string              `json:"session,omitempty"`
	Feature    string              `json:"feature,omitempty"`
	Audience   string              `json:"audience"`
	Generation int64               `json:"generation"`
}

func (s *server) newVisitorTicket(r *http.Request, visitor *aiosources.PublicInstallation, feature string) (visitorTicket, error) {
	ticket := visitorTicket{Trusted: visitor.Trusted, Feature: feature, Generation: visitor.Generation}
	ticket.Audience = s.visitorAudience(ticket)
	if visitor.Trusted != nil {
		session, ok := r.Context().Value(trustedSessionKey{}).(trustedSession)
		if !ok || session.ID == "" {
			return visitorTicket{}, outbound.ErrAuth
		}
		ticket.Session = session.ID
	}
	return ticket, nil
}

func (s *server) visitorAudience(ticket visitorTicket) string {
	if ticket.Trusted != nil {
		return s.trustedSearchAudience()
	}
	return s.auth.origin
}

func (s *server) validVisitorAudience(ticket visitorTicket) bool {
	audience := s.visitorAudience(ticket)
	return audience != "" && ticket.Audience == audience
}

// authorizeVisitorTicket applies the access rules in force now, not those of
// the moment the ticket was issued. A refused ticket is reported as missing.
// The session is empty for a public visitor.
func (s *server) authorizeVisitorTicket(r *http.Request, ticket visitorTicket) (trustedSession, error) {
	if ticket.Trusted != nil {
		session, err := s.auth.lookupTrusted(r)
		if errors.Is(err, store.ErrAuthentication) {
			return trustedSession{}, model.ErrNotFound
		}
		if err != nil {
			return trustedSession{}, err
		}
		if session.ID == "" || session.ID != ticket.Session || session.User.ID != ticket.Trusted.UserID || session.User.Generation != ticket.Trusted.Generation || !session.User.Allows(ticket.Feature) {
			return trustedSession{}, model.ErrNotFound
		}
		return session, nil
	}
	if !s.publicOriginAllowed() {
		return trustedSession{}, model.ErrNotFound
	}
	access, err := s.options.Store.PublicAccess(r.Context())
	if err != nil {
		return trustedSession{}, err
	}
	if !access.Enabled || !access.Allows(ticket.Feature) || access.Generation != ticket.Generation {
		return trustedSession{}, model.ErrNotFound
	}
	return trustedSession{}, nil
}

// allowVisitorSearch covers torrents opened outside a title, which need Search
// even where Trending alone gives access to the catalog.
func (s *server) allowVisitorSearch(w http.ResponseWriter, r *http.Request, visitor *aiosources.PublicInstallation) (bool, error) {
	if visitor.Trusted != nil {
		if !currentTrustedSession(r).User.Allows("search") {
			writeError(w, http.StatusForbidden, "This feature is not enabled for your account")
			return false, nil
		}
		return true, nil
	}
	access, err := s.options.Store.PublicAccess(r.Context())
	if err != nil {
		return false, err
	}
	if !access.Enabled || !access.SearchEnabled {
		writeError(w, http.StatusNotFound, publicCatalogDisabledMessage("search"))
		return false, nil
	}
	return true, nil
}
