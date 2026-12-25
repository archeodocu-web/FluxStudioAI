// Downloads für Modelle und Engines: fortsetzbar, abbrechbar, geprüft.
package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	downloadSem = make(chan struct{}, 1)
	engineSem   = make(chan struct{}, 1) // Engines warten nicht hinter großen Modellen
	stallAfter  = 90 * time.Second
	shaRe       = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

var errStalled = errors.New("Seit längerer Zeit kamen keine Daten mehr. „Laden“ setzt den Download fort.")

// download lädt url nach dest. Die Datei erscheint erst nach bestandener Prüfung unter ihrem Namen.
func download(parent context.Context, url, dest, wantSHA string, progress func(done, total int64)) error {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	stall := time.AfterFunc(stallAfter, func() { cancel(errStalled) })
	defer stall.Stop()
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	part := dest + ".part"
	var have int64
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
	}
	var linkedSize int64
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 10 {
			return errors.New("zu viele Weiterleitungen")
		}
		// Hugging Face nennt beim Weiterleiten Prüfsumme und Größe der Datei.
		if r := req.Response; r != nil {
			if e := strings.Trim(r.Header.Get("X-Linked-Etag"), `"`); shaRe.MatchString(e) && wantSHA == "" {
				wantSHA = e
			}
			if n, err := strconv.ParseInt(r.Header.Get("X-Linked-Size"), 10, 64); err == nil {
				linkedSize = n
			}
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "FluxGPT/"+version)
	if have > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
	}
	resp, err := client.Do(req)
	if err != nil {
		if context.Cause(ctx) == errStalled {
			return errStalled
		}
		return err
	}
	defer resp.Body.Close()
	var body io.Reader = resp.Body
	flags, total := os.O_CREATE|os.O_WRONLY, int64(0)
	switch resp.StatusCode {
	case 200:
		have, flags, total = 0, flags|os.O_TRUNC, resp.ContentLength
	case 206:
		flags, total = flags|os.O_APPEND, have+resp.ContentLength
	case 416:
		// Die Teildatei kann schon vollständig sein (Abbruch während der Prüfung).
		size := linkedSize
		if _, n, ok := strings.Cut(resp.Header.Get("Content-Range"), "*/"); ok && size == 0 {
			size, _ = strconv.ParseInt(n, 10, 64)
		}
		if size <= 0 || size != have {
			os.Remove(part)
			return errors.New("Teil-Download war unbrauchbar und wurde gelöscht. Bitte erneut laden.")
		}
		flags, total, body = flags|os.O_APPEND, have, strings.NewReader("")
	case 401, 403:
		return fmt.Errorf("Zugriff verweigert (HTTP %d): %s", resp.StatusCode, url)
	case 404:
		return fmt.Errorf("Datei gibt es beim Anbieter nicht (HTTP 404): %s", url)
	default:
		return fmt.Errorf("HTTP %d bei %s", resp.StatusCode, url)
	}
	if linkedSize > 0 {
		total = linkedSize
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	buf, last := make([]byte, 1<<20), time.Time{}
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			stall.Reset(stallAfter)
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return fmt.Errorf("Schreiben fehlgeschlagen (Platte voll?): %w", werr)
			}
			have += int64(n)
			if time.Since(last) > 500*time.Millisecond {
				last = time.Now()
				progress(have, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			if context.Cause(ctx) == errStalled {
				return errStalled
			}
			return fmt.Errorf("Verbindung abgebrochen, „Laden“ setzt fort: %w", rerr)
		}
	}
	stall.Stop()
	if err := f.Close(); err != nil {
		return err
	}
	if total > 0 && have != total {
		return fmt.Errorf("Download unvollständig (%d von %d Byte). „Laden“ setzt fort.", have, total)
	}
	if wantSHA != "" {
		progress(have, -1) // Prüfung
		sum, err := fileSHA(parent, part)
		if err != nil {
			return err
		}
		if !strings.EqualFold(sum, wantSHA) {
			os.Remove(part)
			return errors.New("Prüfsumme stimmt nicht. Die Datei wurde gelöscht, bitte erneut laden.")
		}
	}
	return os.Rename(part, dest)
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func fileSHA(ctx context.Context, p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, ctxReader{ctx, f})
	return hex.EncodeToString(h.Sum(nil)), err
}

func gbText(n int64) string { return fmt.Sprintf("%.2f GB", float64(n)/1e9) }

func report(j *Job, what string) func(int64, int64) {
	return func(done, total int64) {
		switch {
		case total < 0:
			j.say("Prüfe " + what + " …")
		case total > 0:
			j.progress(int(done*100/total), fmt.Sprintf("%s: %s von %s", what, gbText(done), gbText(total)))
		default:
			j.say(what + ": " + gbText(done))
		}
	}
}

