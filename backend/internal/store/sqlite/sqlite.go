package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/samumatic/subrelay/backend/internal/model"
)

type Store struct {
	db *sql.DB
}

// maxSubscriptionVersions is how many history snapshots SaveSubscriptions keeps.
const maxSubscriptionVersions = 200

func New(path string) (*Store, error) {
	if path == "" {
		return nil, fmt.Errorf("sqlite path is required")
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("failed to create sqlite dir: %w", err)
	}

	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(0)

	store := &Store{db: db}
	if err := store.initSchema(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}

	return store, nil
}

func (s *Store) initSchema(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS subrelay_subscriptions (
			id TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			channel_id TEXT NOT NULL UNIQUE,
			source TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			groups_json TEXT NOT NULL DEFAULT '[]'
		);`,
		`CREATE TABLE IF NOT EXISTS subrelay_subscription_versions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			created_at TEXT NOT NULL,
			subscription_count INTEGER NOT NULL DEFAULT 0,
			subscriptions_json TEXT NOT NULL
		);`,
		// Watched state is just which videos were watched. first_seen_at and
		// source are local bookkeeping (when/where SubRelay first learned of
		// it) and are never synced.
		`CREATE TABLE IF NOT EXISTS subrelay_watched (
			video_id TEXT PRIMARY KEY,
			first_seen_at TEXT NOT NULL,
			source TEXT NOT NULL DEFAULT ''
		);`,
		// A tombstone is a deliberate local removal. group_name '' means the
		// whole channel was deleted; otherwise it was removed from that group.
		// Both keys are stored lower-cased.
		`CREATE TABLE IF NOT EXISTS subrelay_tombstones (
			channel_id TEXT NOT NULL,
			group_name TEXT NOT NULL DEFAULT '',
			deleted_at TEXT NOT NULL,
			PRIMARY KEY (channel_id, group_name)
		);`,
		`CREATE TABLE IF NOT EXISTS subrelay_settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			base_url TEXT NOT NULL DEFAULT '',
			timezone TEXT NOT NULL DEFAULT 'UTC',
			sync_interval_minutes INTEGER NOT NULL DEFAULT 30,
			import_retention_days INTEGER NOT NULL DEFAULT 30,
			auto_merge_imports INTEGER NOT NULL DEFAULT 0,
			enable_user_registration INTEGER NOT NULL DEFAULT 0,
			disable_email_password_login INTEGER NOT NULL DEFAULT 0,
			enable_companion_uploads INTEGER NOT NULL DEFAULT 1,
			enable_invidious_sync INTEGER NOT NULL DEFAULT 1,
			enable_tube_shelf_sync INTEGER NOT NULL DEFAULT 1,
			enable_youtube_import INTEGER NOT NULL DEFAULT 1,
			invidious_instance TEXT NOT NULL DEFAULT '',
			tube_shelf_endpoint TEXT NOT NULL DEFAULT '',
			notes TEXT NOT NULL DEFAULT '',
			oidc_enabled INTEGER NOT NULL DEFAULT 0,
			oidc_provider_id TEXT NOT NULL DEFAULT 'oidc',
			oidc_provider_name TEXT NOT NULL DEFAULT 'OIDC',
			oidc_discovery_url TEXT NOT NULL DEFAULT '',
			oidc_client_id TEXT NOT NULL DEFAULT '',
			oidc_client_secret TEXT NOT NULL DEFAULT '',
			oidc_scopes TEXT NOT NULL DEFAULT 'openid email profile',
			oidc_pkce INTEGER NOT NULL DEFAULT 1
		);`,
		`INSERT OR IGNORE INTO subrelay_settings (id) VALUES (1);`,
	}

	for _, stmt := range statements {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("failed to initialize sqlite schema: %w", err)
		}
	}

	if _, err := s.db.ExecContext(ctx, `ALTER TABLE subrelay_settings ADD COLUMN enable_user_registration INTEGER NOT NULL DEFAULT 0`); err != nil && !isDuplicateColumnErr(err) {
		return fmt.Errorf("failed to migrate subrelay_settings: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE subrelay_settings ADD COLUMN disable_email_password_login INTEGER NOT NULL DEFAULT 0`); err != nil && !isDuplicateColumnErr(err) {
		return fmt.Errorf("failed to migrate subrelay_settings: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE subrelay_settings ADD COLUMN enable_invidious_sync INTEGER NOT NULL DEFAULT 1`); err != nil && !isDuplicateColumnErr(err) {
		return fmt.Errorf("failed to migrate subrelay_settings: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE subrelay_settings ADD COLUMN enable_tube_shelf_sync INTEGER NOT NULL DEFAULT 1`); err != nil && !isDuplicateColumnErr(err) {
		return fmt.Errorf("failed to migrate subrelay_settings: %w", err)
	}

	if _, err := s.db.ExecContext(ctx, `ALTER TABLE subrelay_subscriptions ADD COLUMN groups_json TEXT NOT NULL DEFAULT '[]'`); err != nil && !isDuplicateColumnErr(err) {
		return fmt.Errorf("failed to migrate subrelay_subscriptions: %w", err)
	}

	if err := s.migrateLegacyWatchedTable(ctx); err != nil {
		return err
	}

	if err := s.ensureInitialSubscriptionVersion(ctx); err != nil {
		return err
	}

	return nil
}

func (s *Store) ListSubscriptions(ctx context.Context) ([]model.Subscription, error) {
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, title, channel_id, source, updated_at, groups_json
		 FROM subrelay_subscriptions
		 ORDER BY updated_at DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list subscriptions: %w", err)
	}
	defer rows.Close()

	out := make([]model.Subscription, 0)
	for rows.Next() {
		var sub model.Subscription
		var updated string
		var groupsRaw string
		if err := rows.Scan(&sub.ID, &sub.Title, &sub.ChannelID, &sub.Source, &updated, &groupsRaw); err != nil {
			return nil, fmt.Errorf("failed to parse subscriptions: %w", err)
		}
		if groupsRaw != "" && groupsRaw != "[]" {
			// A malformed value just reads as "no groups" rather than failing the whole list.
			_ = json.Unmarshal([]byte(groupsRaw), &sub.Groups)
		}

		parsed, parseErr := time.Parse(time.RFC3339Nano, updated)
		if parseErr != nil {
			parsed = time.Now().UTC()
		}
		sub.UpdatedAt = parsed
		out = append(out, sub)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read subscriptions: %w", err)
	}

	return out, nil
}

