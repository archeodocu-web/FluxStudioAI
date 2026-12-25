// Grafikkarte und Vulkan: was ist vorhanden, was sehen die Engines, was wurde genutzt.
package main

import (
	"context"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	vulkanRe = regexp.MustCompile(`(?i)vulkan\s*\d`)
	layersRe = regexp.MustCompile(`offloaded (\d+)/(\d+) layers to GPU`)

	usageMu sync.Mutex
	usage   = map[string]*Usage{}
)

type Usage struct {
	When   string   `json:"when"`
	GPU    bool     `json:"gpu"`
	Lines  []string `json:"lines"`
	Layers string   `json:"layers"`
}

// watchGPU wertet Ausgabezeilen einer Engine während eines echten Laufs aus.
func watchGPU(engine, line string) {
	usageMu.Lock()
	defer usageMu.Unlock()
	u := usage[engine]
	if u == nil {
		u = &Usage{Lines: []string{}}
		usage[engine] = u
	}
	m := layersRe.FindStringSubmatch(line)
	if m != nil {
		u.Layers = m[1] + " von " + m[2] + " Schichten auf der Grafikkarte"
		if m[1] != "0" {
			u.GPU = true
		}
	}
	// Die reine Geräteliste zählt nicht als Nutzung; erst Speicher oder Berechnung auf Vulkan.
	l := strings.ToLower(line)
	used := vulkanRe.MatchString(line) && (strings.Contains(l, "buffer") || strings.Contains(l, "backend") || strings.Contains(l, "compute") || strings.Contains(l, "vram"))
	if used {
		u.GPU = true
	}
	if (used || m != nil) && len(u.Lines) < 6 {
		u.Lines = append(u.Lines, line)
	}
}

func resetUsage(engine string) {
	usageMu.Lock()
	usage[engine] = &Usage{When: time.Now().Format("15:04:05"), Lines: []string{}}
	usageMu.Unlock()
}

type EngineDevices struct {
	Engine  string   `json:"engine"`
	Name    string   `json:"name"`
	Found   bool     `json:"found"`
	Devices []string `json:"devices"`
	Output  string   `json:"output"`
}

func listDevices(ctx context.Context, id string) EngineDevices {
	d := EngineDevices{Engine: id, Name: engines[id].Name, Devices: []string{}}
	exe := enginePath(id)
	if exe == "" {
		return d
	}
	d.Found = true
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--list-devices")
	cmd.Dir = filepath.Dir(exe)
	cmd.WaitDelay = 3 * time.Second
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	for _, l := range strings.Split(string(out), "\n") {
		if vulkanRe.MatchString(l) {
			d.Devices = append(d.Devices, strings.TrimSpace(l))
		}
	}
	d.Output = tail(strings.TrimSpace(string(out)), 1500)
	if err != nil {
		d.Output += "\n" + err.Error()
	}
	return d
}

func tail(s string, n int) string {
	if len(s) > n {
		return "…" + s[len(s)-n:]
	}
	return s
}

func handleGPU(w http.ResponseWriter, r *http.Request) {
	cards, loader := videoCards(r.Context())
	devs := []EngineDevices{listDevices(r.Context(), "llama"), listDevices(r.Context(), "sd")}
	usageMu.Lock()
	defer usageMu.Unlock()
	writeJSON(w, 200, map[string]any{"cards": cards, "loader": loader, "engines": devs, "usage": usage})
}
