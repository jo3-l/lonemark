package llmgrader

import (
	"encoding/json"
	"time"
)

// callRecord is a line of the call log: one LLM call, for debugging and for
// seeing what grading cost. lonemark never reads it.
type callRecord struct {
	Time         time.Time `json:"time"`
	AssignmentID string    `json:"assignment_id"`
	ProblemID    string    `json:"problem_id"`
	CallNumber   int       `json:"call_number"`
	Model        string    `json:"model"`
	Usage        Usage     `json:"usage"`
	Error        string    `json:"error,omitempty"`
	ResponseText string    `json:"response_text"`
}

// logCall adds a call to the call log. Failing to isn't worth stopping
// grading for.
func (w *Worker) logCall(key, problemID string, call int, reply Reply, callErr error) {
	rec := callRecord{
		Time: w.Now().UTC(), AssignmentID: key, ProblemID: problemID, CallNumber: call,
		Model: w.cfg.Grader.Provider + "/" + w.cfg.Grader.Model,
		Usage: reply.Usage, ResponseText: reply.Text,
	}
	if callErr != nil {
		rec.Error = callErr.Error()
	}
	b, err := json.Marshal(rec)
	if err == nil {
		_, err = w.llmCallLog.Write(append(b, '\n'))
	}
	if err != nil {
		w.log.Printf("grader: %s: could not log an LLM call: %v", key, err)
	}
}
