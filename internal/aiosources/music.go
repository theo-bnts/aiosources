package aiosources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
)

type musicSync struct {
	*serviceRuntime
	MusicHTTP            *http.Client
	MusicExportBase      string
	MusicReplicationBase string
	musicRate            metadataRequestLimiter
}

const (
	musicBrainzExportBase           = "https://data.metabrainz.org/pub/musicbrainz/data/fullexport"
	musicBrainzReplicationBase      = "https://metabrainz.org/api/musicbrainz"
	musicReplicationMaxLag          = 7 * 24 * time.Hour
	musicReplicationMaxPacketsInRun = 168
	musicImportRestarts             = "The current catalog is preserved; the import will start again."
	musicSchemaMessage              = "MusicBrainz updated its database schema. Update AIOSources to resume updates."
)

func trustedMusicExport(r *http.Request, via []*http.Request) error {
	host := strings.ToLower(r.URL.Hostname())
	port := r.URL.Port()
	if len(via) > 5 || r.URL.Scheme != "https" || r.URL.User != nil || (port != "" && port != "443") ||
		!(host == "metabrainz.org" || strings.HasSuffix(host, ".metabrainz.org") ||
			host == "musicbrainz.org" || strings.HasSuffix(host, ".musicbrainz.org") ||
			host == "archive.org" || strings.HasSuffix(host, ".archive.org")) {
		return errors.New("untrusted music export redirect")
	}
	return nil
}

func (s *musicSync) MusicState() bool { return s.jobRunning(jobMusic) }

func (s *musicSync) StartMusic(ctx context.Context, trigger string) error {
	if trigger != "manual" && trigger != "automatic" {
		return model.ErrInvalid
	}
	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		return err
	}
	if c.MusicBrainzSecret != "" {
		if _, err = s.key(ctx, c.MusicBrainzSecret); err != nil {
			return err
		}
	}
	return s.startJob(jobMusic, func(ctx context.Context) error { return s.SyncMusic(ctx, trigger) })
}

func (s *musicSync) StopMusic() { s.stopJob(jobMusic) }

func (s *musicSync) SyncMusic(ctx context.Context, trigger string) (syncErr error) {
	if trigger != "manual" && trigger != "automatic" {
		return model.ErrInvalid
	}
	release, locked, err := s.DB.AIOLock(ctx, "musicbrainz")
	if err != nil {
		return err
	}
	if !locked {
		return model.ErrBusy
	}
	defer release()

	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		return err
	}
	live := c.MusicBrainzSecret != ""
	if trigger == "automatic" {
		if !c.MusicBrainzEnabled {
			return nil
		}
		due, err := s.DB.Metadata.Music.MusicDue(ctx, c.MusicBrainzMinutes, live)
		if err != nil || !due {
			return err
		}
	}
	token := ""
	if live {
		token, err = s.key(ctx, c.MusicBrainzSecret)
		if err != nil {
			return err
		}
	}
	state, err := s.DB.Metadata.Music.MusicStatus(ctx)
	if err != nil {
		return err
	}

	h, err := s.beginOperation(ctx, "metadata", "musicbrainz", trigger, "music", "musicbrainz")
	if err != nil {
		return err
	}
	attempt := 0
	defer func() {
		h.finish(ctx, syncErr)
		final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		message := musicSchemaMessage
		if errors.Is(syncErr, music.ErrUnsupportedSchema) {
			_ = s.DB.Metadata.Music.MarkMusicNeedsExport(final, "schema_unsupported", musicSchemaMessage, true, time.Now().Add(6*time.Hour))
		} else if syncErr != nil {
			kept := musicImportRestarts
			if h.run.Phase == "music_replication" {
				kept = progressPreserved
			}
			var retryAt time.Time
			var requested bool
			message, retryAt, requested = s.catalogFailure(final, "Music", kept, syncErr, attempt)
			_ = s.DB.Metadata.Music.FailMusicUpdate(final, message, retryAt, requested)
		}
		_ = s.DB.Metadata.Music.RecordMusicInformationActivity(final, syncErr, message, h.run.Processed, h.run.Results["full_import"] > 0)
	}()
	if state.ProviderRetryAt != nil && state.ProviderRetryAt.After(time.Now()) {
		return &catalogError{message: "MusicBrainz requested a waiting period. The current catalog is preserved.", retryAt: *state.ProviderRetryAt}
	}
	attempt, err = s.DB.Metadata.Music.BeginMusicSync(ctx)
	if err != nil {
		return err
	}

	// Case 1: Initial import, changed catalog filters, or pending export recovery.
	if !state.Complete || state.NeedsExport || (state.Selection != "" && state.Selection != music.SelectionFromConfig(c).Key()) {
		return s.syncMusicExport(ctx, h, c, state, state.RecoveryReason)
	}

	// Case 2: Live Data Feed replication when an admin token is configured.
	if token != "" && state.ReplicationSequence > 0 {
		// If updates were paused for a long time (e.g. weeks or 3 months),
		// skip replaying hundreds/thousands of expired hourly packets and
		// recover directly from the latest bi-weekly fullexport.
		if state.ChangesThrough != nil && time.Since(*state.ChangesThrough) > musicReplicationMaxLag {
			return s.syncMusicExport(ctx, h, c, state, "replication_lag")
		}
		return s.syncMusicReplication(ctx, h, c, state, token)
	}

	// Case 3: Dump-only mode (no token, 100% CC0 core): poll LATEST and import
	// only when a newer twice-weekly snapshot is published.
	h.checkpoint(ctx, "music_snapshot")
	latest, err := s.fetchLatestMusicSnapshot(ctx, h)
	if err != nil {
		return err
	}
	h.run.Results["export_checked"] = 1
	if latest <= state.Snapshot {
		h.checkpoint(ctx, "up_to_date")
		return s.DB.Metadata.Music.TouchMusicCheck(ctx)
	}
	return s.importMusicSnapshot(ctx, h, c, latest, "")
}

