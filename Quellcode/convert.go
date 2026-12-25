package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	imageIn  = []string{"jpg", "jpeg", "jfif", "png", "webp", "bmp", "tif", "tiff", "gif", "avif", "heic", "heif", "ico"}
	videoIn  = []string{"mp4", "mkv", "mov", "webm", "avi", "m4v", "wmv", "mpg", "mpeg", "flv", "ts", "3gp"}
	audioIn  = []string{"mp3", "wav", "flac", "m4a", "opus", "ogg", "aac", "wma", "aif", "aiff"}
	imageOut = []string{"jpg", "png", "webp", "bmp", "tiff", "gif", "avif", "heic", "ico"}
	videoOut = []string{"mp4", "mkv", "mov", "webm", "gif"}
	audioOut = []string{"mp3", "wav", "flac", "m4a", "opus", "ogg"}
)

// targets liefert die sinnvollen Zielformate für eine Eingabe-Endung.
func targets(ext string) []string {
	switch {
	case slices.Contains(imageIn, ext):
		return imageOut
	case slices.Contains(videoIn, ext):
		return append(slices.Clone(videoOut), audioOut...)
	case slices.Contains(audioIn, ext):
		return audioOut
	}
	switch ext {
	case "docx", "doc", "odt", "rtf", "txt", "html", "htm":
		return []string{"pdf", "docx", "odt", "rtf", "txt", "html"}
	case "xlsx", "xls", "ods", "csv":
		return []string{"pdf", "xlsx", "ods", "csv"}
	case "pptx", "ppt", "odp":
		return []string{"pdf", "pptx", "odp"}
	case "pdf":
		return []string{"docx", "png", "jpg"}
	case "md":
		return []string{"html", "docx", "odt", "rtf", "txt"}
	}
	return nil
}

func handleConvert(w http.ResponseWriter, r *http.Request) {
	fields, files, dir, err := readUpload(w, r)
	if err != nil {
		fail(w, "Upload fehlgeschlagen: "+err.Error())
		return
	}
	target := strings.ToLower(first(fields, "target"))
	if len(files) == 0 || target == "" {
		os.RemoveAll(dir)
		fail(w, "Bitte Dateien und Zielformat wählen.")
		return
	}
	j := newJob()
	go func() {
		defer os.RemoveAll(dir)
		if !j.acquire(fileSem) {
			return
		}
		defer func() { <-fileSem }()
		failed := 0
		for i, f := range files {
			if j.ctx.Err() != nil {
				break
			}
			j.set("running", "Wandle um ("+itoa(i+1)+"/"+itoa(len(files))+"): "+f.name)
			ctx, cancel := context.WithTimeout(j.ctx, 3*time.Hour)
			out, err := convert(ctx, j, f, target, outputDir("Umgewandelt"), dir)
			cancel()
			if err != nil {
				failed++
				j.addLog("FEHLER " + f.name + ": " + err.Error())
				continue
			}
			for _, p := range out {
				j.addFile(p)
			}
		}
		j.finish(failed)
	}()
	started(w, j)
}

func itoa(n int) string { return strconv.Itoa(n) }

func need(path, name string) error {
	if path == "" {
		return errors.New(name + " wurde nicht gefunden (siehe Reiter „Werkzeuge“).")
	}
	return nil
}

func convert(ctx context.Context, j *Job, f upload, target, outDir, work string) ([]string, error) {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(f.name)), ".")
	if !slices.Contains(targets(ext), target) {
		return nil, errors.New("." + ext + " lässt sich nicht in ." + target + " umwandeln.")
	}
	stem := strings.TrimSuffix(f.name, filepath.Ext(f.name))
	out := freePath(outDir, stem, "."+target)
	var err error
	switch {
	case ext == "pdf" && (target == "png" || target == "jpg"):
		return pdfToImages(ctx, j, f.path, stem, target, outDir)
	case ext == "md":
		if err = need(pandoc(), "Pandoc"); err == nil {
			// --sandbox: das Dokument darf keine anderen Dateien oder Adressen nachladen.
			to := map[string]string{"txt": "plain"}[target]
			if to == "" {
				to = target
			}
			err = run(ctx, j, nil, pandoc(), "--sandbox", "--standalone", "-f", "markdown", "-t", to, "-o", out, f.path)
		}
	case slices.Contains(imageIn, ext):
		err = convertImage(ctx, j, f.path, ext, target, out)
	case slices.Contains(videoIn, ext) || slices.Contains(audioIn, ext):
		err = convertMedia(ctx, j, f.path, target, out)
	default:
		err = convertOffice(ctx, j, f.path, ext, target, out, work)
	}
	if err == nil {
		if st, serr := os.Stat(out); serr != nil || st.Size() == 0 {
			err = errors.New("Das Werkzeug hat keine Ausgabedatei erzeugt.")
		}
	}
	if err != nil {
		os.Remove(out)
		return nil, err
	}
	return []string{out}, nil
}

