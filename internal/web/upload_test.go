package web

import (
	"bytes"
	"maps"
	"mime/multipart"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jo3-l/lonemark/internal/db"
)

type uploadFile struct{ name, body string }

func TestReadUpload(t *testing.T) {
	read := func(files ...uploadFile) (*db.SubmissionContent, error) {
		t.Helper()
		var form bytes.Buffer
		mw := multipart.NewWriter(&form)
		for _, f := range files {
			w, err := mw.CreateFormFile("files", f.name)
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte(f.body))
		}
		mw.Close()
		r := httptest.NewRequest("POST", "/", &form)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
			t.Fatal(err)
		}
		return readUpload(r.MultipartForm.File["files"])
	}

	up, err := read(uploadFile{"fig.PNG", "png"}, uploadFile{"hw.typ", "src"}, uploadFile{"../tree.svg", "svg"})
	if err != nil {
		t.Fatal(err)
	}
	names := slices.Sorted(maps.Keys(up.Files))
	if up.Source != "src" || !slices.Equal(names, []string{"fig.PNG", "tree.svg"}) || string(up.Files["fig.PNG"]) != "png" {
		t.Errorf("got %+v", up)
	}

	up, err = read(uploadFile{"hw.typ", "a\r\nb\r\n"}, uploadFile{"fig.png", "\r\n"})
	if err != nil {
		t.Fatal(err)
	}
	if up.Source != "a\nb\n" || string(up.Files["fig.png"]) != "\r\n" {
		t.Errorf("only the .typ's line endings should be normalized, got %+v", up)
	}

	big := strings.Repeat("x", maxSource)
	if _, err := read(uploadFile{"hw.typ", big}); err != nil {
		t.Errorf(".typ at the limit: %v", err)
	}

	typ := uploadFile{"hw.typ", "src"}
	for _, tc := range []struct {
		files []uploadFile
		err   string
	}{
		{nil, "choose your .typ"},
		{[]uploadFile{{"fig.png", ""}}, "choose your .typ"},
		{[]uploadFile{typ, {"b.typ", ""}}, "only one .typ"},
		{[]uploadFile{typ, {"hw.zip", ""}}, "not hw.zip"},
		{[]uploadFile{typ, {"noext", ""}}, "not noext"},
		{[]uploadFile{typ, {"a.png", "1"}, {"a.png", "2"}}, "two files called a.png"},
		{[]uploadFile{{"hw.typ", big + "x"}}, "too large"},
	} {
		if _, err := read(tc.files...); err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%v: error %v, want %q", tc.files[:min(len(tc.files), 1)], err, tc.err)
		}
	}
}
