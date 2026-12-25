package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// lookTool sucht ein Werkzeug: neben der EXE, im PATH, dann in den üblichen Windows-Ordnern.
func lookTool(name string, globs ...string) string {
	if self, err := os.Executable(); err == nil {
		for _, p := range []string{filepath.Join(filepath.Dir(self), name+".exe"), filepath.Join(filepath.Dir(self), "tools", name+".exe")} {
			if exists(p) {
				return p
			}
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, g := range globs {
		if m, _ := filepath.Glob(g); len(m) > 0 && exists(m[len(m)-1]) {
			return m[len(m)-1]
		}
	}
	return ""
}

func pf(parts ...string) string {
	return filepath.Join(append([]string{os.Getenv("ProgramFiles")}, parts...)...)
}

// Erst vorhandene Installationen, dann die von Flux GPT selbst geholten.
func or(a string, b func() string) string {
	if a != "" {
		return a
	}
	return b()
}

func ffmpeg() string {
	return or(lookTool("ffmpeg", filepath.Join(localDir(), "Microsoft", "WinGet", "Links", "ffmpeg.exe"), pf("ffmpeg", "bin", "ffmpeg.exe")),
		func() string { return ownTool("ffmpeg", "ffmpeg.exe") })
}
func magick() string {
	return or(lookTool("magick", pf("ImageMagick-*", "magick.exe")), func() string { return ownTool("magick", "magick.exe") })
}
func soffice() string { return lookTool("soffice", pf("LibreOffice", "program", "soffice.exe")) }
func pandoc() string {
	return or(lookTool("pandoc", filepath.Join(localDir(), "Pandoc", "pandoc.exe"), pf("Pandoc", "pandoc.exe")),
		func() string { return ownTool("pandoc", "pandoc.exe") })
}
func tesseract() string {
	return lookTool("tesseract", pf("Tesseract-OCR", "tesseract.exe"), filepath.Join(localDir(), "Programs", "Tesseract-OCR", "tesseract.exe"))
}
func ocrmypdf() string {
	return lookTool("ocrmypdf",
		filepath.Join(localDir(), "OCR-PDF-Studio", "ocr-env", "Scripts", "ocrmypdf.exe"),
		filepath.Join(homeDir(), ".local", "bin", "ocrmypdf.exe"))
}

// ocrPython ist die Python-Umgebung von OCRmyPDF (für PPI-Wahl, Zusammenführen, PDF zu Bild).
func ocrPython() string {
	if o := ocrmypdf(); o != "" {
		for _, n := range []string{"python.exe", "python"} {
			if p := filepath.Join(filepath.Dir(o), n); exists(p) {
				return p
			}
		}
	}
	return ""
}

// findIn sucht eine Engine in den Ordnern, die Flux Studio V6.4 angelegt hat.
func findIn(root, name string) string {
	found := ""
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.EqualFold(d.Name(), name) {
			found = p
			return fs.SkipAll
		}
		return nil
	})
	return found
}

func studioDir() string { return filepath.Join(localDir(), "FluxStudio") }
func modelDir() string  { return filepath.Join(studioDir(), "models") }
