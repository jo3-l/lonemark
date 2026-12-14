package graderbench

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Run is the results of one model on the corpus, or part of it.
type Run struct {
	Name      string    `json:"name"`       // "opus-5.5-20261214-203015"
	ModelName string    `json:"model_name"` // "opus-5.5"
	Settings  Settings  `json:"settings"`
	Started   time.Time `json:"started"`
	Results   []Result  `json:"results"`
}

// NewRun returns a run named after the model and start time.
func NewRun(model *Model, started time.Time, results []Result) *Run {
	return &Run{
		Name:      model.Name + "-" + started.Format("20060102-150405"),
		ModelName: model.Name, Settings: model.settings(), Started: started, Results: results,
	}
}

// LoadRun reads the run called name from dir.
func LoadRun(dir, name string) (*Run, error) {
	path := filepath.Join(dir, name+".json")
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var run Run
	if err := json.Unmarshal(b, &run); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &run, nil
}

// Save writes the run to <dir>/<run name>.json. It doesn't overwrite an existing run.
func (r *Run) Save(dir string) error {
	b, err := json.Marshal(r, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, r.Name+".json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("saving the run: %w", err)
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}
