package gfrenew

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

const (
	appConfigFolder = "GFile-Renew"
	configFileName  = "config.json"
	historyFileName = "history.json"
	maxHistoryItems = 200
)

var storeMu sync.Mutex

// Settings holds persisted user preferences for the GUI (and shared defaults).
type Settings struct {
	RememberProxy    bool   `json:"remember_proxy"`
	Proxy            string `json:"proxy"`
	AutoClipboard    bool   `json:"auto_clipboard"`
	Theme            string `json:"theme"` // "system", "light", "dark"
	DefaultMultiMode string `json:"default_multi_mode"`
	Timeout          int    `json:"timeout"`
	Verify           bool   `json:"verify"`
	KeepTemp         bool   `json:"keep_temp"`
	TempDir          string `json:"temp_dir"`
}

// DefaultSettings returns sensible initial preferences.
func DefaultSettings() Settings {
	return Settings{
		RememberProxy:    true,
		Proxy:            "",
		AutoClipboard:    true,
		Theme:            "system",
		DefaultMultiMode: "matomete",
		Timeout:          DefaultTimeout,
		Verify:           true,
		KeepTemp:         false,
		TempDir:          "",
	}
}

// HistoryEntry records a completed link renewal.
type HistoryEntry struct {
	ID          string        `json:"id"`
	CreatedAt   string        `json:"created_at"`
	OriginalURL string        `json:"original_url"`
	Lifetime    int           `json:"lifetime"`
	MultiMode   string        `json:"multi_mode"`
	Items       []RenewedItem `json:"items"`
}

// ConfigDir returns the per-user configuration directory for GFile-Renew.
func ConfigDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = defaultTempBase()
	}
	dir := filepath.Join(base, appConfigFolder)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// LoadSettings reads persisted settings or returns defaults when missing.
func LoadSettings() Settings {
	return LoadSettingsFromDir("")
}

// LoadSettingsFromDir reads settings from a specified dir (or ConfigDir when empty).
func LoadSettingsFromDir(dir string) Settings {
	storeMu.Lock()
	defer storeMu.Unlock()

	s := DefaultSettings()
	if dir == "" {
		var err error
		dir, err = ConfigDir()
		if err != nil {
			return s
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, configFileName))
	if err != nil {
		return s
	}
	_ = json.Unmarshal(data, &s)
	if s.Timeout <= 0 {
		s.Timeout = DefaultTimeout
	}
	if s.DefaultMultiMode != "matomete" && s.DefaultMultiMode != "separate" {
		s.DefaultMultiMode = "matomete"
	}
	if s.Theme != "system" && s.Theme != "light" && s.Theme != "dark" {
		s.Theme = "system"
	}
	return s
}

// SaveSettings writes settings to the user config directory.
func SaveSettings(s Settings) error {
	return SaveSettingsToDir("", s)
}

// SaveSettingsToDir writes settings to a specified dir (or ConfigDir when empty).
func SaveSettingsToDir(dir string, s Settings) error {
	storeMu.Lock()
	defer storeMu.Unlock()

	if dir == "" {
		var err error
		dir, err = ConfigDir()
		if err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if s.Timeout <= 0 {
		s.Timeout = DefaultTimeout
	}
	if s.DefaultMultiMode != "matomete" && s.DefaultMultiMode != "separate" {
		s.DefaultMultiMode = "matomete"
	}
	if s.Theme != "system" && s.Theme != "light" && s.Theme != "dark" {
		s.Theme = "system"
	}
	if !s.RememberProxy {
		s.Proxy = ""
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, configFileName), data, 0o600)
}

// LoadHistory reads persisted renewal history (newest first).
func LoadHistory() []HistoryEntry {
	return LoadHistoryFromDir("")
}

// LoadHistoryFromDir reads history from a specified dir (or ConfigDir when empty).
func LoadHistoryFromDir(dir string) []HistoryEntry {
	storeMu.Lock()
	defer storeMu.Unlock()

	if dir == "" {
		var err error
		dir, err = ConfigDir()
		if err != nil {
			return []HistoryEntry{}
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, historyFileName))
	if err != nil {
		return []HistoryEntry{}
	}
	var list []HistoryEntry
	if err := json.Unmarshal(data, &list); err != nil || list == nil {
		return []HistoryEntry{}
	}
	return list
}

// AppendHistory prepends an entry to history and caps the stored count.
func AppendHistory(entry HistoryEntry) error {
	return AppendHistoryInDir("", entry)
}

// AppendHistoryInDir prepends an entry in a specified dir (or ConfigDir when empty).
func AppendHistoryInDir(dir string, entry HistoryEntry) error {
	storeMu.Lock()
	defer storeMu.Unlock()

	if dir == "" {
		var err error
		dir, err = ConfigDir()
		if err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var list []HistoryEntry
	if data, err := os.ReadFile(filepath.Join(dir, historyFileName)); err == nil {
		_ = json.Unmarshal(data, &list)
	}
	list = append([]HistoryEntry{entry}, list...)
	if len(list) > maxHistoryItems {
		list = list[:maxHistoryItems]
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, historyFileName), data, 0o600)
}

// ClearHistory deletes all persisted renewal history entries.
func ClearHistory() error {
	return ClearHistoryInDir("")
}

// ClearHistoryInDir deletes history in a specified dir (or ConfigDir when empty).
func ClearHistoryInDir(dir string) error {
	storeMu.Lock()
	defer storeMu.Unlock()

	if dir == "" {
		var err error
		dir, err = ConfigDir()
		if err != nil {
			return err
		}
	}
	path := filepath.Join(dir, historyFileName)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
