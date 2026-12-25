package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// engineLog sammelt die Ausgaben einer Engine: Datei für die Fehlersuche, Ende für Meldungen.
type engineLog struct {
	mu     sync.Mutex
	engine string
	buf    []byte
	last   string
	file   *os.File
	job    *Job
}

func newEngineLog(engine string, j *Job) *engineLog {
	resetUsage(engine)
	f, _ := os.Create(filepath.Join(dataDir(), engine+"-engine.log"))
	return &engineLog{engine: engine, file: f, job: j}
}

func (l *engineLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		l.file.Write(p)
	}
	for _, c := range p {
		if c != '\n' && c != '\r' {
			if len(l.buf) < 4000 {
				l.buf = append(l.buf, c)
			}
			continue
		}
		s := strings.TrimSpace(string(l.buf))
		l.buf = l.buf[:0]
		if s == "" {
			continue
		}
		watchGPU(l.engine, s)
		l.last = tail(l.last+"\n"+s, 2500)
		if l.job != nil {
			l.job.addLog(s)
			if strings.Contains(s, "%") || strings.Contains(s, "it/s") || strings.Contains(s, "s/it") {
				l.job.say(s)
			}
		}
	}
	return len(p), nil
}
func (l *engineLog) end() string { l.mu.Lock(); defer l.mu.Unlock(); return l.last }
func (l *engineLog) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		l.file.Close()
		l.file = nil
	}
}

// ---------- Chat ----------

var (
	chatMu    sync.Mutex
	chatCmd   *exec.Cmd
	chatDone  chan struct{}
	chatPort  int
	chatModel string
)

func stopChat() {
	chatMu.Lock()
	cmd, done := chatCmd, chatDone
	chatCmd = nil
	chatMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		<-done
	}
}

// startChat startet llama-server (Aufrufer hält gpuSem).
func startChat(ctx context.Context, j *Job, p Package) error {
	chatMu.Lock()
	if chatCmd != nil && chatModel == p.ID {
		select {
		case <-chatDone:
		default:
			chatMu.Unlock()
			return nil
		}
	}
	chatMu.Unlock()
	stopChat()
	server := enginePath("llama")
	if server == "" {
		return errors.New("llama.cpp fehlt. Bitte im Studio unter „Engines“ laden.")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	args := []string{"--model", modelPath(p.Main), "--host", "127.0.0.1", "--port", strconv.Itoa(port), "--ctx-size", "8192",
		"--flash-attn", "on", "--cache-type-k", "q8_0", "--cache-type-v", "q8_0", "--fit", "on",
		"--fit-target", "4096", "--fit-ctx", "8192", "--batch-size", "128", "--ubatch-size", "64",
		"--jinja", "--parallel", "1", "-lv", "4"}
	if p.Proj != "" {
		args = append(args, "--mmproj", modelPath(p.Proj), "--no-mmproj-offload")
	}
	cmd := exec.Command(server, append(args, p.Extra...)...)
	cmd.Dir = filepath.Dir(server)
	hideWindow(cmd)
	cmd.WaitDelay = 5 * time.Second
	log := newEngineLog("llama", nil)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		log.close()
		return err
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); log.close(); close(done) }()
	chatMu.Lock()
	chatCmd, chatDone, chatPort, chatModel = cmd, done, port, p.ID
	chatMu.Unlock()
	j.say("Lade Sprachmodell " + p.Name + " … (beim ersten Mal mehrere Minuten)")
	client := http.Client{Timeout: 2 * time.Second}
	for {
		select {
		case <-done:
			return errors.New("Das Sprachmodell ließ sich nicht laden. Tipp: llama.cpp unter „Engines“ aktualisieren. Letzte Meldungen der Engine:\n" + log.end())
		case <-ctx.Done():
			stopChat()
			return errors.New("Abgebrochen oder Zeitüberschreitung beim Laden")
		case <-time.After(900 * time.Millisecond):
		}
		if resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/health", port)); err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return nil
			}
		}
	}
}

type chatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

func systemPrompt(studio string) string {
	if english() {
		kind := "images"
		if studio == "video" {
			kind = "video (3 to 5 seconds, no sound)"
		}
		return `You are Flux GPT, the assistant in the studio for ` + kind + `. Reply in English and have a natural conversation. Clarify missing wishes with short questions. As soon as it is clear what should be created, summarise it in one sentence and append the executable English prompt (40 to 150 words) at the end exactly like this:
[AUFTRAG]
english prompt
[/AUFTRAG]
Do not put length or resolution into the prompt; the user sets those in the program.
You do not start anything yourself. The user starts with the “Generate” button.`
	}
	kind := "Bild"
	if studio == "video" {
		kind = "Video (3 bis 5 Sekunden, ohne Ton)"
	}
	return `Du bist Flux GPT, der Assistent im Studio für ` + kind + `. Antworte auf Deutsch und führe ein natürliches Gespräch. Kläre fehlende Wünsche mit kurzen Rückfragen. Sobald klar ist, was erzeugt werden soll, fasse es in einem Satz zusammen und hänge am Ende den ausführbaren englischen Prompt (40 bis 150 Wörter) genau so an:
[AUFTRAG]
english prompt
[/AUFTRAG]
Schreibe weder Länge noch Auflösung in den Prompt, beides stellt der Nutzer im Programm ein.
Du startest selbst nichts. Der Nutzer startet mit dem Knopf „Generieren“.`
}

