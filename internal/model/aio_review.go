package model

import "time"

// A manual identification search accepts this many characters and lists this
// many candidates.
const (
	ReviewQueryLimit     = 200
	ReviewCandidateLimit = 40
)

// Reviews are separate from imported fields and may be undone independently.
type AIOMatchReview struct {
	MusicBrainz     string    `json:"musicbrainz,omitempty"`
	IGDB            string    `json:"igdb,omitempty"`
	SoftwareKey     string    `json:"software_key,omitempty"`
	OpenLibrary     string    `json:"openlibrary,omitempty"`
	SourceChanged   bool      `json:"source_changed"`
	Active          bool      `json:"active"`
	Revision        int64     `json:"revision"`
	Fingerprint     string    `json:"fingerprint"`
	Type            string    `json:"type"`
	TMDB            string    `json:"tmdb"`
	Season          *int      `json:"season"`
	Episode         *int      `json:"episode"`
	OverrideEpisode bool      `json:"override_episode"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type AIOReviewDetail struct {
	SoftwareEvidence SoftwareHints   `json:"software_evidence,omitzero"`
	MusicEvidence    MusicHints      `json:"music_evidence,omitzero"`
	BookEvidence     BookHints       `json:"book_evidence,omitzero"`
	SuggestedYear    *int            `json:"suggested_year"`
	SuggestedQuery   string          `json:"suggested_query"`
	Record           AIORecord       `json:"record"`
	Review           *AIOMatchReview `json:"review"`
	Work             *AIOWork        `json:"work"`
	PreviousWork     *AIOWork        `json:"previous_work,omitempty"`
}

type AIOReviewInput struct {
	Fingerprint     string `json:"fingerprint"`
	Revision        int64  `json:"revision"`
	WorkID          int64  `json:"work_id"`
	WorkRevision    int64  `json:"work_revision"`
	Automatic       bool   `json:"automatic"`
	OverrideEpisode bool   `json:"override_episode"`
	Season          *int   `json:"season"`
	Episode         *int   `json:"episode"`
}
