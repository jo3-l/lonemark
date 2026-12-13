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

	"github.com/jo3-l/lonemark/internal/answerfile"
	"github.com/jo3-l/lonemark/internal/db"
	"github.com/jo3-l/lonemark/internal/typsthtml"
)

// downloadTemplate serves the assignment's .typ, or a .zip of it and its
// figures.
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
		io.WriteString(w, answerfile.Template(a))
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
	files := mergeFiles(figures, map[string][]byte{name + ".typ": []byte(answerfile.Template(a))})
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

// submit accepts an upload if every problem block is intact, it compiles, and
// the deadline hasn't passed by the time that's checked.
func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	a := s.lookupAssignment(w, r)
	if a == nil {
		return
	}
	figures, err := s.db.AssignmentFiles(a.Key())
	if err != nil {
		s.serverError(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	up, err := s.checkUpload(r, a, figures, s.Now())
	// Receiving and compiling the upload takes time. If the deadline passed
	// meanwhile, grading may have started without this submission.
	now := s.Now()
	if err == nil && !now.Before(a.Due) {
		err = errors.New("The deadline passed before your upload was received and checked, so it wasn't submitted.")
	}
	if err == nil {
		_, err = s.db.SaveSubmission(a.Key(), up, now)
	}
	if err != nil {
		s.showAssignment(w, r, a, http.StatusUnprocessableEntity, uploadNotice{Err: err.Error()})
		return
	}
	http.Redirect(w, r, assignmentHref(a)+"?ok#submit", http.StatusSeeOther)
}

// checkUpload reads and validates an upload. figures are the assignment's, which
// answers may use. Its errors are shown to the student as they are.
func (s *Server) checkUpload(r *http.Request, a *db.Assignment, figures map[string][]byte, now time.Time) (*db.SubmissionContent, error) {
	if !now.Before(a.Due) {
		return nil, errors.New("Submissions closed at the deadline.")
	}
	err := r.ParseMultipartForm(maxUploadBytes)
	if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
		return nil, fmt.Errorf("The files are too large; the limit is %d MB in total.", maxUploadBytes>>20)
	}
	if err != nil {
		return nil, fmt.Errorf("Upload failed: %v.", err)
	}
	up, err := readUpload(r.MultipartForm.File["files"])
	if err != nil {
		return nil, capitalize(err)
	}
	up.Answers, err = answerfile.Cut(a, up.Source)
	if err != nil {
		return nil, capitalize(err)
	}
	// The whole submission must compile (as HTML, like every render).
	_, err = s.typst.RenderHTML(r.Context(), typsthtml.Job{
		Source: useHTMLHeader(up.Source),
		Files:  mergeFiles(figures, up.Files),
	})
	if err != nil {
		return nil, fmt.Errorf("It doesn't compile:\n%v", err)
	}
	return up, nil
}

func capitalize(err error) error {
	msg := err.Error()
	return fmt.Errorf("%s%s.", strings.ToUpper(msg[:1]), msg[1:])
}

// maxSource limits the .typ, which is sent whole with every LLM call.
const maxSource = 200 << 10 // 200 KB

// imageExts are the image formats that Typst reads.
var imageExts = []string{".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp"}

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
		case ext != ".typ" && !slices.Contains(imageExts, ext):
			return nil, fmt.Errorf("only a .typ file and images (%s) can be uploaded, not %s", strings.Join(imageExts, ", "), name)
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
