// Package config reads lonemark.toml: the settings of a deployment (the
// typst binary and library, the LLM and its credentials, and default grading
// delays), managed by whoever runs lonemark.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jo3-l/lonemark/internal/tomlx"
)

// Config is lonemark.toml.
type Config struct {
	TypstCommon string       `toml:"typst_common"` // directory, absolute once loaded; "" for the built-in copy
	Typst       string       `toml:"typst"`        // typst binary
	GradeDelay  Duration     `toml:"grade_delay"`  // deadline -> return, for every assignment
	GradeJitter Duration     `toml:"grade_jitter"` // + uniform random [0, jitter]
	Grader      GraderConfig `toml:"grader"`
}

func defaultConfig() *Config {
	return &Config{
		Typst:       "typst",
		GradeDelay:  Duration{24 * time.Hour},
		GradeJitter: Duration{12 * time.Hour},
		Grader:      GraderConfig{MaxCalls: 3},
	}
}

// defaultFile is the config file that a new home folder gets.
//
//go:embed default.toml
var defaultFile []byte

// Create writes the default config file at path, unless there's already a
// file there. It reports whether it did.
func Create(path string) (bool, error) {
	// Private: it may hold an API key.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = f.Write(defaultFile)
	if err := errors.Join(err, f.Close()); err != nil {
		return false, err
	}
	return true, nil
}

// Load reads the config file at path. A relative typst_common is resolved
// against the file's directory.
func Load(path string) (*Config, error) {
	cfg := defaultConfig()
	if err := tomlx.DecodeFileStrict(path, cfg); err != nil {
		return nil, err
	}
	if cfg.Grader.MaxCalls < 1 {
		return nil, fmt.Errorf("%s: [grader] max_calls must be at least 1", path)
	}
	if cfg.TypstCommon == "" {
		return cfg, nil
	}
	if !filepath.IsAbs(cfg.TypstCommon) {
		abs, err := filepath.Abs(filepath.Join(filepath.Dir(path), cfg.TypstCommon))
		if err != nil {
			return nil, err
		}
		cfg.TypstCommon = abs
	}
	if _, err := os.Stat(filepath.Join(cfg.TypstCommon, "assignment-template.typ")); err != nil {
		return nil, fmt.Errorf("%s: typst_common: %s does not contain assignment-template.typ", path, cfg.TypstCommon)
	}
	return cfg, nil
}

// GraderConfig selects the LLM used for grading.
type GraderConfig struct {
	Provider  string `toml:"provider"` // "anthropic", "openai" or "fake"
	Model     string `toml:"model"`
	BaseURL   string `toml:"base_url"`
	APIKey    string `toml:"api_key"`
	MaxTokens int    `toml:"max_tokens"`
	MaxCalls  int    `toml:"max_calls"` // per problem, over all retries; at least 1
	Effort    string `toml:"effort"`    // anthropic: output_config.effort; openai: reasoning_effort
}

// Duration is a time.Duration that parses from text like "24h" or "2d", e.g.
// in TOML.
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalText(b []byte) error {
	v, err := parseDuration(string(b))
	d.Duration = v
	return err
}

// parseDuration is time.ParseDuration plus a leading "d" (24h) unit, e.g.
// "1d12h".
func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	var days time.Duration
	if n, rest, ok := strings.Cut(s, "d"); ok {
		v, err := strconv.ParseFloat(n, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		days, s = time.Duration(v*float64(24*time.Hour)), rest
		if s == "" {
			return days, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q (use e.g. \"24h\", \"2d\", \"90m\")", s)
	}
	return days + d, nil
}
