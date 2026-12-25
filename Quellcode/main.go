// Flux GPT – eine EXE, mehrere Studios. Oberfläche läuft lokal im Browser.
package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const version = "0.3.4"

//go:embed web/index.html
var webFiles embed.FS

var (
	token, hostPort  string
	lastPing         atomic.Int64
	quit             = make(chan struct{})
	quitOnce         sync.Once
	rootCtx, stopAll = context.WithCancel(context.Background())
)

// ---------- Aufträge ----------

type Job struct {
	ID      string   `json:"id"`
	Status  string   `json:"status"` // queued, running, done, partial, error
	Message string   `json:"message"`
	Log     string   `json:"log"`
	Files   []string `json:"files"`
	seq     int
	Kind    string `json:"kind"`
	Ref     string `json:"ref"`
	Percent int    `json:"percent"`
	paths   []string
	ctx     context.Context
	cancel  context.CancelFunc
}

var (
	jobsMu sync.Mutex
	jobs   = map[string]*Job{}
	// Je ein Auftrag gleichzeitig: GPU (Chat, Bild, Video) und Dateiarbeit.
	gpuSem  = make(chan struct{}, 1)
	fileSem = make(chan struct{}, 1)
)

func newJob() *Job {
	jobsMu.Lock()
	defer jobsMu.Unlock()
	return addJob("", "")
}

var jobSeq int

// addJob erwartet gehaltenes jobsMu.
func addJob(kind, ref string) *Job {
	jobSeq++
	j := &Job{seq: jobSeq, ID: randomHex(8), Status: "queued", Message: "Wartet …", Files: []string{}, Kind: kind, Ref: ref}
	j.ctx, j.cancel = context.WithCancel(rootCtx)
	jobs[j.ID] = j
	return j
}

func active(j *Job) bool { return j.Status == "queued" || j.Status == "running" }

// jobFor liefert den laufenden Auftrag zu ref oder legt einen neuen an.
func jobFor(kind, ref string) (*Job, bool) {
	jobsMu.Lock()
	defer jobsMu.Unlock()
	for _, j := range jobs {
		if j.Kind == kind && j.Ref == ref && active(j) && j.ctx.Err() == nil {
			return j, false
		}
	}
	return addJob(kind, ref), true
}

func (j *Job) progress(percent int, msg string) {
	jobsMu.Lock()
	j.Status, j.Percent = "running", percent
	if msg != "" {
		j.Message = msg
	}
	jobsMu.Unlock()
}

func stopJobs() {
	jobsMu.Lock()
	for _, j := range jobs {
		j.cancel()
	}
	jobsMu.Unlock()
}

// acquire wartet auf einen freien Platz, außer der Auftrag wird vorher abgebrochen.
func (j *Job) acquire(sem chan struct{}) bool {
	select {
	case sem <- struct{}{}:
		if j.ctx.Err() == nil {
			return true
		}
		<-sem
	case <-j.ctx.Done():
	}
	j.set("error", "Abgebrochen.")
	return false
}

func (j *Job) set(status, msg string) {
	jobsMu.Lock()
	j.Status, j.Message = status, msg
	jobsMu.Unlock()
}
func (j *Job) say(msg string) { j.set("running", msg) }
func (j *Job) addLog(s string) {
	jobsMu.Lock()
	j.Log += s + "\n"
	if len(j.Log) > 20000 {
		j.Log = j.Log[len(j.Log)-20000:]
	}
	jobsMu.Unlock()
}
func (j *Job) addFile(p string) {
	jobsMu.Lock()
	j.paths = append(j.paths, p)
	j.Files = append(j.Files, filepath.Base(p))
	jobsMu.Unlock()
}
func (j *Job) finish(failed int) {
	jobsMu.Lock()
	defer jobsMu.Unlock()
	switch {
	case j.ctx != nil && j.ctx.Err() != nil:
		j.Status, j.Message = "error", "Abgebrochen."
	case failed == 0 && len(j.paths) > 0:
		j.Status, j.Message = "done", "Fertig."
	case len(j.paths) > 0:
		j.Status, j.Message = "partial", fmt.Sprintf("Fertig, aber %d Datei(en) fehlgeschlagen. Details unten.", failed)
	default:
		j.Status, j.Message = "error", "Fehlgeschlagen. Details unten."
	}
}