// editHint gilt, wenn ein Bild zum Bearbeiten angehängt ist.
func editHint() string {
	if english() {
		return "\nAn image is attached that the user wants to change. The prompt is then a short English editing instruction, however short: what to change and that everything else stays as it is."
	}
	return "\nEs ist ein Bild angehängt, das der Nutzer ändern möchte. Der Prompt ist dann eine kurze englische Änderungsanweisung, auch wenn sie kurz ist: was geändert wird und dass alles andere gleich bleibt."
}

func handleChat(w http.ResponseWriter, r *http.Request) {
	fields, files, dir, err := readUpload(w, r)
	if err != nil {
		fail(w, "Upload fehlgeschlagen: "+err.Error())
		return
	}
	defer os.RemoveAll(dir)
	studio := first(fields, "studio")
	if studio != "video" {
		studio = "image"
	}
	var history []chatMessage
	if json.Unmarshal([]byte(first(fields, "messages")), &history) != nil || len(history) == 0 {
		fail(w, "Keine Nachricht.")
		return
	}
	spec, _ := choice(studio)
	if spec == nil || !spec.ready() || enginePath("llama") == "" {
		fail(w, "Sprachmodell oder llama.cpp fehlt. Bitte oben im Studio laden.")
		return
	}
	if len(history) > 24 {
		history = history[len(history)-24:]
	}
	system := systemPrompt(studio)
	if studio == "image" && len(files) > 0 {
		system += editHint()
	}
	messages := []chatMessage{{"system", system}}
	for _, m := range history {
		text, ok := m.Content.(string)
		if ok && (m.Role == "user" || m.Role == "assistant") {
			messages = append(messages, chatMessage{m.Role, text})
		}
	}
	// Das Referenzbild wird dem Modell mit der letzten Nachricht gezeigt.
	if spec.Proj != "" && len(files) > 0 && len(messages) > 1 {
		mimeType := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp"}[filepath.Ext(files[0].path)]
		if b, err := os.ReadFile(files[0].path); err == nil && mimeType != "" && len(b) < 20<<20 {
			last := &messages[len(messages)-1]
			last.Content = []any{
				map[string]any{"type": "text", "text": last.Content},
				map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(b)}},
			}
		}
	}
	j := newJob()
	j.Kind = "chat"
	go func() {
		if !j.acquire(gpuSem) {
			return
		}
		defer func() { <-gpuSem }()
		ctx, cancel := context.WithTimeout(j.ctx, 20*time.Minute)
		defer cancel()
		reply, err := askModel(ctx, j, *spec, messages)
		if err != nil {
			j.set("error", "Chat fehlgeschlagen: "+err.Error())
			return
		}
		j.set("done", reply)
	}()
	started(w, j)
}

func askModel(ctx context.Context, j *Job, p Package, messages []chatMessage) (string, error) {
	if err := startChat(ctx, j, p); err != nil {
		return "", err
	}
	j.say("Denke nach …")
	// Ohne Denkmodus: sonst kann das ganze Antwortbudget ins „Nachdenken“ fließen.
	body, _ := json.Marshal(map[string]any{"model": "local", "messages": messages, "temperature": 0.45, "max_tokens": 2048,
		"chat_template_kwargs": map[string]any{"enable_thinking": false}})
	chatMu.Lock()
	url := fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", chatPort)
	chatMu.Unlock()
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1000))
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, b)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || len(out.Choices) == 0 {
		return "", errors.New("leere Antwort")
	}
	reply := stripThinking(out.Choices[0].Message.Content)
	if reply == "" {
		return "", errors.New("das Modell hat keine sichtbare Antwort geliefert. Bitte erneut senden")
	}
	return reply, nil
}

var thinkRe = regexp.MustCompile(`(?s)^.*?</think>`)

