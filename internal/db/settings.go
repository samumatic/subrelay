package db

import (
	"database/sql"
	"strconv"
)

// Defaults of the instance settings. Values are stored as strings.
var Defaults = map[string]string{
	"registration":  "0",
	"oidc_only":     "0",
	"sync_minutes":  "30",
	"youtube_hours": "6",
}

// Setting returns an instance setting or its default.
func Setting(d *sql.DB, key string) string {
	var v string
	if err := d.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v); err != nil {
		return Defaults[key]
	}
	return v
}

// SettingInt returns an instance setting as a number, at least min.
func SettingInt(d *sql.DB, key string, min int) int {
	n, err := strconv.Atoi(Setting(d, key))
	if err != nil {
		n, _ = strconv.Atoi(Defaults[key])
	}
	return max(n, min)
}

// SetSetting stores an instance setting.
func SetSetting(d *sql.DB, key, value string) error {
	_, err := d.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
