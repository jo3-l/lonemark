// Package tomlx holds TOML helpers shared by lonemark's packages.
package tomlx

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/BurntSushi/toml"
)

// DecodeFileStrict decodes the TOML file at path into v, rejecting unknown
// keys. If the file does not exist, the error satisfies
// errors.Is(err, fs.ErrNotExist).
func DecodeFileStrict(path string, v any) error {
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
