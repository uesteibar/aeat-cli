package update

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/uesteibar/aeat-cli/internal/atomicfile"
)

const (
	// EnvNoCheck turns the check off for one user.
	EnvNoCheck = "AEAT_NO_UPDATE_CHECK"

	// SettingsPath holds the update settings of the machine, which root
	// writes with aeat config set update.check and aeat update --channel.
	// Not in the config of the broker: the broker never reads them, a
	// machine with the CLI only has no broker config, and an older broker
	// after a rollback would not know the keys.
	SettingsPath = "/etc/aeat/update.json"

	// Interval is the time between two checks, failed or not.
	Interval = 24 * time.Hour
	// CheckTimeout bounds one check of the release list.
	CheckTimeout = 2 * time.Second

	cacheDir  = "aeat"
	cacheFile = "update.json"

	modeCache    = 0o600
	modeCacheDir = 0o700
	modeSettings = 0o644
	modeEtcDir   = 0o755
)

// Settings are the update settings of the machine.
type Settings struct {
	Check   *bool   `json:"check,omitempty"` // nil: on
	Channel Channel `json:"channel,omitempty"`
}

// LoadSettings reads the settings; a missing file is the default.
func LoadSettings(path string) (Settings, error) {
	var s Settings
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return Settings{}, err
	}
	if s.Channel != "" {
		if _, ok := ParseChannel(string(s.Channel)); !ok {
			return Settings{}, errors.New(path + ": unknown channel " + string(s.Channel))
		}
	}
	return s, nil
}

// SaveSettings writes the settings for every user to read.
func SaveSettings(path string, s Settings) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeIn(path, append(data, '\n'), modeSettings, modeEtcDir)
}

// Cache is what the last check found.
type Cache struct {
	Checked  time.Time `json:"checked"`
	Releases []Release `json:"releases"`
}

// due: a day after the last check, or when the clock went back.
func (c Cache) due(now time.Time) bool {
	return c.Checked.IsZero() || now.Sub(c.Checked) >= Interval || now.Before(c.Checked)
}

// CachePath is $XDG_CACHE_HOME/aeat/update.json, or ~/.cache/aeat/update.json.
// No home: no cache, and then no check.
func CachePath(getenv func(string) string) (string, bool) {
	if x := getenv("XDG_CACHE_HOME"); filepath.IsAbs(x) {
		return filepath.Join(x, cacheDir, cacheFile), true
	}
	if h := getenv("HOME"); filepath.IsAbs(h) {
		return filepath.Join(h, ".cache", cacheDir, cacheFile), true
	}
	return "", false
}

func loadCache(path string) Cache {
	var c Cache
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &c) != nil {
		return Cache{}
	}
	return c
}

func saveCache(path string, c Cache) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return writeIn(path, data, modeCache, modeCacheDir)
}

// writeIn writes path, after making its folder with dirMode.
func writeIn(path string, data []byte, mode, dirMode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return err
	}
	return atomicfile.Write(path, data, mode, nil)
}

// Checker answers whether a newer release exists.
type Checker struct {
	Installed string
	Getenv    func(string) string
	Now       func() time.Time
	Settings  func() Settings
	List      func(context.Context) ([]Release, error) // the network
	// SkipCache avoids reading or writing a cache under HOME or
	// XDG_CACHE_HOME (used when running as root).
	SkipCache bool
}

// Result is what the CLI shows.
type Result struct {
	Notice *Notice
	Dev    bool // a build from source: told of nothing older
	Off    bool // the user or the machine turned the check off
}

// Check reads the cache, and with network asks for the release list when
// the cache is a day old. A failed check is silent and waits a day too.
func (c Checker) Check(ctx context.Context, network bool) Result {
	v, tagged := ParseVersion(c.Installed)
	res := Result{Dev: !tagged || v.Dev()}
	if e := c.Getenv(EnvNoCheck); e != "" && e != "0" {
		return Result{Dev: res.Dev, Off: true}
	}
	set := c.Settings()
	if set.Check != nil && !*set.Check {
		return Result{Dev: res.Dev, Off: true}
	}
	ch := set.Channel
	if ch == "" {
		ch = DefaultChannel(c.Installed)
	}
	if !tagged {
		return res
	}
	if c.SkipCache {
		if !network {
			return res
		}
		ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
		list, err := c.List(ctx)
		cancel()
		if err == nil {
			res.Notice = Available(c.Installed, slim(list), ch)
		}
		return res
	}
	path, ok := CachePath(c.Getenv)
	if !ok {
		return res
	}
	cache := loadCache(path)
	if network && cache.due(c.Now()) {
		ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
		list, err := c.List(ctx)
		cancel()
		cache.Checked = c.Now()
		if err == nil {
			cache.Releases = slim(list)
		}
		_ = saveCache(path, cache)
	}
	res.Notice = Available(c.Installed, cache.Releases, ch)
	return res
}

// Local is the check of this machine: the settings of SettingsPath, the
// cache of the user (skipped when running as root), and the release source
// of this build.
func Local(installed string, getenv func(string) string) func(ctx context.Context, network bool) Result {
	return func(ctx context.Context, network bool) Result {
		c := Checker{
			Installed: installed,
			Getenv:    getenv,
			Now:       time.Now,
			SkipCache: os.Geteuid() == 0,
			Settings: func() Settings {
				s, _ := LoadSettings(SettingsPath)
				return s
			},
			List: func(ctx context.Context) ([]Release, error) {
				src, err := NewSource(CheckTimeout)
				if err != nil {
					return nil, err
				}
				return src.Releases(ctx)
			},
		}
		return c.Check(ctx, network)
	}
}

// slim keeps what the notice needs.
func slim(list []Release) []Release {
	out := make([]Release, 0, len(list))
	for _, r := range list {
		out = append(out, Release{Tag: r.Tag, Prerelease: r.Prerelease, Security: r.Security})
	}
	return out
}