func (s *musicSync) musicExportBaseURL() string {
	if s.MusicExportBase != "" {
		return strings.TrimRight(s.MusicExportBase, "/")
	}
	return musicBrainzExportBase
}

func (s *musicSync) musicReplicationBaseURL() string {
	if s.MusicReplicationBase != "" {
		return strings.TrimRight(s.MusicReplicationBase, "/")
	}
	return musicBrainzReplicationBase
}

func (s *musicSync) musicRequest(phase, label, endpoint string) catalogRequest {
	request := catalogRequest{client: s.MusicHTTP, wait: s.musicRate.wait, phase: phase, label: label, endpoint: endpoint, kept: musicImportRestarts}
	if s.MusicExportBase == "" {
		request.redirect = trustedMusicExport
	}
	return request
}

func (s *musicSync) fetchLatestMusicSnapshot(ctx context.Context, h *operationHistory) (string, error) {
	res, err := s.openCatalog(ctx, h, s.musicRequest("music_snapshot", "MusicBrainz export index", s.musicExportBaseURL()+"/LATEST"))
	if err != nil {
		return "", err
	}
	defer res.close()
	if res.StatusCode != http.StatusOK {
		return "", res.rejected()
	}
	body, err := io.ReadAll(io.LimitReader(res.body, 256))
	if err != nil {
		return "", res.readFailure(ctx)
	}
	snapshot, ok := music.ExportSnapshot(string(body))
	if !ok {
		return "", &catalogError{message: "The MusicBrainz export index returned an unexpected snapshot identifier."}
	}
	return snapshot, nil
}

func (s *musicSync) syncMusicExport(ctx context.Context, h *operationHistory, c model.AIOConfig, state model.MusicStatus, recoveryReason string) error {
	h.checkpoint(ctx, "music_snapshot")
	snapshot, err := s.fetchLatestMusicSnapshot(ctx, h)
	if err != nil {
		return err
	}
	h.run.Results["export_checked"] = 1
	if musicNeedsNewerExport(state.Snapshot, snapshot, recoveryReason != "") {
		message := "A newer MusicBrainz export is needed to continue. Existing music information is preserved."
		if state.SchemaUnsupported {
			message = musicSchemaMessage
		}
		return s.DB.Metadata.Music.MarkMusicNeedsExport(ctx, recoveryReason, message, state.SchemaUnsupported, time.Now().Add(6*time.Hour))
	}
	return s.importMusicSnapshot(ctx, h, c, snapshot, recoveryReason)
}