// ---------- Hilfen ----------

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		log.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func homeDir() string { h, _ := os.UserHomeDir(); return h }
func localDir() string {
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		return v
	}
	return filepath.Join(homeDir(), ".local", "share")
}
func dataDir() string { return filepath.Join(localDir(), "FluxGPT") }
func outputDir(sub string) string {
	d := filepath.Join(homeDir(), "Documents", "FluxGPT", sub)
	_ = os.MkdirAll(d, 0o755)
	return d
}
func exists(p string) bool { st, err := os.Stat(p); return p != "" && err == nil && !st.IsDir() }

func safeName(s string) string {
	s = filepath.Base(strings.ReplaceAll(s, "\\", "/"))
	s = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, s)
	s = strings.Trim(s, " .")
	if r := []rune(s); len(r) > 120 {
		ext := []rune(filepath.Ext(s))
		if len(ext) > 12 {
			ext = nil
		}
		s = string(r[:120-len(ext)]) + string(ext)
	}
	if s == "" {
		s = "Datei"
	}
	return s
}

// freePath überschreibt nie eine vorhandene Datei.
func freePath(dir, stem, ext string) string {
	p := filepath.Join(dir, stem+ext)
	for i := 2; ; i++ {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
		p = filepath.Join(dir, stem+" "+strconv.Itoa(i)+ext)
	}
}

// run führt ein Werkzeug aus und schreibt dessen Ausgabe ins Auftragsprotokoll.
func run(ctx context.Context, j *Job, env []string, exe string, args ...string) error {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = env
	cmd.WaitDelay = 5 * time.Second
	hideWindow(cmd)
	cmd.Cancel = killTree(cmd)
	w := &lineWriter{job: j}
	cmd.Stdout, cmd.Stderr = w, w
	err := cmd.Run()
	w.flush()
	return err
}

type lineWriter struct {
	job *Job
	buf []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	for _, c := range p {
		if c == '\n' || c == '\r' {
			w.flush()
		} else if len(w.buf) < 4000 {
			w.buf = append(w.buf, c)
		}
	}
	return len(p), nil
}
func (w *lineWriter) flush() {
	s := strings.TrimSpace(string(w.buf))
	w.buf = w.buf[:0]
	if s == "" {
		return
	}
	w.job.addLog(s)
	if strings.Contains(s, "%") {
		w.job.say(s)
	}
}

// ---------- Upload ----------

type upload struct{ name, path string }

// readUpload speichert hochgeladene Dateien in einem eigenen Arbeitsordner.
func readUpload(w http.ResponseWriter, r *http.Request) (map[string][]string, []upload, string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 30<<30)
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, nil, "", err
	}
	dir, err := os.MkdirTemp("", "fluxgpt-")
	if err != nil {
		return nil, nil, "", err
	}
	fields := map[string][]string{}
	var files []upload
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			return fields, files, dir, nil
		}
		if err == nil && part.FileName() == "" {
			var v []byte
			v, err = io.ReadAll(io.LimitReader(part, 64<<10))
			fields[part.FormName()] = append(fields[part.FormName()], string(v))
		} else if err == nil {
			name := safeName(part.FileName())
			// Interner Name ohne Sonderzeichen: nichts davon wird als Option oder Muster gedeutet.
			path := filepath.Join(dir, fmt.Sprintf("in-%04d%s", len(files)+1, strings.ToLower(filepath.Ext(name))))
			var f *os.File
			if f, err = os.Create(path); err == nil {
				_, err = io.Copy(f, part)
				if cerr := f.Close(); err == nil {
					err = cerr
				}
				files = append(files, upload{name, path})
			}
		}
		if err != nil {
			os.RemoveAll(dir)
			return nil, nil, "", err
		}
	}
}

func first(m map[string][]string, k string) string {
	if len(m[k]) > 0 {
		return m[k][0]
	}
	return ""
}

