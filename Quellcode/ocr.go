package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed rasterize_pdf.py
var rasterizeScript string

var (
	tessMu sync.Mutex
	prepMu sync.Mutex
	// Unter Windows liegen die Daten neben tesseract.exe; diese Orte gelten beim Entwickeln.
	unixTessdata = []string{"/usr/share/tesseract-ocr/5/tessdata", "/usr/share/tessdata"}
	langRe       = regexp.MustCompile(`^[a-z]{3}(_[A-Za-z0-9]+)*$`)
	tessURL      = "https://raw.githubusercontent.com/tesseract-ocr/tessdata_fast/main/"
)

func ownTessdata() string { return filepath.Join(dataDir(), "tessdata") }

// systemTessdata ist der Sprachordner der vorhandenen Installation.
func systemTessdata() string {
	c := []string{filepath.Join(localDir(), "OCR-PDF-Studio", "tessdata"), os.Getenv("TESSDATA_PREFIX")}
	if t := tesseract(); t != "" {
		c = append(c, filepath.Join(filepath.Dir(t), "tessdata"))
	}
	for _, root := range c {
		if root == "" {
			continue
		}
		// Manche Installationen legen die Daten in einem Unterordner "tessdata" ab.
		for _, d := range []string{root, filepath.Join(root, "tessdata")} {
			if m, _ := filepath.Glob(filepath.Join(d, "*.traineddata")); len(m) > 0 {
				return d
			}
		}
	}
	return ""
}

// prepareTessdata führt alle vorhandenen Sprachordner im eigenen Ordner zusammen. Nötig, weil
// Tesseract neben den Sprachen auch seine Steuerdateien (configs/hocr, txt, pdf) braucht; der
// Ordner aus dem OCR PDF Studio enthält nur Sprachdateien. Vorhandenes wird nie überschrieben.
func prepareTessdata() string {
	prepMu.Lock()
	defer prepMu.Unlock()
	roots := []string{filepath.Join(localDir(), "OCR-PDF-Studio", "tessdata"), os.Getenv("TESSDATA_PREFIX")}
	if t := tesseract(); t != "" {
		roots = append(roots, filepath.Join(filepath.Dir(t), "tessdata"))
	}
	roots = append(roots, unixTessdata...)
	own := ownTessdata()
	for _, root := range roots {
		if root == "" || filepath.Clean(root) == own {
			continue
		}
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			continue
		}
		if err := copyMissing(root, own); err != nil {
			log.Print("Sprachordner: ", err)
		}
	}
	// Manche Installationen legen die Daten in einem Unterordner "tessdata" ab.
	_ = copyMissing(filepath.Join(own, "tessdata"), own)
	if m, _ := filepath.Glob(filepath.Join(escapeGlob(own), "*.traineddata")); len(m) == 0 {
		return ""
	}
	_ = os.MkdirAll(filepath.Join(own, "configs"), 0o755)
	for _, name := range []string{"hocr", "txt", "pdf"} {
		if p := filepath.Join(own, "configs", name); !exists(p) {
			_ = os.WriteFile(p, []byte("tessedit_create_"+name+" 1\n"), 0o644)
		}
	}
	return own
}

// ocrEnv setzt Tesseract in den PATH und zeigt auf den zusammengeführten Sprachordner.
func ocrEnv() []string {
	env := os.Environ()
	if t := tesseract(); t != "" {
		env = append(env, "PATH="+filepath.Dir(t)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	if dir := prepareTessdata(); dir != "" {
		env = append(env, "TESSDATA_PREFIX="+dir)
	}
	return append(env, "PYTHONUTF8=1")
}

func ocrLanguages() []string {
	t := tesseract()
	if t == "" {
		return []string{}
	}
	ctx, cancel := context.WithTimeout(rootCtx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, t, "--list-langs")
	cmd.Env = ocrEnv()
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return []string{}
	}
	res := []string{}
	for _, l := range strings.Split(string(out), "\n") {
		// Manche Windows-Installationen melden "tessdata\deu".
		l = strings.ReplaceAll(strings.TrimSpace(l), "\\", "/")
		l = l[strings.LastIndex(l, "/")+1:]
		if langRe.MatchString(l) && l != "osd" {
			res = append(res, l)
		}
	}
	sort.Strings(res)
	return res
}

var (
	langMu    sync.Mutex
	langCache []string
	langAt    time.Time
)

// cachedLanguages: die Statusanzeige fragt oft, Tesseract muss dafür nicht jedes Mal starten.
func cachedLanguages() []string {
	langMu.Lock()
	defer langMu.Unlock()
	if langCache == nil || time.Since(langAt) > 30*time.Second {
		langCache, langAt = ocrLanguages(), time.Now()
	}
	return langCache
}

func forgetLanguages() { langMu.Lock(); langCache = nil; langMu.Unlock() }

// copyMissing kopiert alle Dateien, die am Ziel noch fehlen. Halbe Kopien bekommen nie den echten Namen.
func copyMissing(from, to string) error {
	return filepath.Walk(from, func(p string, st os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dest := filepath.Join(to, rel)
		if st.IsDir() {
			return os.MkdirAll(dest, 0o755)
		}
		if exists(dest) {
			return nil
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(dest + ".neu")
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(dest + ".neu")
			return err
		}
		return os.Rename(dest+".neu", dest)
	})
}

func addLanguage(ctx context.Context, code string) error {
	tessMu.Lock()
	defer tessMu.Unlock()
	if !langRe.MatchString(code) {
		return errors.New("ungültiger Sprachcode")
	}
	dir := prepareTessdata()
	if dir == "" {
		return errors.New("kein vorhandener Tesseract-Sprachordner gefunden")
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", tessURL+code+".traineddata", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("Download fehlgeschlagen (HTTP %d)", resp.StatusCode)
	}
	part := filepath.Join(dir, code+".part")
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, resp.Body)
	f.Close()
	if err == nil && resp.ContentLength > 0 && n != resp.ContentLength {
		err = errors.New("Download unvollständig")
	}
	if err != nil {
		os.Remove(part)
		return err
	}
	return os.Rename(part, filepath.Join(dir, code+".traineddata"))
}