func (s *Store) SaveSubscriptions(ctx context.Context, subscriptions []model.Subscription) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin subscription transaction: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM subrelay_subscriptions`); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("failed to clear subscriptions: %w", err)
	}

	stmt, err := tx.PrepareContext(
		ctx,
		`INSERT INTO subrelay_subscriptions (id, title, channel_id, source, updated_at, groups_json)
		 VALUES (?, ?, ?, ?, ?, ?)`,
	)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("failed to prepare subscription insert: %w", err)
	}
	defer stmt.Close()

	for _, sub := range subscriptions {
		updatedAt := sub.UpdatedAt
		if updatedAt.IsZero() {
			updatedAt = time.Now().UTC()
		}

		groupsJSON := "[]"
		if len(sub.Groups) > 0 {
			encoded, err := json.Marshal(sub.Groups)
			if err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("failed to encode subscription groups: %w", err)
			}
			groupsJSON = string(encoded)
		}

		if _, err := stmt.ExecContext(
			ctx,
			sub.ID,
			sub.Title,
			sub.ChannelID,
			sub.Source,
			updatedAt.Format(time.RFC3339Nano),
			groupsJSON,
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("failed to save subscriptions: %w", err)
		}
	}

	normalized := make([]model.Subscription, len(subscriptions))
	copy(normalized, subscriptions)
	for idx := range normalized {
		if normalized[idx].UpdatedAt.IsZero() {
			normalized[idx].UpdatedAt = time.Now().UTC()
		}
	}

	versionPayload, err := json.Marshal(normalized)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("failed to encode subscription version: %w", err)
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO subrelay_subscription_versions (created_at, subscription_count, subscriptions_json)
		 VALUES (?, ?, ?)`,
		time.Now().UTC().Format(time.RFC3339Nano),
		len(normalized),
		string(versionPayload),
	); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("failed to write subscription version: %w", err)
	}

	// Keep only the newest versions so history can't grow without bound.
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM subrelay_subscription_versions
		 WHERE id NOT IN (SELECT id FROM subrelay_subscription_versions ORDER BY id DESC LIMIT ?)`,
		maxSubscriptionVersions,
	); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("failed to prune subscription versions: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit subscriptions: %w", err)
	}

	return nil
}

func (s *Store) ListSubscriptionVersions(ctx context.Context, limit int) ([]model.SubscriptionVersionSummary, error) {
	if limit <= 0 {
		limit = 100
	}

	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, created_at, subscription_count
		 FROM subrelay_subscription_versions
		 ORDER BY id DESC
		 LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list subscription versions: %w", err)
	}
	defer rows.Close()

	versions := make([]model.SubscriptionVersionSummary, 0)
	for rows.Next() {
		var item model.SubscriptionVersionSummary
		var createdAtRaw string
		if err := rows.Scan(&item.ID, &createdAtRaw, &item.SubscriptionCount); err != nil {
			return nil, fmt.Errorf("failed to parse subscription versions: %w", err)
		}
		createdAt, err := time.Parse(time.RFC3339Nano, createdAtRaw)
		if err != nil {
			createdAt = time.Now().UTC()
		}
		item.CreatedAt = createdAt
		versions = append(versions, item)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate subscription versions: %w", err)
	}

	return versions, nil
}

func (s *Store) GetSubscriptionVersion(ctx context.Context, id int64) (model.SubscriptionVersion, error) {
	var version model.SubscriptionVersion
	var createdAtRaw string
	var payload string
	err := s.db.QueryRowContext(
		ctx,
		`SELECT id, created_at, subscription_count, subscriptions_json
		 FROM subrelay_subscription_versions
		 WHERE id = ?`,
		id,
	).Scan(&version.ID, &createdAtRaw, &version.SubscriptionCount, &payload)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return version, fmt.Errorf("subscription version not found")
		}
		return version, fmt.Errorf("failed to load subscription version: %w", err)
	}

	createdAt, err := time.Parse(time.RFC3339Nano, createdAtRaw)
	if err != nil {
		createdAt = time.Now().UTC()
	}
	version.CreatedAt = createdAt

	if payload == "" {
		version.Subscriptions = []model.Subscription{}
		return version, nil
	}

	if err := json.Unmarshal([]byte(payload), &version.Subscriptions); err != nil {
		return model.SubscriptionVersion{}, fmt.Errorf("failed to decode subscription version: %w", err)
	}

	return version, nil
}

func (s *Store) ensureInitialSubscriptionVersion(ctx context.Context) error {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM subrelay_subscription_versions`).Scan(&count); err != nil {
		return fmt.Errorf("failed to inspect subscription versions: %w", err)
	}
	if count > 0 {
		return nil
	}

	current, err := s.ListSubscriptions(ctx)
	if err != nil {
		return err
	}

	payload, err := json.Marshal(current)
	if err != nil {
		return fmt.Errorf("failed to encode initial subscription version: %w", err)
	}

	if _, err := s.db.ExecContext(
		ctx,
		`INSERT INTO subrelay_subscription_versions (created_at, subscription_count, subscriptions_json)
		 VALUES (?, ?, ?)`,
		time.Now().UTC().Format(time.RFC3339Nano),
		len(current),
		string(payload),
	); err != nil {
		return fmt.Errorf("failed to create initial subscription version: %w", err)
	}

	return nil
}

