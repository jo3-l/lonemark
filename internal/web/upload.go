package web

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/jo3-l/lonemark/internal/assignmenttypst"
	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/typst"
)

// downloadTemplate serves the assignment's .typ, or a .zip of it and its
// figures (if it has at least one).
func (s *Server) downloadTemplate(w http.ResponseWriter, r *http.Request) {
	a := s.lookupAssignment(w, r)
	if a == nil {
		return
	}
	name := a.Course.ID + "-" + a.ID
	if a.Course.ID == db.AdhocID {
		name = a.ID
	}
	figures, err := s.db.AssignmentFiles(a.Key())
	if err != nil {
		s.serverError(w, err)
		return
	}
	if len(figures) == 0 {
		w.Header().Set("content-type", "text/plain; charset=utf-8")
		w.Header().Set("content-disposition", fmt.Sprintf(`attachment; filename="%s.typ"`, name))
		io.WriteString(w, assignmenttypst.Template(a))
		return
	}
	b, err := templateZip(name, a, figures)
	if err != nil {
		s.serverError(w, err)
		return
	}
	w.Header().Set("content-type", "application/zip")
	w.Header().Set("content-disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, name))
	w.Write(b)
}

// templateZip is a zip of the template (as name.typ) and the assignment's
// figures, inside a folder called name.
func templateZip(name string, a *db.Assignment, figures map[string][]byte) ([]byte, error) {
	files := mergeFiles(figures, map[string][]byte{name + ".typ": []byte(assignmenttypst.Template(a))})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, p := range slices.Sorted(maps.Keys(files)) {
		f, err := zw.Create(name + "/" + p)
		if err != nil {
			return nil, err
		}
		f.Write(files[p])
	}
	err := zw.Close()
	return buf.Bytes(), err
}

// maxUploadBytes limits all the files of an upload together.
const maxUploadBytes = 50 << 20 // 50 MB

// submit accepts an upload if it arrives before the deadline or while the
// assignment can be resubmitted, every problem block is intact, and it compiles.
func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	a := s.lookupAssignment(w, r)
	if a == nil {
		return
	}
	receivedAt := s.Now()
	p, err := s.progress(a, receivedAt)
	if err != nil {
		s.serverError(w, err)
		return
	}
	if p.Status != statusOpen && !p.CanResubmit {
		s.showAssignment(w, r, a, http.StatusUnprocessableEntity, uploadNotice{Err: closedUploadError(p, receivedAt)})
		return
	}
	figures, err := s.db.AssignmentFiles(a.Key())
	if err != nil {
		s.serverError(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	up, uploadErr := s.checkUpload(r, a, figures)
	if uploadErr != nil {
		s.showAssignment(w, r, a, http.StatusUnprocessableEntity, uploadNotice{Err: uploadErr})
		return
	}
	save := s.db.SaveSubmission
	if p.CanResubmit {
		save = s.db.SaveResubmission
	}
	if _, err := save(a.Key(), up, receivedAt); err != nil {
		s.serverError(w, err)
		return
	}
	http.Redirect(w, r, assignmentHref(a)+"?ok#submit", http.StatusSeeOther)
}

// uploadError is why an upload was refused.
type uploadError struct {
	Heading      string
	Message      string
	Details      string // shown preformatted, such as a compiler error
	LinkTemplate bool   // whether to offer the template, to compare the upload with
}

// closedUploadError says why an upload that arrived at receivedAt was refused,
// for an assignment that is neither open nor can be resubmitted.
func closedUploadError(p progress, receivedAt time.Time) *uploadError {
	switch {
	case p.Resubmitted():
		return &uploadError{
			Heading: "Not submitted: you already resubmitted",
			Message: "An assignment can be resubmitted only once.",
		}
	case p.Status == statusReturned:
		return &uploadError{
			Heading: "Not submitted: the time to resubmit is over",
			Message: fmt.Sprintf("Resubmitting closed %s.", formatDue(p.Grading.ResubmissionDeadline())),
		}
	}
	e := &uploadError{
		Heading: "Not submitted: the deadline has passed",
		Message: fmt.Sprintf("Submissions closed %s before your upload.", formatDuration(receivedAt.Sub(p.Assignment.Due))),
	}
	if p.Submission != nil {
		e.Message += fmt.Sprintf(" Your previous submission from %s will be the one that is graded.", formatTime(p.Submission.SubmittedAt))
	}
	return e
}

// checkUpload reads and validates an upload. figures are the assignment's,
// which answers may use.
func (s *Server) checkUpload(r *http.Request, a *db.Assignment, figures map[string][]byte) (*db.SubmissionContent, *uploadError) {
	err := r.ParseMultipartForm(maxUploadBytes)
	if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
		return nil, &uploadError{
			Heading: "Not submitted: the files are too large",
			Message: fmt.Sprintf("The limit is %d MB in total.", maxUploadBytes>>20),
		}
	}
	if err != nil {
		return nil, &uploadError{Heading: "Not submitted: the upload failed", Message: sentence(err)}
	}
	up, err := readUpload(r.MultipartForm.File["files"])
	if err != nil {
		return nil, &uploadError{Heading: "Not submitted", Message: sentence(err)}
	}
	up.Answers, err = assignmenttypst.CutAnswers(a, up.Source)
	if err != nil {
		return nil, &uploadError{
			Heading:      "Not submitted: your .typ file doesn't match the template",
			Message:      sentence(err) + " Please do not change any of the #problem[] markers; they must match the template exactly.",
			LinkTemplate: true,
		}
	}
	_, err = s.typst.RenderHTML(r.Context(), typst.Job{
		Source: up.Source,
		Files:  mergeFiles(figures, up.Files),
	})
	if err != nil {
		return nil, &uploadError{
			Heading: "Not submitted: your .typ file doesn't compile",
			Message: "Fix the error below and upload again.",
			Details: err.Error(),
		}
	}
	return up, nil
}

// sentence capitalizes err's message and ends it with a period.
func sentence(err error) string {
	msg := err.Error()
	return strings.ToUpper(msg[:1]) + msg[1:] + "."
}

// maxSource limits the .typ, which is sent whole with every LLM call.
const maxSource = 200 << 10 // 200 KB

// readUpload reads the files of an upload: one .typ, and any images it uses.
// Browsers send only the files' names, without folders, so the .typ has to
// refer to its images by name.
func readUpload(headers []*multipart.FileHeader) (*db.SubmissionContent, error) {
	typ := "" // the .typ file's name
	up := &db.SubmissionContent{Files: map[string][]byte{}}
	for _, h := range headers {
		name, ext := h.Filename, strings.ToLower(path.Ext(h.Filename))
		_, duplicate := up.Files[name]
		switch {
		case ext != ".typ" && !typst.IsImageName(name):
			return nil, fmt.Errorf("only a .typ file and images (%s) can be uploaded, not %s", strings.Join(typst.ImageExts, ", "), name)
		case ext == ".typ" && typ != "":
			return nil, fmt.Errorf("upload only one .typ file, not both %s and %s", typ, name)
		case ext == ".typ" && h.Size > maxSource:
			return nil, fmt.Errorf("the .typ file is too large (%d KB, the limit is %d KB)", (h.Size+1023)>>10, maxSource>>10)
		case duplicate:
			return nil, fmt.Errorf("there are two files called %s", name)
		}
		b, err := readFormFile(h)
		if err != nil {
			return nil, fmt.Errorf("could not read %s: %v", name, err)
		}
		if ext == ".typ" {
			// The grader quotes answers, and its quotes must match them exactly. It
			// writes "\n", so a "\r\n" in an answer would break quotes that span lines.
			typ, up.Source = name, strings.ReplaceAll(string(b), "\r\n", "\n")
		} else {
			up.Files[name] = b
		}
	}
	if typ == "" {
		return nil, errors.New("choose your .typ file, along with any images it uses")
	}
	return up, nil
}

func readFormFile(h *multipart.FileHeader) ([]byte, error) {
	f, err := h.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// mergeFiles combines file sets; later ones win on conflicting paths.
func mergeFiles(sets ...map[string][]byte) map[string][]byte {
	out := map[string][]byte{}
	for _, s := range sets {
		maps.Copy(out, s)
	}
	return out
}