func handleAddLanguage(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	if err := addLanguage(ctx, r.URL.Query().Get("code")); err != nil {
		fail(w, "Sprache konnte nicht geladen werden: "+err.Error())
		return
	}
	forgetLanguages()
	writeJSON(w, 200, map[string]any{"languages": ocrLanguages()})
}

const mergeScript = `import sys,pikepdf
with pikepdf.Pdf.new() as merged:
    for p in sys.argv[2:]:
        with pikepdf.Pdf.open(p) as s:
            merged.add_pages_from(s) if hasattr(merged,"add_pages_from") else merged.pages.extend(s.pages)
    merged.save(sys.argv[1])
`

var ocrInputs = []string{".pdf", ".jpg", ".jpeg", ".png", ".tif", ".tiff"}

func handleOCR(w http.ResponseWriter, r *http.Request) {
	fields, files, dir, err := readUpload(w, r)
	if err != nil {
		fail(w, "Upload fehlgeschlagen: "+err.Error())
		return
	}
	bad := func(msg string) { os.RemoveAll(dir); fail(w, msg) }
	have := ocrLanguages()
	langs := fields["lang"]
	for _, l := range langs {
		if !slices.Contains(have, l) {
			bad("Sprache nicht installiert: " + l)
			return
		}
	}
	switch {
	case len(files) == 0:
		bad("Bitte Dateien auswählen.")
		return
	case ocrmypdf() == "" || tesseract() == "":
		bad("OCRmyPDF oder Tesseract fehlt (siehe Reiter „Werkzeuge“).")
		return
	case len(langs) == 0:
		bad("Bitte mindestens eine Sprache wählen.")
		return
	}
	ppi, _ := strconv.Atoi(first(fields, "ppi"))
	if !slices.Contains([]int{0, 96, 120, 144, 150, 200, 240, 300}, ppi) {
		ppi = 0
	}
	redo, merge, text := first(fields, "redo") == "1", first(fields, "merge") == "1", first(fields, "text") == "1"
	j := newJob()
	go func() {
		defer os.RemoveAll(dir)
		if !j.acquire(fileSem) {
			return
		}
		defer func() { <-fileSem }()
		ctx, cancel := context.WithTimeout(j.ctx, 12*time.Hour)
		defer cancel()
		outDir := outputDir("OCR")
		var pdfs []string
		failed := 0
		for i, f := range files {
			if ctx.Err() != nil {
				break
			}
			j.set("running", fmt.Sprintf("Texterkennung %d/%d: %s", i+1, len(files), f.name))
			ext := strings.ToLower(filepath.Ext(f.name))
			if !slices.Contains(ocrInputs, ext) {
				failed++
				j.addLog("FEHLER " + f.name + ": Nur PDF, JPG, PNG und TIFF.")
				continue
			}
			stem := strings.TrimSuffix(f.name, filepath.Ext(f.name))
			in, out := f.path, freePath(outDir, stem+" OCR", ".pdf")
			var err error
			if ppi > 0 && ext == ".pdf" {
				script, rendered := filepath.Join(dir, "rasterize.py"), filepath.Join(dir, fmt.Sprintf("r%d.pdf", i))
				if err = os.WriteFile(script, []byte(rasterizeScript), 0o600); err == nil {
					err = run(ctx, j, ocrEnv(), ocrPython(), script, in, rendered, strconv.Itoa(ppi))
				}
				in = rendered
			}
			sidecar := ""
			if err == nil {
				args := []string{"--output-type", "pdf", "--optimize", "0", "--jobs", "2", "-l", strings.Join(langs, "+")}
				switch {
				case ext != ".pdf":
					args = append(args, "--image-dpi", "300")
				case redo:
					args = append(args, "--redo-ocr")
				default:
					args = append(args, "--skip-text")
				}
				if text {
					sidecar = freePath(outDir, stem+" OCR", ".txt")
					args = append(args, "--sidecar", sidecar)
				}
				err = run(ctx, j, ocrEnv(), ocrmypdf(), append(args, in, out)...)
			}
			if err != nil || !exists(out) {
				failed++
				j.addLog(fmt.Sprintf("FEHLER %s: %v", f.name, err))
				continue
			}
			pdfs = append(pdfs, out)
			j.addFile(out)
			if exists(sidecar) {
				j.addFile(sidecar)
			}
		}
		if merge && len(pdfs) > 1 {
			j.say("Führe PDFs zusammen …")
			out := freePath(outDir, tr("Zusammengeführt")+" "+time.Now().Format("2006-01-02 15-04"), ".pdf")
			if err := run(ctx, j, ocrEnv(), ocrPython(), append([]string{"-I", "-c", mergeScript, out}, pdfs...)...); err != nil {
				failed++
				j.addLog("FEHLER Zusammenführen: " + err.Error())
			} else {
				j.addFile(out)
			}
		}
		j.finish(failed)
	}()
	started(w, j)
}