func (s *Store) LoadSettings(ctx context.Context) (model.AppSettings, error) {
	var settings model.AppSettings
	var oidcEnabled int
	var oidcPkce int
	var autoMergeImports int
	var enableUserRegistration int
	var disableEmailPasswordLogin int
	var enableCompanionUploads int
	var enableInvidiousSync int
	var enableTubeShelfSync int
	var enableYouTubeImport int

	err := s.db.QueryRowContext(
		ctx,
		`SELECT
			base_url,
			timezone,
			sync_interval_minutes,
			import_retention_days,
			auto_merge_imports,
			enable_user_registration,
			disable_email_password_login,
			enable_companion_uploads,
			enable_invidious_sync,
			enable_tube_shelf_sync,
			enable_youtube_import,
			invidious_instance,
			tube_shelf_endpoint,
			notes,
			oidc_enabled,
			oidc_provider_id,
			oidc_provider_name,
			oidc_discovery_url,
			oidc_client_id,
			oidc_client_secret,
			oidc_scopes,
			oidc_pkce
		FROM subrelay_settings
		WHERE id = 1`,
	).Scan(
		&settings.BaseURL,
		&settings.Timezone,
		&settings.SyncIntervalMinutes,
		&settings.ImportRetentionDays,
		&autoMergeImports,
		&enableUserRegistration,
		&disableEmailPasswordLogin,
		&enableCompanionUploads,
		&enableInvidiousSync,
		&enableTubeShelfSync,
		&enableYouTubeImport,
		&settings.InvidiousInstance,
		&settings.TubeShelfEndpoint,
		&settings.Notes,
		&oidcEnabled,
		&settings.OidcProviderId,
		&settings.OidcProviderName,
		&settings.OidcDiscoveryUrl,
		&settings.OidcClientId,
		&settings.OidcClientSecret,
		&settings.OidcScopes,
		&oidcPkce,
	)
	if err != nil {
		return settings, fmt.Errorf("failed to load settings: %w", err)
	}

	settings.AutoMergeImports = autoMergeImports == 1
	settings.EnableUserRegistration = enableUserRegistration == 1
	settings.DisableEmailPasswordLogin = disableEmailPasswordLogin == 1
	settings.EnableCompanionUploads = enableCompanionUploads == 1
	settings.EnableInvidiousSync = enableInvidiousSync == 1
	settings.EnableTubeShelfSync = enableTubeShelfSync == 1
	settings.EnableYouTubeImport = enableYouTubeImport == 1
	settings.OidcEnabled = oidcEnabled == 1
	settings.OidcPkce = oidcPkce == 1

	return settings, nil
}

