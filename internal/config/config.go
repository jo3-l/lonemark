// Package config reads lonemark.toml, which contains the settings of a deployment:
// the typst binary and library, LLM credentials, default grading delays, and
// notifications.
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

	"github.com/BurntSushi/toml"
)

type Config struct {
	TypstCommon string       `toml:"typst_common"`
	Typst       string       `toml:"typst"`
	GradeDelay  Duration     `toml:"grade_delay"`
	GradeJitter Duration     `toml:"grade_jitter"`
	Grader      GraderConfig `toml:"grader"`
	Notify      NotifyConfig `toml:"notify"`
}

func defaultConfig() *Config {
	return &Config{
		Typst:       "typst",
		GradeDelay:  Duration{24 * time.Hour},
		GradeJitter: Duration{12 * time.Hour},
		Grader:      GraderConfig{MaxTokensPerCall: 16000, MaxCallsPerProblem: 3},
		Notify:      NotifyConfig{Desktop: true, NtfyServer: "https://ntfy.sh"},
	}
}

// defaultFile is the config file that a new home folder gets.
//
//go:embed default.toml
var defaultFile []byte

// Create writes the default config file at path unless there's already a
// file there, and returns whether the file was written to.
func Create(path string) (bool, error) {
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

// Load reads and validates the config file at path.
func Load(path string) (*Config, error) {
	cfg := defaultConfig()
	if err := decodeTOMLFileStrict(path, cfg); err != nil {
		return nil, err
	}
	if cfg.Grader.MaxTokensPerCall < 1 {
		return nil, fmt.Errorf("%s: [grader] max_tokens_per_call must be at least 1", path)
	}
	if cfg.Grader.MaxCallsPerProblem < 1 {
		return nil, fmt.Errorf("%s: [grader] max_calls_per_problem must be at least 1", path)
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

func decodeTOMLFileStrict(path string, v any) error {
	md, err := toml.DecodeFile(path, v)
	if errors.Is(err, fs.ErrNotExist) {
		return missingError{path, err}
	}
	if err != nil {
		return fmt.Errorf("%s: %v", path, err)
	}
	if und := md.Undecoded(); len(und) > 0 {
		var keys []string
		for _, k := range und {
			keys = append(keys, k.String())
		}
		return fmt.Errorf("%s: unknown keys: %s", path, strings.Join(keys, ", "))
	}
	return nil
}

type missingError struct {
	path string
	err  error
}

func (e missingError) Error() string { return e.path + ": missing" }
func (e missingError) Unwrap() error { return e.err }

// GraderConfig selects the LLM used for grading, and its default prompt.
type GraderConfig struct {
	DefaultPrompt      string `toml:"default_prompt"` // for courses without their own; "" means the built-in prompt
	Provider           string `toml:"provider"`       // "anthropic", "openai", or "fake" for development
	Model              string `toml:"model"`
	BaseURL            string `toml:"base_url"`
	APIKey             string `toml:"api_key"`
	MaxTokensPerCall   int    `toml:"max_tokens_per_call"`   // including thinking; at least 1
	MaxCallsPerProblem int    `toml:"max_calls_per_problem"` // over all retries; at least 1
	Effort             string `toml:"effort"`                // anthropic: output_config.effort; openai: reasoning_effort
}

// NotifyConfig selects how the student is told that grading results are returned.
type NotifyConfig struct {
	Desktop    bool   `toml:"desktop"`
	NtfyTopic  string `toml:"ntfy_topic"` // "" for no phone notifications
	NtfyServer string `toml:"ntfy_server"`
}

// Duration is a time.Duration that parses from text like "24h" or "2d".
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