// startDownload verhindert, dass dasselbe Paket zweimal geladen wird.
func startDownload(ref string, sem chan struct{}, work func(j *Job) error) *Job {
	j, isNew := jobFor("download", ref)
	if !isNew {
		return j
	}
	go func() {
		select {
		case sem <- struct{}{}:
		case <-j.ctx.Done():
			j.set("error", "Abgebrochen.")
			return
		}
		defer func() { <-sem }()
		err := work(j)
		switch {
		case j.ctx.Err() != nil:
			j.set("error", "Abgebrochen. „Laden“ setzt später fort.")
		case err != nil:
			j.set("error", err.Error())
		default:
			j.progress(100, "")
			j.set("done", "Fertig geladen.")
		}
	}()
	return j
}

func handleDownloadModel(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	for _, p := range catalog {
		if p.ID != id {
			continue
		}
		started(w, startDownload(id, downloadSem, func(j *Job) error {
			for i, f := range p.Files {
				if fileOK(f) {
					continue
				}
				what := fmt.Sprintf("Datei %d/%d %s", i+1, len(p.Files), filepath.Base(f.Path))
				j.say(what)
				if err := download(j.ctx, f.URL, modelPath(f.Path), "", report(j, what)); err != nil {
					return err
				}
				if !fileOK(f) {
					return errors.New("Geladene Datei ist kleiner als erwartet: " + filepath.Base(f.Path))
				}
			}
			return nil
		}))
		return
	}
	fail(w, "Unbekanntes Modell.")
}

// ---------- Engines ----------

var engines = map[string]struct{ Repo, Exe, Name string }{
	"llama": {"ggml-org/llama.cpp", "llama-server.exe", "llama.cpp (Sprachmodell)"},
	"sd":    {"leejet/stable-diffusion.cpp", "sd-cli.exe", "stable-diffusion.cpp (Bild und Video)"},
}

var githubAPI = "https://api.github.com/repos/"

// latestVulkan sucht das neueste Release, das ein Windows-Vulkan-Paket enthält.
func latestVulkan(ctx context.Context, repo string) (url, sha, tag string, err error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", githubAPI+repo+"/releases?per_page=30", nil)
	req.Header.Set("User-Agent", "FluxGPT/"+version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", "", fmt.Errorf("GitHub antwortet mit HTTP %d (später erneut versuchen)", resp.StatusCode)
	}
	var list []struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name, Digest string
			URL          string `json:"browser_download_url"`
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return "", "", "", err
	}
	for _, rel := range list {
		for _, a := range rel.Assets {
			if strings.HasSuffix(strings.ToLower(a.Name), "win-vulkan-x64.zip") {
				return a.URL, strings.TrimPrefix(a.Digest, "sha256:"), rel.Tag, nil
			}
		}
	}
	return "", "", "", errors.New("kein Windows-Vulkan-Paket in den letzten Releases gefunden")
}

func unzip(src, dest string) error {
	z, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		// IsLocal weist Pfade ab, die aus dem Zielordner ausbrechen.
		name := filepath.FromSlash(f.Name)
		if f.FileInfo().IsDir() {
			continue
		}
		if !filepath.IsLocal(name) {
			return errors.New("Archiv enthält unzulässigen Pfad: " + f.Name)
		}
		p := filepath.Join(dest, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(p)
		if err == nil {
			_, err = io.Copy(out, in)
			if cerr := out.Close(); err == nil {
				err = cerr
			}
		}
		in.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func handleDownloadEngine(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	e, ok := engines[id]
	if !ok {
		fail(w, "Unbekannte Engine.")
		return
	}
	started(w, startDownload("engine-"+id, engineSem, func(j *Job) error {
		j.say("Suche neuestes Vulkan-Paket …")
		url, sha, tag, err := latestVulkan(j.ctx, e.Repo)
		if err != nil {
			return err
		}
		root := filepath.Join(dataDir(), "engines")
		zipPath := filepath.Join(root, id+"-"+safeName(tag)+".zip")
		if err := download(j.ctx, url, zipPath, strings.ToLower(sha), report(j, e.Name+" "+tag)); err != nil {
			return err
		}
		defer os.Remove(zipPath)
		tmp := filepath.Join(root, id+".neu")
		os.RemoveAll(tmp)
		defer os.RemoveAll(tmp)
		j.say("Entpacke …")
		if err := unzip(zipPath, tmp); err != nil {
			return err
		}
		if findIn(tmp, e.Exe) == "" {
			return errors.New("Das Paket enthält keine " + e.Exe)
		}
		if id == "llama" {
			stopChat()
		}
		target := filepath.Join(root, id)
		if err := os.RemoveAll(target); err != nil {
			return errors.New("Alte Engine läuft noch. Bitte „Alles stoppen“ und erneut laden.")
		}
		return os.Rename(tmp, target)
	}))
}

// enginePath: zuerst die selbst geladene Engine, sonst die aus Flux Studio V6.4.
func enginePath(id string) string {
	e := engines[id]
	dirs := []string{filepath.Join(dataDir(), "engines", id)}
	if id == "llama" {
		dirs = append(dirs, filepath.Join(studioDir(), "chat-engine"))
	} else {
		dirs = append(dirs, filepath.Join(studioDir(), "image-engine"), filepath.Join(studioDir(), "video-engine"))
	}
	for _, d := range dirs {
		if p := findIn(d, e.Exe); p != "" {
			return p
		}
	}
	return ""
}