func (s *Store) SaveSettings(ctx context.Context, settings model.AppSettings) error {
	_, err := s.db.ExecContext(
		ctx,
		`UPDATE subrelay_settings
		SET
			base_url = ?,
			timezone = ?,
			sync_interval_minutes = ?,
			import_retention_days = ?,
			auto_merge_imports = ?,
			enable_user_registration = ?,
			disable_email_password_login = ?,
			enable_companion_uploads = ?,
			enable_invidious_sync = ?,
			enable_tube_shelf_sync = ?,
			enable_youtube_import = ?,
			invidious_instance = ?,
			tube_shelf_endpoint = ?,
			notes = ?,
			oidc_enabled = ?,
			oidc_provider_id = ?,
			oidc_provider_name = ?,
			oidc_discovery_url = ?,
			oidc_client_id = ?,
			oidc_client_secret = ?,
			oidc_scopes = ?,
			oidc_pkce = ?
		WHERE id = 1`,
		settings.BaseURL,
		settings.Timezone,
		settings.SyncIntervalMinutes,
		settings.ImportRetentionDays,
		boolToInt(settings.AutoMergeImports),
		boolToInt(settings.EnableUserRegistration),
		boolToInt(settings.DisableEmailPasswordLogin),
		boolToInt(settings.EnableCompanionUploads),
		boolToInt(settings.EnableInvidiousSync),
		boolToInt(settings.EnableTubeShelfSync),
		boolToInt(settings.EnableYouTubeImport),
		settings.InvidiousInstance,
		settings.TubeShelfEndpoint,
		settings.Notes,
		boolToInt(settings.OidcEnabled),
		settings.OidcProviderId,
		settings.OidcProviderName,
		settings.OidcDiscoveryUrl,
		settings.OidcClientId,
		settings.OidcClientSecret,
		settings.OidcScopes,
		boolToInt(settings.OidcPkce),
	)
	if err != nil {
		return fmt.Errorf("failed to save settings: %w", err)
	}

	return nil
}

func tombstoneKeys(t model.Tombstone) (string, string) {
	return strings.ToLower(strings.TrimSpace(t.ChannelID)), strings.ToLower(strings.TrimSpace(t.Group))
}