func musicNeedsNewerExport(published, latest string, recoveringContinuity bool) bool {
	return published != "" && (latest < published || (recoveringContinuity && latest == published))
}

func (s *musicSync) importMusicSnapshot(ctx context.Context, h *operationHistory, c model.AIOConfig, snapshot, recoveryReason string) error {
	var snapshotAt *time.Time
	if at, ok := music.ExportDate(snapshot); ok {
		snapshotAt = &at
	}
	sel := music.SelectionFromConfig(c)
	gen, err := s.DB.Metadata.Music.BeginMusicDump(ctx, sel, recoveryReason)
	if err != nil {
		return err
	}

	h.run.Results["full_import"] = 1

	// Phase 1: Stream mbdump.tar.bz2 (Core CC0 tables only).
	h.checkpoint(ctx, "music_dump")
	coreURL := s.musicExportBaseURL() + "/" + snapshot + "/mbdump.tar.bz2"
	header, err := s.streamMusicArchive(ctx, h, "music_dump", coreURL, music.WatchedCoreTables, gen)
	if err != nil {
		return err
	}
	// Phase 2: Stream mbdump-cover-art-archive.tar.bz2 (optional, on by default).
	if c.MusicBrainzIncludeCovers {
		if err = s.DB.Metadata.Music.SetMusicPhase(ctx, "covers"); err != nil {
			return err
		}
		h.checkpoint(ctx, "music_covers")
		coverURL := s.musicExportBaseURL() + "/" + snapshot + "/mbdump-cover-art-archive.tar.bz2"
		covers, err := s.streamMusicArchive(ctx, h, "music_covers", coverURL, music.WatchedCoverTables, gen)
		if err != nil {
			return err
		}
		if covers.SchemaSequence != header.SchemaSequence || (covers.ReplicationSequence > 0 && covers.ReplicationSequence != header.ReplicationSequence) {
			return &catalogError{message: "The MusicBrainz and cover art archives describe different snapshots. " + musicImportRestarts}
		}
	}

	// Phase 3: Project filtered release groups into aiosources.aio_works.
	if err = s.DB.Metadata.Music.SetMusicPhase(ctx, "projecting"); err != nil {
		return err
	}
	h.checkpoint(ctx, "music_projecting")
	lastHistory := time.Now()
	if _, _, _, err = s.DB.Metadata.Music.ProjectMusicCatalog(ctx, gen, sel, func(projected int64) {
		h.run.Processed += projected
		if time.Since(lastHistory) >= 5*time.Second {
			h.checkpoint(ctx, "music_projecting")
			lastHistory = time.Now()
		}
	}); err != nil {
		return err
	}

	// Phase 4: Prune old generation rows & commit final state + backfill queue.
	if err = s.DB.Metadata.Music.SetMusicPhase(ctx, "cleanup"); err != nil {
		return err
	}
	h.checkpoint(ctx, "music_cleanup")
	if err = s.DB.Metadata.Music.FinishMusicDump(ctx, gen, header, snapshot, snapshotAt, sel); err != nil {
		return err
	}
	h.checkpoint(ctx, "completed")
	return nil
}

func (s *musicSync) streamMusicArchive(ctx context.Context, h *operationHistory, callName, endpoint string, watched map[string]bool, gen int64) (music.DumpHeader, error) {
	request := s.musicRequest(callName, "MusicBrainz export", endpoint)
	request.archive = true
	res, err := s.openCatalog(ctx, h, request)
	if err != nil {
		return music.DumpHeader{}, err
	}
	defer res.close()
	if res.StatusCode != http.StatusOK {
		return music.DumpHeader{}, res.rejected()
	}
	lastHistory := time.Now()
	header, err := music.StreamDumpArchive(res.ctx, res.body, watched, 2000, func(batch music.DumpTableBatch) error {
		if err := s.DB.Metadata.Music.SaveMusicDumpBatch(ctx, gen, batch); err != nil {
			return err
		}
		h.run.Processed += int64(batch.Len())
		if time.Since(lastHistory) >= 5*time.Second {
			h.checkpoint(ctx, callName)
			lastHistory = time.Now()
		}
		return nil
	})
	if err != nil && res.ctx.Err() != nil {
		return music.DumpHeader{}, res.readFailure(ctx)
	}
	return header, err
}

