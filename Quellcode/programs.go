// Zusatzprogramme per Knopfdruck holen, ohne WinGet und ohne Administratorrechte, wo möglich.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type tool struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Found   bool   `json:"found"`
	Install bool   `json:"install"` // lässt sich aus dem Programm heraus installieren
	Page    bool   `json:"page"`    // sonst: Download-Seite öffnen
}

func toolStatus() []tool {
	return []tool{
		{"ffmpeg", "FFmpeg", ffmpeg() != "", true, false},
		{"magick", "ImageMagick", magick() != "", true, false},
		{"pandoc", "Pandoc", pandoc() != "", true, false},
		{"tesseract", "Tesseract", tesseract() != "", true, false},
		{"ocrmypdf", "OCRmyPDF", ocrmypdf() != "", true, false},
		{"libreoffice", "LibreOffice", soffice() != "", false, true},
	}
}

var toolPages = map[string]string{"libreoffice": "https://www.libreoffice.org/download/download-libreoffice/"}

func programDir(id string) string { return filepath.Join(dataDir(), "programme", id) }

// ownTool sucht ein Werkzeug, das Flux GPT selbst installiert hat.
func ownTool(id, exe string) string { return findIn(programDir(id), exe) }

type source struct {
	releases string // Pfad hinter repos/
	match    func(name string) bool
}

func named(prefix, suffix string) func(string) bool {
	return func(n string) bool { return strings.HasPrefix(n, prefix) && strings.HasSuffix(n, suffix) }
}

var sources = map[string]source{
	"ffmpeg":    {"BtbN/FFmpeg-Builds/releases/tags/latest", named("ffmpeg-master-latest-win64-gpl.zip", "")},
	"7zr":       {"ip7z/7zip/releases?per_page=5", named("7zr.exe", "")},
	"pandoc":    {"jgm/pandoc/releases?per_page=10", named("pandoc-", "-windows-x86_64.zip")},
	"tesseract": {"tesseract-ocr/tesseract/releases?per_page=20", named("tesseract-ocr-w64-setup-", ".exe")},
	"uv":        {"astral-sh/uv/releases?per_page=5", named("uv-x86_64-pc-windows-msvc.zip", "")},
}

type release struct {
	Assets []struct {
		Name, Digest string
		URL          string `json:"browser_download_url"`
	}
}

func findAsset(ctx context.Context, s source) (url, name, sha string, err error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", githubAPI+s.releases, nil)
	req.Header.Set("User-Agent", "FluxGPT/"+version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", "", fmt.Errorf("GitHub antwortet mit HTTP %d (später erneut versuchen)", resp.StatusCode)
	}
	var raw json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return "", "", "", err
	}
	var list []release
	if json.Unmarshal(raw, &list) != nil {
		var one release
		if err := json.Unmarshal(raw, &one); err != nil {
			return "", "", "", err
		}
		list = []release{one}
	}
	for _, rel := range list {
		for _, a := range rel.Assets {
			if s.match(a.Name) {
				return a.URL, filepath.Base(a.Name), strings.TrimPrefix(a.Digest, "sha256:"), nil
			}
		}
	}
	return "", "", "", errors.New("keine passende Windows-Datei beim Anbieter gefunden")
}

// ImageMagick liefert die tragbare Version über sein eigenes Archiv.
var magickIndex = "https://download.imagemagick.org/archive/binaries/"

var magickRe = regexp.MustCompile(`ImageMagick-(7)\.(\d+)\.(\d+)-(\d+)-portable-Q16-HDRI-x64\.7z`)

// newestMagick wählt aus dem Verzeichnis die höchste Versionsnummer.
func newestMagick(listing string) string {
	best, bestKey := "", ""
	for _, m := range magickRe.FindAllStringSubmatch(listing, -1) {
		key := ""
		for _, n := range m[1:] {
			key += fmt.Sprintf("%06s.", n)
		}
		if key > bestKey {
			best, bestKey = m[0], key
		}
	}
	return best
}

func findMagick(ctx context.Context) (url, name, sha string, err error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", magickIndex, nil)
	req.Header.Set("User-Agent", "FluxGPT/"+version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", "", fmt.Errorf("HTTP %d bei %s", resp.StatusCode, magickIndex)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", "", "", err
	}
	if name = newestMagick(string(b)); name == "" {
		return "", "", "", errors.New("keine passende Windows-Datei beim Anbieter gefunden")
	}
	return magickIndex + name, name, "", nil
}