func convertImage(ctx context.Context, j *Job, in, ext, target, out string) error {
	// HEIC und ICO braucht ImageMagick; alles andere geht auch mit FFmpeg.
	special := func(s string) bool { return s == "heic" || s == "heif" || s == "ico" }
	if special(ext) || special(target) || ffmpeg() == "" {
		if err := need(magick(), "ImageMagick"); err != nil {
			return err
		}
		coder := map[string]string{"jfif": "jpg", "tif": "tiff"}[ext]
		if coder == "" {
			coder = ext
		}
		args := []string{coder + ":" + in + "[0]", "-auto-orient"}
		if target == "ico" {
			args = append(args, "-resize", "256x256")
		}
		if target == "jpg" || target == "bmp" {
			args = append(args, "-background", "white", "-flatten")
		}
		if target == "jpg" {
			args = append(args, "-quality", "92")
		}
		return run(ctx, j, nil, magick(), append(args, target+":"+out)...)
	}
	args := []string{"-hide_banner", "-nostdin", "-protocol_whitelist", "file", "-i", in, "-frames:v", "1"}
	// JPG und BMP kennen keine Transparenz: durchsichtige Stellen weiß hinterlegen.
	if (target == "jpg" || target == "bmp") && ext != "jpg" && ext != "jpeg" && ext != "jfif" {
		args = append(args, "-filter_complex", "[0:v]format=rgba,split[a][b];[a]drawbox=c=white:t=fill:replace=1[w];[w][b]overlay=format=auto,format=rgb24")
	}
	switch target {
	case "jpg":
		args = append(args, "-q:v", "2")
	case "avif":
		args = append(args, "-c:v", "libaom-av1", "-still-picture", "1", "-crf", "24", "-cpu-used", "6")
	}
	return run(ctx, j, nil, ffmpeg(), append(args, out)...)
}

func convertMedia(ctx context.Context, j *Job, in, target, out string) error {
	if err := need(ffmpeg(), "FFmpeg"); err != nil {
		return err
	}
	args := []string{"-hide_banner", "-nostdin", "-protocol_whitelist", "file", "-i", in}
	if slices.Contains(audioOut, target) {
		args = append(args, "-map", "0:a:0") // nur die Tonspur
	}
	codec := map[string][]string{
		"mp4":  {"-c:v", "libx264", "-crf", "20", "-pix_fmt", "yuv420p", "-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2", "-c:a", "aac", "-b:a", "192k"},
		"mkv":  {"-c:v", "libx264", "-crf", "20", "-c:a", "aac", "-b:a", "192k"},
		"mov":  {"-c:v", "libx264", "-crf", "20", "-pix_fmt", "yuv420p", "-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2", "-c:a", "aac"},
		"webm": {"-c:v", "libvpx-vp9", "-crf", "32", "-b:v", "0", "-c:a", "libopus"},
		"gif":  {"-vf", "fps=12,scale='min(720,iw)':-1:flags=lanczos", "-an"},
		"mp3":  {"-vn", "-c:a", "libmp3lame", "-q:a", "2"},
		"wav":  {"-vn", "-c:a", "pcm_s16le"},
		"flac": {"-vn", "-c:a", "flac"},
		"m4a":  {"-vn", "-c:a", "aac", "-b:a", "192k"},
		"opus": {"-vn", "-c:a", "libopus", "-b:a", "128k"},
		"ogg":  {"-vn", "-c:a", "libvorbis", "-q:a", "5"},
	}[target]
	err := run(ctx, j, nil, ffmpeg(), append(append(args, codec...), out)...)
	if err != nil && slices.Contains(audioOut, target) && ctx.Err() == nil && !hasAudio(ctx, in) {
		return errors.New("Die Datei hat keine Tonspur, daraus lässt sich kein Audio erzeugen.")
	}
	return err
}

// hasAudio liest die Kopfzeilen, die FFmpeg ohne Ausgabedatei nennt.
func hasAudio(ctx context.Context, in string) bool {
	cmd := exec.CommandContext(ctx, ffmpeg(), "-hide_banner", "-nostdin", "-protocol_whitelist", "file", "-i", in)
	hideWindow(cmd)
	out, _ := cmd.CombinedOutput()
	return strings.Contains(string(out), "Audio:")
}