func (s *musicSync) syncMusicReplication(ctx context.Context, h *operationHistory, c model.AIOConfig, state model.MusicStatus, token string) error {
	if err := s.DB.Metadata.Music.SetMusicPhase(ctx, "replication"); err != nil {
		return err
	}
	h.checkpoint(ctx, "music_replication")
	sel := music.SelectionFromConfig(c)
	seq := state.ReplicationSequence
	applied := 0

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if applied >= musicReplicationMaxPacketsInRun {
			return s.syncMusicExport(ctx, h, c, state, "replication_lag")
		}
		nextSeq := seq + 1
		// Keep the token strictly inside the outbound HTTP request; never log or
		// include the request URL in errors or diagnostics.
		endpoint := s.musicReplicationBaseURL() + "/replication-" + strconv.FormatInt(nextSeq, 10) + "-v2.tar.bz2?token=" + url.QueryEscape(token)
		packet, status, err := s.fetchReplicationPacket(ctx, h, endpoint, c.MusicBrainzIncludeCovers)
		if err != nil {
			if errors.Is(err, music.ErrIncompleteReplication) {
				return s.syncMusicExport(ctx, h, c, state, "packet_invalid")
			}
			return err
		}
		switch status {
		case http.StatusUnauthorized, http.StatusForbidden:
			return &catalogError{message: "MusicBrainz Live Data Feed rejected the token. Check the secret."}
		case http.StatusNotFound, http.StatusGone:
			// Distinguish between being caught up at the live tip vs. missing an
			// expired packet after a long pause (e.g. 3 months offline).
			if applied == 0 && state.ChangesThrough != nil && time.Since(*state.ChangesThrough) > 24*time.Hour {
				return s.syncMusicExport(ctx, h, c, state, "packet_expired")
			}
			if err = s.DB.Metadata.Music.TouchMusicCheck(ctx); err != nil {
				return err
			}
			h.checkpoint(ctx, "completed")
			return nil
		case http.StatusOK:
			if packet.ReplicationSequence != nextSeq {
				return s.syncMusicExport(ctx, h, c, state, "packet_invalid")
			}
			// Schema upgrade between packets: recover cleanly via fresh fullexport.
			if state.SchemaSequence > 0 && packet.SchemaSequence != state.SchemaSequence {
				return s.syncMusicExport(ctx, h, c, state, "schema_upgrade")
			}
			affected, err := s.DB.Metadata.Music.ApplyMusicReplicationPacket(ctx, packet, sel)
			if err != nil {
				return err
			}
			seq = nextSeq
			applied++
			h.run.Results["packets_applied"]++
			h.run.Processed += int64(affected)
			h.checkpoint(ctx, "music_replication")
			if !packet.Timestamp.IsZero() {
				ts := packet.Timestamp
				state.ChangesThrough = &ts
			}
			state.ReplicationSequence = seq
			state.SchemaSequence = packet.SchemaSequence
		default:
			return &catalogError{message: fmt.Sprintf("MusicBrainz Live Data Feed returned HTTP %d.", status)}
		}
	}
}

func (s *musicSync) fetchReplicationPacket(ctx context.Context, h *operationHistory, endpoint string, includeCovers bool) (music.ReplicationPacket, int, error) {
	request := s.musicRequest("music_replication", "MusicBrainz Live Data Feed", endpoint)
	// The token in this address must not follow a redirect to another host.
	request.redirect = nil
	request.kept = progressPreserved
	res, err := s.openCatalog(ctx, h, request)
	if err != nil {
		return music.ReplicationPacket{}, 0, err
	}
	defer res.close()
	if res.StatusCode != http.StatusOK {
		return music.ReplicationPacket{}, res.StatusCode, nil
	}
	packet, err := music.ParseReplicationPacket(ctx, io.LimitReader(res.body, 128<<20), includeCovers)
	return packet, http.StatusOK, err
}
