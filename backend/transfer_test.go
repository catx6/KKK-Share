package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilenames(t *testing.T) {
	for _, name := range []string{"Доклад.pptx", "photo.JPG", "submitted notes.txt", "work.2026.zip", "Видео... 🎞️.mp4"} {
		if !validFilename(name) {
			t.Errorf("rejected %q", name)
		}
	}
	for _, name := range []string{"", "note", "docx", "notes.html", "slides.pptm", "program.exe.zip", "notes.txt ", "bad\nname.txt", "image.svg"} {
		if validFilename(name) {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestDownloadRanges(t *testing.T) {
	for _, test := range []struct {
		header string
		valid  bool
	}{
		{"", true}, {"bytes=0-9", true}, {"bytes=12-", true}, {"bytes=-8", true},
		{"bytes=500-", false}, {"bytes=-0", false}, {"bytes=12-2", false}, {"bytes=0-1,4-7", false}, {"items=1-2", false},
	} {
		if got := validRange(test.header, 60); got != test.valid {
			t.Errorf("%q: got %v", test.header, got)
		}
	}
}

func TestPasswordAndScopedDigest(t *testing.T) {
	app := &application{secret: []byte(strings.Repeat("x", 32))}
	if app.digest("link", "same") == app.digest("session", "same") {
		t.Fatal("tokens share digest scope")
	}
	salt := randomBytes(16)
	stored := passwordHash("independent secret", salt)
	if !verifyPassword("independent secret", stored) || verifyPassword("wrong secret", stored) || verifyPassword("x", stored[:16]) {
		t.Fatal("password verification mismatch")
	}
}

func TestFormatMatchesOfficeContainer(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "package"))
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	for _, entry := range []struct{ name, content string }{
		{"[Content_Types].xml", `<?xml version="1.0"?><Types><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"word/document.xml", "<document/>"},
	} {
		dest, err := archive.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = dest.Write([]byte(entry.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err = archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if err = checkFormat(file.Name(), "ok.docx"); err != nil {
		t.Fatal(err)
	}
	if err = checkFormat(file.Name(), "wrong.xlsx"); err == nil {
		t.Fatal("mismatched container accepted")
	}
}

func FuzzFilename(f *testing.F) {
	for _, name := range []string{"slides.pptx", "photo.jpeg", "notes.md", "презентация.zip", ""} {
		f.Add(name)
	}
	f.Fuzz(func(t *testing.T, name string) {
		if validFilename(name) && (strings.ContainsAny(name, "/\\:\x00\n\r") || len(name) > 255) {
			t.Fatal("invalid characters or length")
		}
	})
}

func TestMP4Container(t *testing.T) {
	box := func(name, payload string) string {
		return string([]byte{0, 0, 0, byte(8 + len(payload))}) + name + payload
	}
	ftyp := box("ftyp", "mp42\x00\x00\x00\x00isom")
	movie := box("moov", box("mvhd", "data"))
	media := box("mdat", "media")
	path := filepath.Join(t.TempDir(), "sample")
	for _, test := range []struct {
		content string
		valid   bool
	}{
		{box("free", "") + ftyp + media + movie, true},
		{ftyp + movie + media, true},
		{ftyp + media, false},
		{ftyp + movie + media[:len(media)-1], false},
		{box("ftyp", "qt  \x00\x00\x00\x00") + movie + media, false},
	} {
		if err := os.WriteFile(path, []byte(test.content), 0600); err != nil {
			t.Fatal(err)
		}
		if err := checkFormat(path, "Видео... 🎞️.mp4"); (err == nil) != test.valid {
			t.Errorf("valid=%v, got %v", test.valid, err)
		}
	}
}