// stripThinking entfernt Denkblöcke, die manche Modelle trotzdem mitschicken.
func stripThinking(s string) string {
	s = thinkRe.ReplaceAllString(s, "")
	if i := strings.Index(s, "<think>"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// ---------- Bild und Video ----------

func parseSize(s string) (int, int, bool) {
	a, b, ok := strings.Cut(s, "x")
	w, e1 := strconv.Atoi(a)
	h, e2 := strconv.Atoi(b)
	return w, h, ok && e1 == nil && e2 == nil && w >= 256 && h >= 256 && w <= 2048 && h <= 2048 && w%16 == 0 && h%16 == 0
}

func handleImage(w http.ResponseWriter, r *http.Request) { generate(w, r, "image") }
func handleVideo(w http.ResponseWriter, r *http.Request) { generate(w, r, "video") }

func generate(w http.ResponseWriter, r *http.Request, studio string) {
	fields, files, dir, err := readUpload(w, r)
	if err != nil {
		fail(w, "Upload fehlgeschlagen: "+err.Error())
		return
	}
	bad := func(msg string) { os.RemoveAll(dir); fail(w, msg) }
	prompt := strings.TrimSpace(first(fields, "prompt"))
	width, height, ok := parseSize(first(fields, "size"))
	if prompt == "" || !ok {
		bad("Bitte Prompt und Auflösung angeben.")
		return
	}
	seconds, _ := strconv.Atoi(first(fields, "seconds"))
	if studio == "video" && (seconds < 3 || seconds > 5) {
		bad("Videos sind auf 3 bis 5 Sekunden ausgelegt.")
		return
	}
	chat, model := choice(studio)
	engine := enginePath("sd")
	switch {
	case chat == nil || !chat.ready():
		bad("Für dieses Studio muss ein Sprachmodell geladen sein.")
		return
	case model == nil || !model.ready():
		bad("Das gewählte Modell ist noch nicht vollständig geladen.")
		return
	case engine == "":
		bad("stable-diffusion.cpp fehlt. Bitte im Studio unter „Engines“ laden.")
		return
	}
	ref := ""
	if len(files) > 0 {
		ref = files[0].path
	}
	m := *model
	j := newJob()
	go func() {
		defer os.RemoveAll(dir)
		if !j.acquire(gpuSem) {
			return
		}
		defer func() { <-gpuSem }()
		ctx, cancel := context.WithTimeout(j.ctx, 6*time.Hour)
		defer cancel()
		stopChat() // Grafikspeicher freigeben
		stamp := "FluxGPT " + time.Now().Format("2006-01-02 15-04-05")
		var out string
		args := m.sdArgs()
		if studio == "image" {
			out = freePath(outputDir("Bilder"), stamp, ".png")
			args = append(args, "--sampling-method", "euler", "--auto-fit", "on")
			if ref != "" {
				args = append(args, "-r", ref)
				if m.Proj != "" {
					args = append(args, "--llm_vision", modelPath(m.Proj))
				}
			}
		} else {
			out = freePath(outputDir("Videos"), stamp, ".avi")
			args = append([]string{"-M", "vid_gen"}, args...)
			args = append(args, "--sampling-method", "euler", "--offload-to-cpu",
				"--video-frames", strconv.Itoa(seconds*16+1), "--fps", "16")
			if ref != "" {
				args = append(args, "-i", ref)
			}
		}
		args = append(args, "-s", "-1") // sonst nimmt sd-cli immer denselben Startwert
		args = append(args, "-p", prompt, "-W", strconv.Itoa(width), "-H", strconv.Itoa(height), "-v", "-o", out)
		j.say("Lade " + m.Name + " und generiere … das kann einige Minuten dauern.")
		cmd := exec.CommandContext(ctx, engine, args...)
		cmd.Dir = filepath.Dir(engine)
		cmd.WaitDelay = 5 * time.Second
		hideWindow(cmd)
		cmd.Cancel = killTree(cmd)
		log := newEngineLog("sd", j)
		defer log.close()
		cmd.Stdout, cmd.Stderr = log, log
		err := cmd.Run()
		if j.ctx.Err() != nil {
			j.set("error", "Abgebrochen.")
			return
		}
		if err == nil && !exists(out) {
			err = errors.New("die Engine hat keine Datei erzeugt")
		}
		if err != nil {
			j.set("error", "Generierung fehlgeschlagen: "+err.Error()+"\n"+tail(log.end(), 900))
			return
		}
		// Browser spielen kein AVI ab, deshalb zusätzlich MP4.
		if strings.HasSuffix(out, ".avi") && ffmpeg() != "" {
			mp4 := strings.TrimSuffix(out, ".avi") + ".mp4"
			if run(ctx, j, nil, ffmpeg(), "-nostdin", "-i", out, "-c:v", "libx264", "-pix_fmt", "yuv420p", mp4) == nil && exists(mp4) {
				j.addFile(mp4)
			}
		}
		j.addFile(out)
		j.finish(0)
	}()
	started(w, j)
}
