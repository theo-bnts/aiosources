package auditlog

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

var activityIdentity = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func validateActivityPage(options model.ListOptions) error {
	if options.Limit < 1 || options.Limit > 200 || options.Offset < 0 || options.Offset > 1000000 || len(options.Query) > 500 || !model.ValidSelection(options.ProviderID, func(value string) bool { return len(value) <= 128 }) || len(options.RunID) > 128 {
		return model.ErrInvalid
	}
	return nil
}

func (s *Log) Logs(ctx context.Context, options model.LogOptions) (model.List[model.LogEntry], error) {
	result := model.List[model.LogEntry]{Items: []model.LogEntry{}, Limit: options.Limit, Offset: options.Offset}
	if err := validateActivityPage(options.ListOptions); err != nil {
		return result, err
	}
	if options.Service != "" && options.Service != "igdb" && options.Service != "tmdb" && options.Service != "software" && options.Service != "openlibrary" && options.Service != "musicbrainz" && !model.IsDebridService(options.Service) && options.Service != "network" {
		return result, model.ErrInvalid
	}
	if len(options.Scopes) > 100 {
		return result, model.ErrInvalid
	}
	for _, scope := range options.Scopes {
		prefix, id, ok := strings.Cut(scope, ":")
		if !ok || !activityIdentity.MatchString(id) || (prefix != "source" && (prefix != "service" || (id != "igdb" && id != "tmdb" && id != "software" && id != "openlibrary" && id != "musicbrainz" && id != "network" && !model.IsDebridService(id)))) {
			return result, model.ErrInvalid
		}
	}
	for _, level := range options.Levels {
		if !model.IsActivityLevel(level) {
			return result, model.ErrInvalid
		}
	}
	if options.From != nil && options.To != nil && options.From.After(*options.To) {
		return result, model.ErrInvalid
	}
	levels := options.Levels
	if len(levels) == 0 {
		levels = model.ActivityLevels()
	}
	args := []any{levels, options.ProviderID, options.RunID, options.Query, options.From, options.To, options.Service, options.Scopes}
	// Lists show the first characters of a run ID: they find it too. The whole ID
	// alone keeps the index.
	where := ` WHERE level=ANY($1::text[]) AND ($2='' OR provider_id=ANY(string_to_array($2,','))) AND ($3='' OR run_id=$3 OR (length($3)<36 AND starts_with(run_id,$3)))
 AND ($4='' OR strpos(lower(message||' '||title||' '||kind||' '||provider_id||' '||run_id||' '||service),lower($4))>0)
 AND ($5::timestamptz IS NULL OR created_at >= $5) AND ($6::timestamptz IS NULL OR created_at <= $6)
 AND ($7='' OR service=$7)
 AND (COALESCE(cardinality($8::text[]),0)=0 OR ('source:'||provider_id)=ANY($8) OR ('service:'||service)=ANY($8))`
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, postgres.Wrap("begin activity query", err)
	}
	defer postgres.Rollback(tx)
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM aiosources.activity_logs"+where, args...).Scan(&result.Total); err != nil {
		return result, postgres.Wrap("count activity logs", err)
	}
	args = append(args, options.Limit, options.Offset)
	rows, err := tx.Query(ctx, "SELECT id,level,kind,message,provider_id,run_id,created_at,data,service,title FROM aiosources.activity_logs"+where+" ORDER BY created_at DESC,id DESC LIMIT $9 OFFSET $10", args...)
	if err != nil {
		return result, postgres.Wrap("list activity logs", err)
	}
	defer rows.Close()
	for rows.Next() {
		var entry model.LogEntry
		var data []byte
		if err := rows.Scan(&entry.ID, &entry.Level, &entry.Kind, &entry.Message, &entry.ProviderID, &entry.RunID, &entry.CreatedAt, &data, &entry.Service, &entry.Title); err != nil {
			return result, postgres.Wrap("read activity log", err)
		}
		entry.Data, err = postgres.DecodeObject(data)
		if err != nil {
			return result, postgres.Wrap("decode activity metadata", err)
		}
		result.Items = append(result.Items, entry)
	}
	if err := rows.Err(); err != nil {
		return result, postgres.Wrap("list activity logs", err)
	}
	return result, postgres.Wrap("finish activity query", tx.Commit(ctx))
}

// RecordActivity records independent service/scheduler events. Never pass secret
// values, URLs, request headers, source documents or payloads. Messages are
// canonicalized by kind rather than trusting arbitrary error strings; the message
// argument is intentionally not persisted. Metadata uses the same SQL typed
// allowlist as collection events; unknown keys and nonmatching types are dropped.
// Each call creates an event except consecutive schedule.failed for one provider,
// which is deduplicated until another schedule.* activity records recovery. Calls
// are serialized per provider so multiple schedulers cannot create alert storms.
func (s *Log) RecordActivity(ctx context.Context, level, kind, message, providerID, runID string, data map[string]any) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin service activity", err)
	}
	defer postgres.Rollback(tx)
	if err := RecordTx(ctx, tx, level, kind, message, providerID, runID, data); err != nil {
		return err
	}
	return postgres.Wrap("commit service activity", tx.Commit(ctx))
}