// fetch lädt die neueste passende Datei in den Ablageordner.
func fetch(j *Job, id, what string) (string, error) {
	j.say("Suche " + what + " …")
	var url, name, sha string
	var err error
	if id == "magick" {
		url, name, sha, err = findMagick(j.ctx)
	} else {
		url, name, sha, err = findAsset(j.ctx, sources[id])
	}
	if err != nil {
		return "", err
	}
	dest := filepath.Join(programDir("downloads"), name)
	os.Remove(dest)
	return dest, download(j.ctx, url, dest, sha, report(j, what))
}

// swap ersetzt den Programmordner erst, wenn der neue vollständig ist.
func swap(id, exe string, fill func(dir string) error) error {
	dir := programDir(id)
	tmp := dir + ".neu"
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := fill(tmp); err != nil {
		return err
	}
	if findIn(tmp, exe) == "" {
		return errors.New("Das Paket enthält keine " + exe)
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(tmp, dir)
}

func installTool(j *Job, id string) error {
	switch id {
	case "ffmpeg", "pandoc":
		file, err := fetch(j, id, map[string]string{"ffmpeg": "FFmpeg", "pandoc": "Pandoc"}[id])
		if err != nil {
			return err
		}
		defer os.Remove(file)
		j.say("Entpacke …")
		return swap(id, id+".exe", func(dir string) error { return unzip(file, dir) })
	case "magick":
		// Die tragbare Version kommt als 7z; das kleine 7zr.exe von 7-Zip entpackt sie.
		sevenZip, err := fetch(j, "7zr", "7-Zip")
		if err != nil {
			return err
		}
		defer os.Remove(sevenZip)
		file, err := fetch(j, "magick", "ImageMagick")
		if err != nil {
			return err
		}
		defer os.Remove(file)
		j.say("Entpacke …")
		return swap(id, "magick.exe", func(dir string) error {
			return run(j.ctx, j, nil, sevenZip, "x", "-y", "-o"+dir, file)
		})
	case "tesseract":
		file, err := fetch(j, id, "Tesseract")
		if err != nil {
			return err
		}
		j.say("Bitte im Installationsfenster von Tesseract weiterklicken …")
		if err := runInstaller(j.ctx, file); err != nil {
			return fmt.Errorf("Installation nicht abgeschlossen: %w", err)
		}
		os.Remove(file)
		if tesseract() == "" {
			return errors.New("Tesseract wurde nach der Installation nicht gefunden")
		}
		return nil
	case "ocrmypdf":
		return installOCRmyPDF(j)
	}
	return errors.New("Unbekanntes Programm.")
}

// installOCRmyPDF macht dasselbe wie Setup-OCR.ps1 aus dem OCR PDF Studio.
func installOCRmyPDF(j *Job) error {
	file, err := fetch(j, "uv", "uv (Python-Verwaltung)")
	if err != nil {
		return err
	}
	defer os.Remove(file)
	if err := swap("uv", "uv.exe", func(dir string) error { return unzip(file, dir) }); err != nil {
		return err
	}
	uv := ownTool("uv", "uv.exe")
	env := filepath.Join(localDir(), "OCR-PDF-Studio", "ocr-env")
	python := filepath.Join(env, "Scripts", "python.exe")
	if !exists(python) {
		j.say("Richte Python ein …")
		_ = os.RemoveAll(env)
		if err := run(j.ctx, j, nil, uv, "venv", "--python", "3.13", env); err != nil {
			return fmt.Errorf("Python-Umgebung: %w", err)
		}
	}
	j.say("Installiere OCRmyPDF … das dauert ein paar Minuten")
	if err := run(j.ctx, j, nil, uv, "pip", "install", "--python", python, "--upgrade", "ocrmypdf", "pypdfium2", "pikepdf"); err != nil {
		return fmt.Errorf("OCRmyPDF-Installation: %w", err)
	}
	return nil
}

func handleInstall(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	for _, t := range toolStatus() {
		if t.ID == id && t.Install {
			started(w, startDownload("tool-"+id, engineSem, func(j *Job) error {
				defer forgetLanguages()
				return installTool(j, id)
			}))
			return
		}
	}
	fail(w, "Unbekanntes Programm.")
}

func handleOpenPage(w http.ResponseWriter, r *http.Request) {
	url := toolPages[r.URL.Query().Get("id")]
	if url == "" {
		fail(w, "Unbekanntes Programm.")
		return
	}
	if err := openBrowser(url); err != nil {
		fail(w, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{})
}
