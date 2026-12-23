package httpapi

import (
	"errors"
	"net/http"

	"github.com/theo-bnts/aiosources/internal/model"
)

func (s *server) registerSecretRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/secrets", s.auth.protect(s.listSecrets))
	mux.HandleFunc("PUT /api/secrets/{name}", s.auth.protect(s.putSecret))
	mux.HandleFunc("DELETE /api/secrets/{name}", s.auth.protect(s.deleteSecret))
}

func (s *server) listSecrets(w http.ResponseWriter, r *http.Request) {
	items, err := s.options.Vault.List(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	writeItems(w, items)
}

func (s *server) putSecret(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Value    string `json:"value"`
		Revision *int64 `json:"revision"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if input.Revision == nil || *input.Revision < 0 {
		writeError(w, http.StatusBadRequest, "A secret revision is required; use zero to create a new reference")
		return
	}
	if len(input.Value) > 64<<10 {
		writeError(w, http.StatusBadRequest, "Secret is too large")
		return
	}
	if err := s.options.Vault.PutAtRevision(r.Context(), r.PathValue("name"), input.Value, *input.Revision); err != nil {
		respondError(w, err)
		return
	}
	if s.virustotal != nil {
		settings, err := s.options.Store.Connections.VirusTotalSettings(r.Context())
		if err == nil && settings.APIKeySecret == r.PathValue("name") {
			err = s.virustotal.KeyChanged(r.Context())
		}
		if err != nil {
			respondError(w, err)
			return
		}
	}
	s.options.Jobs.Notify("secret", r.PathValue("name"))
	w.WriteHeader(http.StatusNoContent)
}

func decodeRevision(w http.ResponseWriter, r *http.Request) (int64, bool) {
	var input struct {
		Revision int64 `json:"revision"`
	}
	if !decodeJSON(w, r, &input) {
		return 0, false
	}
	return input.Revision, true
}

func (s *server) deleteSecret(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	revision, ok := decodeRevision(w, r)
	if !ok {
		return
	}
	if revision < 1 {
		writeError(w, http.StatusBadRequest, "The current secret revision is required")
		return
	}
	// Hold the interprocess registry lock until the store has atomically checked
	// durable source/run references and deleted the encrypted value.
	err := s.options.Providers.WithDefinitions(func(definitions map[string]model.ProviderDocument) error {
		for _, document := range definitions {
			references, err := document.Provider.SecretReferences()
			if err != nil {
				return err
			}
			for _, reference := range references {
				if reference == name {
					return &model.SecretInUseError{UsedBy: "the source “" + document.Provider.Name + "”"}
				}
			}
		}
		return s.options.Vault.DeleteAtRevision(r.Context(), name, revision)
	})
	if inUse, ok := errors.AsType[*model.SecretInUseError](err); ok {
		writeError(w, http.StatusConflict, inUse.Error())
		return
	}
	if err != nil {
		respondError(w, err)
		return
	}
	s.options.Jobs.Notify("secret", name)
	w.WriteHeader(http.StatusNoContent)
}