// ---------- HTTP ----------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, msg string) { writeJSON(w, 400, map[string]string{"error": tr(msg)}) }
func started(w http.ResponseWriter, j *Job)  { writeJSON(w, 202, map[string]string{"id": j.ID}) }

func authorized(r *http.Request) bool {
	if r.Host != hostPort {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+hostPort {
		return false
	}
	t := r.Header.Get("X-Session-Token")
	if t == "" && r.Method == http.MethodGet {
		t = r.URL.Query().Get("token")
	}
	return t == token
}

func handler() http.Handler {
	mux := http.NewServeMux()
	api := func(pattern string, f http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !authorized(r) {
				http.Error(w, "forbidden", 403)
				return
			}
			f(w, r)
		})
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r) {
			http.Error(w, tr("Bitte Flux GPT über die EXE starten."), 403)
			return
		}
		b, _ := webFiles.ReadFile("web/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
	})
	api("GET /api/status", handleStatus)
	api("/api/models", handleModels)
	api("POST /api/pick", handlePick)
	api("POST /api/convert", handleConvert)
	api("POST /api/ocr", handleOCR)
	api("POST /api/ocr/language", handleAddLanguage)
	api("POST /api/chat", handleChat)
	api("POST /api/image", handleImage)
	api("POST /api/video", handleVideo)
	api("POST /api/choice", handleChoice)
	api("POST /api/download/model", handleDownloadModel)
	api("POST /api/download/engine", handleDownloadEngine)
	api("GET /api/gpu", handleGPU)
	api("POST /api/prefs", handlePrefs)
	api("POST /api/install", handleInstall)
	api("POST /api/open", handleOpenPage)
	api("POST /api/job/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		jobsMu.Lock()
		if j := jobs[r.PathValue("id")]; j != nil {
			j.cancel()
		}
		jobsMu.Unlock()
		writeJSON(w, 200, map[string]string{})
	})
	api("POST /api/stop", func(w http.ResponseWriter, r *http.Request) {
		stopJobs()
		stopChat()
		writeJSON(w, 200, map[string]string{})
	})
	api("GET /api/alive", handleAlive)
	api("GET /api/job/{id}", func(w http.ResponseWriter, r *http.Request) {
		jobsMu.Lock()
		defer jobsMu.Unlock()
		if j := jobs[r.PathValue("id")]; j != nil {
			writeJSON(w, 200, localized(*j))
			return
		}
		http.NotFound(w, r)
	})
	api("GET /api/file/{id}/{n}", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.PathValue("n"))
		path := ""
		jobsMu.Lock()
		if j := jobs[r.PathValue("id")]; j != nil && err == nil && n >= 0 && n < len(j.paths) {
			path = j.paths[n]
		}
		jobsMu.Unlock()
		if path == "" {
			http.NotFound(w, r)
			return
		}
		disp := "attachment"
		ext := strings.ToLower(filepath.Ext(path))
		if r.URL.Query().Get("view") == "1" {
			switch ext {
			case ".png", ".jpg", ".jpeg", ".webp", ".mp4":
				disp = "inline"
			}
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": filepath.Base(path)}))
		http.ServeFile(w, r, path)
	})
	api("POST /api/quit", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"status": "stopping"})
		requestQuit()
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

func requestQuit() { quitOnce.Do(func() { close(quit) }) }

// Jedes offene Fenster hält eine Verbindung. Ist das letzte zu, endet die App.
var (
	windows    atomic.Int32
	windowGen  atomic.Int64
	closeDelay = 6 * time.Second // überbrückt das Neuladen der Seite
)

func handleAlive(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		return
	}
	windows.Add(1)
	windowGen.Add(1)
	defer func() {
		if windows.Add(-1) == 0 {
			gen := windowGen.Load()
			time.AfterFunc(closeDelay, func() {
				if windows.Load() == 0 && windowGen.Load() == gen && rootCtx.Err() == nil {
					requestQuit()
				}
			})
		}
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, "data: ok\n\n")
	fl.Flush()
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-rootCtx.Done():
			return
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