func (s *Store) ListTombstones(ctx context.Context) ([]model.Tombstone, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT channel_id, group_name, deleted_at FROM subrelay_tombstones ORDER BY channel_id, group_name`)
	if err != nil {
		return nil, fmt.Errorf("failed to list tombstones: %w", err)
	}
	defer rows.Close()

	out := make([]model.Tombstone, 0)
	for rows.Next() {
		var t model.Tombstone
		var deletedAt string
		if err := rows.Scan(&t.ChannelID, &t.Group, &deletedAt); err != nil {
			return nil, fmt.Errorf("failed to parse tombstones: %w", err)
		}
		if parsed, err := time.Parse(time.RFC3339Nano, deletedAt); err == nil {
			t.DeletedAt = parsed
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read tombstones: %w", err)
	}
	return out, nil
}

func (s *Store) AddTombstones(ctx context.Context, tombstones []model.Tombstone) error {
	if len(tombstones) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin tombstone transaction: %w", err)
	}
	for _, t := range tombstones {
		channel, group := tombstoneKeys(t)
		if channel == "" {
			continue
		}
		at := t.DeletedAt
		if at.IsZero() {
			at = time.Now()
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO subrelay_tombstones (channel_id, group_name, deleted_at) VALUES (?, ?, ?)
			 ON CONFLICT(channel_id, group_name) DO UPDATE SET deleted_at = excluded.deleted_at`,
			channel, group, at.UTC().Format(time.RFC3339Nano),
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("failed to save tombstone: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit tombstones: %w", err)
	}
	return nil
}

func (s *Store) RemoveTombstones(ctx context.Context, tombstones []model.Tombstone) error {
	if len(tombstones) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin tombstone transaction: %w", err)
	}
	for _, t := range tombstones {
		channel, group := tombstoneKeys(t)
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM subrelay_tombstones WHERE channel_id = ? AND group_name = ?`, channel, group,
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("failed to remove tombstone: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit tombstones: %w", err)
	}
	return nil
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func isDuplicateColumnErr(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "duplicate column name")
}

// migrateLegacyWatchedTable moves watched videos from the short-lived
// timestamped table (subrelay_watched_videos) into subrelay_watched, keeping
// only the video ids, then drops it.
func (s *Store) migrateLegacyWatchedTable(ctx context.Context) error {
	var exists int
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'subrelay_watched_videos'`,
	).Scan(&exists); err != nil {
		return fmt.Errorf("failed to inspect watched tables: %w", err)
	}
	if exists == 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to migrate watched videos: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO subrelay_watched (video_id, first_seen_at, source)
		SELECT video_id, watched_at, source FROM subrelay_watched_videos`); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("failed to migrate watched videos: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE subrelay_watched_videos`); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("failed to drop legacy watched table: %w", err)
	}
	return tx.Commit()
}

func (s *Store) ListWatchedVideoIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT video_id FROM subrelay_watched ORDER BY video_id`)
	if err != nil {
		return nil, fmt.Errorf("failed to list watched videos: %w", err)
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to parse watched videos: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read watched videos: %w", err)
	}
	return out, nil
}

func (s *Store) AddWatchedVideoIDs(ctx context.Context, videoIDs []string, source string) (int, error) {
	if len(videoIDs) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("failed to begin watched transaction: %w", err)
	}
	stmt, err := tx.PrepareContext(
		ctx,
		`INSERT OR IGNORE INTO subrelay_watched (video_id, first_seen_at, source) VALUES (?, ?, ?)`,
	)
	if err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("failed to prepare watched insert: %w", err)
	}
	defer stmt.Close()

	now := time.Now().UTC().Format(time.RFC3339)
	added := 0
	for _, id := range videoIDs {
		result, err := stmt.ExecContext(ctx, id, now, source)
		if err != nil {
			_ = tx.Rollback()
			return 0, fmt.Errorf("failed to save watched videos: %w", err)
		}
		if n, err := result.RowsAffected(); err == nil {
			added += int(n)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("failed to commit watched videos: %w", err)
	}
	return added, nil
}