func RecordTx(ctx context.Context, tx pgx.Tx, level, kind, message, providerID, runID string, data map[string]any) error {
	if !model.IsActivityLevel(level) || (providerID != "" && !activityIdentity.MatchString(providerID)) || (runID != "" && !activityIdentity.MatchString(runID)) {
		return model.ErrInvalid
	}
	if !isAccessActivityKind(kind) {
		switch kind {
		case "catalog.trusted_link_created", "catalog.trusted_exported", "catalog.trusted_failed":
		case "maintenance.books_completed", "maintenance.books_failed", "maintenance.books_interrupted",
			"maintenance.games_completed", "maintenance.games_failed", "maintenance.games_interrupted",
			"maintenance.software_completed", "maintenance.software_failed", "maintenance.software_interrupted",
			"maintenance.music_completed", "maintenance.music_failed", "maintenance.music_interrupted",
			"maintenance.videos_completed", "maintenance.videos_failed", "maintenance.videos_interrupted",
			"maintenance.metadata_completed", "maintenance.metadata_failed", "maintenance.metadata_interrupted",
			"maintenance.mapping_completed", "maintenance.mapping_failed", "maintenance.mapping_interrupted",
			"maintenance.cache_completed", "maintenance.cache_failed", "maintenance.cache_interrupted":
		case "catalog.public_link_created", "catalog.public_exported", "catalog.public_failed":
		case "network.settings_changed", "network.test_completed", "network.test_failed":
		case "security.virustotal_settings_changed":
		case "notifications.channel_saved", "notifications.channel_deleted", "notifications.alert_sent", "notifications.alert_failed":
		case "service.started", "service.stopped", "service.failed", "scheduler.started", "scheduler.stopped", "scheduler.failed", "schedule.failed", "schedule.queued", "schedule.skipped",
			"health.warning", "health.recovered", "history.retention_failed", "history.retention_recovered", "storage.sources_reset",
			"storage.database_exported", "storage.database_imported",
			"torznab.searched", "torznab.failed", "torznab.public_searched", "torznab.public_failed":
		default:
			return model.ErrInvalid
		}
	}
	encoded, err := postgres.JSONObject(data)
	if err != nil {
		return err
	}
	id, err := postgres.NewID()
	if err != nil {
		return err
	}
	if strings.HasPrefix(kind, "schedule.") {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", postgres.ProviderLockKey("activity:"+providerID)); err != nil {
			return postgres.Wrap("lock schedule activity", err)
		}
		if kind == "schedule.failed" {
			var lastKind string
			err := tx.QueryRow(ctx, `SELECT kind FROM aiosources.activity_logs WHERE provider_id=$1 AND kind LIKE 'schedule.%' ORDER BY id DESC LIMIT 1`, providerID).Scan(&lastKind)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return postgres.Wrap("read previous schedule activity", err)
			}
			if lastKind == kind {
				return nil
			}
		}
	}
	// Keep ordinary activity compatible with the earlier catalog migrations.
	// Network and catalog maintenance events are only emitted after the service
	// column exists.
	if message, ok := activityCustomMessages[kind]; ok {
		_, err = tx.Exec(ctx, `INSERT INTO aiosources.activity_logs(event_id,level,kind,message,provider_id,run_id,data) VALUES($1,$2,$3,$7,$4,$5,aiosources.safe_activity_data($6))`,
			"activity-"+id, level, kind, providerID, runID, encoded, message)
	} else if service := activityServiceForKind(kind); service != "" {
		_, err = tx.Exec(ctx, `INSERT INTO aiosources.activity_logs(event_id,level,kind,message,provider_id,run_id,data,service) VALUES($1,$2,$3,aiosources.activity_message($3),$4,$5,aiosources.safe_activity_data($6),$7)`,
			"activity-"+id, level, kind, providerID, runID, encoded, service)
	} else {
		_, err = tx.Exec(ctx, `INSERT INTO aiosources.activity_logs(event_id,level,kind,message,provider_id,run_id,data) VALUES($1,$2,$3,aiosources.activity_message($3),$4,$5,aiosources.safe_activity_data($6))`,
			"activity-"+id, level, kind, providerID, runID, encoded)
	}
	if err != nil {
		return postgres.Wrap("record service activity", err)
	}
	return nil
}

var activityCustomMessages = map[string]string{
	"security.public_credentials_changed":  "Public credential policy changed",
	"security.public_seeders_enabled":      "Public seeder checks enabled",
	"security.public_seeders_disabled":     "Public seeder checks disabled",
	"security.public_trending_enabled":     "Public Trending enabled",
	"security.public_trending_disabled":    "Public Trending disabled",
	"security.trusted_user_changed":        "Trusted user account updated",
	"security.trusted_user_deleted":        "Trusted user account deleted",
	"security.virustotal_settings_changed": "VirusTotal file scanning settings changed",
	"catalog.trusted_link_created":         "Trusted user catalog connection created",
	"catalog.trusted_exported":             "Trusted user catalog exported",
	"catalog.trusted_failed":               "Trusted user catalog export failed",
	"storage.database_exported":            "Database backup exported",
	"storage.database_imported":            "Database backup restored",
	"notifications.channel_saved":          "Notification channel saved",
	"notifications.channel_deleted":        "Notification channel deleted",
	"notifications.alert_sent":             "Release alert notification sent",
	"notifications.alert_failed":           "Release alert notification delivery failed",
}

var activityServicePrefixes = []struct {
	prefix  string
	service string
}{
	{prefix: "network.", service: "network"},
	{prefix: "maintenance.books_", service: "openlibrary"},
	{prefix: "maintenance.videos_", service: "tmdb"},
	{prefix: "maintenance.games_", service: "igdb"},
	{prefix: "maintenance.software_", service: "software"},
	{prefix: "maintenance.music_", service: "musicbrainz"},
}

func activityServiceForKind(kind string) string {
	for _, entry := range activityServicePrefixes {
		if strings.HasPrefix(kind, entry.prefix) {
			return entry.service
		}
	}
	return ""
}
