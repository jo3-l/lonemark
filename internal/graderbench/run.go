package graderbench

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Run is the results of one model on the corpus, or part of it.
type Run struct {
	Name     string    `json:"name"` // "opus-5.5-20261214-203015"
	Settings Settings  `json:"settings"`
	Started  time.Time `json:"started"`
	Results  []Result  `json:"results"`
}

// NewRun returns a run named after the model and start time.
func NewRun(model *Model, started time.Time, results []Result) *Run {
	return &Run{
		Name:     model.Name + "-" + started.Format("20060102-150405"),
		Settings: model.settings(), Started: started, Results: results,
	}
}

// Save writes the run to a JSON file in dir, and returns its path. It doesn't
// overwrite an existing run.
func (r *Run) Save(dir string) (string, error) {
	b, err := json.Marshal(r, jsontext.WithIndent("  "))
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, r.Name+".json")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("saving the run: %w", err)
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return "", err
	}
	return path, f.Close()
}