func handleStatus(w http.ResponseWriter, r *http.Request) {
	models := []map[string]any{}
	for _, p := range allPackages() {
		var size int64
		for _, f := range p.Files {
			size += f.MinSize
		}
		miss := p.missing()
		models = append(models, map[string]any{"id": p.ID, "kind": p.Kind, "name": p.Name, "note": tr(p.Note), "own": p.Own,
			"ready": len(miss) == 0, "missing": miss, "size": size})
	}
	chosen := map[string]Choice{}
	for _, studio := range []string{"image", "video"} {
		c, m := choice(studio)
		var ch Choice
		if c != nil {
			ch.Chat = c.ID
		}
		if m != nil {
			ch.Model = m.ID
		}
		chosen[studio] = ch
	}
	eng := []map[string]any{}
	for _, id := range []string{"llama", "sd"} {
		p := enginePath(id)
		eng = append(eng, map[string]any{"id": id, "name": engines[id].Name, "found": p != "", "path": p,
			"old": p != "" && strings.HasPrefix(p, studioDir()+string(os.PathSeparator))})
	}
	running := latestDownloads()
	for i := range running {
		running[i] = localized(running[i])
	}
	prefs := loadPrefs()
	writeJSON(w, 200, map[string]any{
		"version": version, "lang": prefs.Lang, "theme": prefs.Theme, "panels": map[string]string{"image": prefs.PanelImage, "video": prefs.PanelVideo}, "tools": toolStatus(), "languages": cachedLanguages(), "models": models,
		"choice": chosen, "engines": eng, "downloads": running, "modelDir": modelDir(), "output": outputDir(""),
	})
}

// latestDownloads liefert je Paket nur den neuesten Auftrag, damit keine alte Fehlermeldung
// den laufenden Download verdeckt.
func latestDownloads() []Job {
	jobsMu.Lock()
	defer jobsMu.Unlock()
	newest := map[string]*Job{}
	for _, j := range jobs {
		if j.Kind == "download" && (newest[j.Ref] == nil || j.seq > newest[j.Ref].seq) {
			newest[j.Ref] = j
		}
	}
	res := []Job{}
	for _, j := range newest {
		res = append(res, *j)
	}
	return res
}

func instanceFile() string { return filepath.Join(dataDir(), "instanz.txt") }

// alreadyRunning prüft, ob schon eine Instanz läuft, und liefert deren Adresse.
func alreadyRunning() string {
	b, err := os.ReadFile(instanceFile())
	if err != nil {
		return ""
	}
	url := strings.TrimSpace(string(b))
	host, tok, ok := strings.Cut(strings.TrimPrefix(url, "http://"), "/?token=")
	if !ok || !strings.HasPrefix(host, "127.0.0.1:") {
		return ""
	}
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + host + "/?token=" + tok)
	if err != nil {
		return ""
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	return url
}

func main() {
	_ = os.MkdirAll(dataDir(), 0o755)
	if f, err := os.OpenFile(filepath.Join(dataDir(), "fluxgpt.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		defer f.Close()
		log.SetOutput(f)
	}
	quiet := os.Getenv("FLUXGPT_NO_BROWSER") == "1"
	if url := alreadyRunning(); url != "" {
		if quiet {
			fmt.Println("läuft bereits: " + url)
		} else {
			_ = openWindow(url)
		}
		return
	}
	bindChildren()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	token, hostPort = randomHex(24), ln.Addr().String()
	srv := &http.Server{Handler: handler(), ReadHeaderTimeout: 15 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Print(err)
		}
	}()
	url := "http://" + hostPort + "/?token=" + token
	_ = os.WriteFile(instanceFile(), []byte(url), 0o600)
	defer os.Remove(instanceFile())
	if quiet {
		fmt.Println(url)
	} else if err := openWindow(url); err != nil {
		log.Print(err)
	}
	// Wird nie ein Fenster geöffnet, nicht unsichtbar weiterlaufen.
	time.AfterFunc(2*time.Minute, func() {
		if windowGen.Load() == 0 {
			requestQuit()
		}
	})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	select {
	case <-quit:
	case <-sig:
	}
	stopJobs()
	stopAll()
	stopChat()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	time.Sleep(time.Second) // Kindprozesse und Fenster beenden
	closeWindow()
}