func convertOffice(ctx context.Context, j *Job, in, ext, target, out, work string) error {
	if err := need(soffice(), "LibreOffice"); err != nil {
		return err
	}
	// Eigenes Profil, damit ein offenes LibreOffice die Umwandlung nicht blockiert.
	profile := filepath.ToSlash(filepath.Join(work, "lo-profile"))
	if !strings.HasPrefix(profile, "/") {
		profile = "/" + profile
	}
	tmp, err := os.MkdirTemp(work, "lo-")
	if err != nil {
		return err
	}
	args := []string{"-env:UserInstallation=" + (&url.URL{Scheme: "file", Path: profile}).String(), "--headless", "--norestore"}
	switch ext {
	case "pdf":
		args = append(args, "--infilter=writer_pdf_import")
	case "html", "htm":
		// Sonst öffnet LibreOffice als Webseite und kann nicht nach DOCX oder RTF speichern.
		args = append(args, "--infilter=HTML (StarWriter)")
	case "csv", "txt":
		data, err := os.ReadFile(in)
		if err != nil {
			return err
		}
		if opt := textImport(ext, data); opt != "" {
			args = append(args, "--infilter="+opt)
		}
	}
	filter := target
	switch {
	case ext == "pdf" && target == "docx":
		filter = "docx:MS Word 2007 XML"
	case target == "txt":
		filter = "txt:Text (encoded):UTF8"
	}
	if err := run(ctx, j, nil, soffice(), append(args, "--convert-to", filter, "--outdir", tmp, in)...); err != nil {
		return err
	}
	res := filepath.Join(tmp, strings.TrimSuffix(filepath.Base(in), filepath.Ext(in))+"."+target)
	return moveFile(res, out)
}

// textImport sagt LibreOffice, wie CSV- und Textdateien zu lesen sind. Ohne Angabe wird
// am Komma getrennt und unter Windows gern der falsche Zeichensatz genommen.
func textImport(ext string, data []byte) string {
	isUTF8 := utf8.Valid(data)
	if ext == "txt" {
		if isUTF8 {
			return "Text (encoded):UTF8"
		}
		return ""
	}
	head, _, _ := bytes.Cut(data, []byte("\n"))
	sep, lang := ',', "1033"
	if n := bytes.Count(head, []byte(";")); n > 0 && n >= bytes.Count(head, []byte(",")) {
		sep, lang = ';', "1031" // deutsche Schreibweise: Komma ist das Dezimalzeichen
	} else if bytes.Count(head, []byte("\t")) > bytes.Count(head, []byte(",")) {
		sep = '\t'
	}
	charset := "76" // UTF-8
	if !isUTF8 {
		charset = "1" // Windows-1252, so speichert Excel
	}
	return fmt.Sprintf("CSV:%d,34,%s,1,,%s", sep, charset, lang)
}

func moveFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return errors.New("Das Werkzeug hat keine Ausgabedatei erzeugt.")
	}
	return os.WriteFile(to, b, 0o644)
}

const pdfImageScript = `import sys,os
import pypdfium2 as pdfium
src,folder,stem,ext=sys.argv[1:]
doc=pdfium.PdfDocument(src)
for i in range(len(doc)):
    n=1
    base=f"{stem} Seite {i+1:03d}"
    out=os.path.join(folder,base+"."+ext)
    while os.path.exists(out):
        n+=1
        out=os.path.join(folder,f"{base} {n}.{ext}")
    doc[i].render(scale=200/72).to_pil().convert("RGB").save(out)
    print("FILE\t"+out,flush=True)
`

func pdfToImages(ctx context.Context, j *Job, in, stem, target, outDir string) ([]string, error) {
	py := ocrPython()
	if err := need(py, "Die Python-Umgebung von OCRmyPDF"); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(outDir, stem+" Seiten ")
	if err != nil {
		return nil, err
	}
	if err := run(ctx, j, append(os.Environ(), "PYTHONUTF8=1"), py, "-I", "-c", pdfImageScript, in, tmp, stem, target); err != nil {
		return nil, err
	}
	out, _ := filepath.Glob(filepath.Join(escapeGlob(tmp), "*."+target))
	if len(out) == 0 {
		return nil, errors.New("Keine Seiten erzeugt.")
	}
	return out, nil
}

func escapeGlob(s string) string {
	if os.PathSeparator == '\\' {
		return strings.ReplaceAll(s, "[", "[[]")
	}
	return strings.NewReplacer("[", `\[`, "*", `\*`, "?", `\?`).Replace(s)
}
