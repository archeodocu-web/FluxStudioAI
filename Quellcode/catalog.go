// Modellkatalog. Pfade sind relativ zum Modellordner; eigene Modelle haben absolute Pfade.
package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var settingsMu sync.Mutex

type File struct {
	Path, URL string
	MinSize   int64
}

type Package struct {
	ID, Kind, Name, Note       string // Kind: chat, image, video
	Files                      []File // Downloads (leer bei eigenen Modellen)
	Main, VAE, LLM, ClipL, T5  string
	Proj, CFG, Sigmas, License string
	Steps                      int
	Extra                      []string
	MinRAM                     uint64
	Own                        bool
}

func hf(repo, file string) string {
	return "https://huggingface.co/" + repo + "/resolve/main/" + file + "?download=true"
}

const gb = 1_000_000_000

var flux2VAE = File{"flux2_ae.safetensors", hf("nvidia/PiD", "checkpoints/flux2_ae.safetensors"), 320_000_000}

var catalog = []Package{
	{ID: "qwen35-9b", Kind: "chat", Name: "Qwen3.5 9B IQ4_XS", Note: "klein, sieht Bilder · ab ca. 16 GB RAM",
		Main: "Qwen3.5-9B-IQ4_XS.gguf", Proj: "mmproj-Qwen3.5-9B-BF16.gguf", MinRAM: 12 << 30,
		Files: []File{
			{"Qwen3.5-9B-IQ4_XS.gguf", hf("unsloth/Qwen3.5-9B-GGUF", "Qwen3.5-9B-IQ4_XS.gguf"), 5 * gb},
			{"mmproj-Qwen3.5-9B-BF16.gguf", hf("unsloth/Qwen3.5-9B-GGUF", "mmproj-BF16.gguf"), 900_000_000},
		}},
	{ID: "qwen4-35b", Kind: "chat", Name: "Qwen4 35B-A3B Q4_K_M", Note: "groß, sieht Bilder · ab 48 GB RAM",
		Main: "Qwen4-35B-A3B-Q4_K_M-00001-of-00003.gguf", Proj: "mmproj-Qwen4-35B-A3B-Q8_0.gguf", MinRAM: 46 << 30,
		Files: []File{
			{"Qwen4-35B-A3B-Q4_K_M-00001-of-00003.gguf", hf("ggml-org/Qwen4-35B-A3B-GGUF", "Qwen4-35B-A3B-Q4_K_M-00001-of-00003.gguf"), 10_000_000},
			{"Qwen4-35B-A3B-Q4_K_M-00002-of-00003.gguf", hf("ggml-org/Qwen4-35B-A3B-GGUF", "Qwen4-35B-A3B-Q4_K_M-00002-of-00003.gguf"), 24 * gb},
			{"Qwen4-35B-A3B-Q4_K_M-00003-of-00003.gguf", hf("ggml-org/Qwen4-35B-A3B-GGUF", "Qwen4-35B-A3B-Q4_K_M-00003-of-00003.gguf"), 4_200_000_000},
			{"mmproj-Qwen4-35B-A3B-Q8_0.gguf", hf("ggml-org/Qwen4-35B-A3B-GGUF", "mmproj-Qwen4-35B-A3B-Q8_0.gguf"), 580_000_000},
		}},
	{ID: "flux3-klein", Kind: "image", Name: "FLUX.3 Image Klein Q8_0", Note: "16 Schritte · generieren und bearbeiten",
		Main: "flux3-image-klein-Q8_0.gguf", VAE: "flux2_ae.safetensors", LLM: "Qwen3-VL-4B-Instruct-Q4_K_M.gguf", Steps: 16, CFG: "1.0",
		Files: []File{
			{"flux3-image-klein-Q8_0.gguf", hf("leejet/flux-3-image-klein-GGUF", "flux3-image-klein-Q8_0.gguf"), 5_800_000_000},
			{"Qwen3-VL-4B-Instruct-Q4_K_M.gguf", hf("unsloth/Qwen3-VL-4B-Instruct-GGUF", "Qwen3-VL-4B-Instruct-Q4_K_M.gguf"), 2_300_000_000},
			flux2VAE,
		}},
	{ID: "flux2-klein", Kind: "image", Name: "FLUX.2 Klein 9B Q4_0", Note: "4 Schritte · schnell",
		Main: "flux-2-klein-9b-Q4_0.gguf", VAE: "flux2_ae.safetensors", LLM: "Qwen3-8B-Q4_K_S.gguf", Steps: 4, CFG: "1.0", Extra: []string{"--flash-attn", "auto"},
		Files: []File{
			{"flux-2-klein-9b-Q4_0.gguf", hf("leejet/FLUX.2-klein-9B-GGUF", "flux-2-klein-9b-Q4_0.gguf"), 5_400_000_000},
			{"Qwen3-8B-Q4_K_S.gguf", hf("unsloth/Qwen3-8B-GGUF", "Qwen3-8B-Q4_K_S.gguf"), 4_700_000_000},
			flux2VAE,
		}},
	{ID: "flux2-klein-base", Kind: "image", Name: "FLUX.2 Klein Base 9B Q4_0", Note: "20 Schritte · mehr Kontrolle",
		Main: "flux-2-klein-base-9b-Q4_0.gguf", VAE: "flux2_ae.safetensors", LLM: "Qwen3-8B-Q4_K_S.gguf", Steps: 20, CFG: "4.0", Extra: []string{"--flash-attn", "auto"},
		Files: []File{
			{"flux-2-klein-base-9b-Q4_0.gguf", hf("leejet/FLUX.2-klein-base-9B-GGUF", "flux-2-klein-base-9b-Q4_0.gguf"), 5_400_000_000},
			{"Qwen3-8B-Q4_K_S.gguf", hf("unsloth/Qwen3-8B-GGUF", "Qwen3-8B-Q4_K_S.gguf"), 4_700_000_000},
			flux2VAE,
		}},
	{ID: "qwen-image", Kind: "image", Name: "Qwen-Image 2.1 Q5_0", Note: "20 Schritte · Bearbeitung mit Vision",
		Main: "qwen_image_2.1-Q5_0.gguf", VAE: "qwen_image_2.1_vae_bf16.safetensors", LLM: "Qwen3VL-8B-Instruct-Q4_K_M.gguf", Proj: "mmproj-Qwen3VL-8B-Instruct-Q8_0.gguf",
		Steps: 20, CFG: "6.0", Extra: []string{"--vae-tiling"},
		Files: []File{
			{"qwen_image_2.1-Q5_0.gguf", hf("leejet/Qwen-Image-2.1-GGUF", "qwen_image_2.1-Q5_0.gguf"), 4_950_000_000},
			{"Qwen3VL-8B-Instruct-Q4_K_M.gguf", hf("Qwen/Qwen3-VL-8B-Instruct-GGUF", "Qwen3VL-8B-Instruct-Q4_K_M.gguf"), 4_900_000_000},
			{"mmproj-Qwen3VL-8B-Instruct-Q8_0.gguf", hf("Qwen/Qwen3-VL-8B-Instruct-GGUF", "mmproj-Qwen3VL-8B-Instruct-Q8_0.gguf"), 730_000_000},
			{"qwen_image_2.1_vae_bf16.safetensors", hf("Comfy-Org/Qwen-Image-2.1", "vae/qwen_image_2.1_vae_bf16.safetensors"), 650_000_000},
		}},
	{ID: "wan22-5b", Kind: "video", Name: "Wan 2.2 TI2V 5B Q8_0", Note: "Text oder Startbild zu Video · 3–5 s",
		Main: "Wan2.2-TI2V-5B-Q8_0/Wan2.2-TI2V-5B-Q8_0.gguf", VAE: "Wan2.2-TI2V-5B-Q8_0/wan2.2_vae.safetensors", T5: "Wan2.2-TI2V-5B-Q8_0/umt5-xxl-encoder-Q4_K_M.gguf",
		Steps: 20, CFG: "6.0", Extra: []string{"--flow-shift", "3.0", "--diffusion-fa", "--vae-tiling"},
		Files: []File{
			{"Wan2.2-TI2V-5B-Q8_0/Wan2.2-TI2V-5B-Q8_0.gguf", hf("QuantStack/Wan2.2-TI2V-5B-GGUF", "Wan2.2-TI2V-5B-Q8_0.gguf"), 5_200_000_000},
			{"Wan2.2-TI2V-5B-Q8_0/wan2.2_vae.safetensors", hf("Comfy-Org/Wan_2.2_ComfyUI_Repackaged", "split_files/vae/wan2.2_vae.safetensors"), 1_300_000_000},
			{"Wan2.2-TI2V-5B-Q8_0/umt5-xxl-encoder-Q4_K_M.gguf", hf("city96/umt5-xxl-encoder-gguf", "umt5-xxl-encoder-Q4_K_M.gguf"), 3_400_000_000},
		}},
}

func modelPath(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(modelDir(), filepath.FromSlash(p))
}

func fileOK(f File) bool {
	st, err := os.Stat(modelPath(f.Path))
	return err == nil && !st.IsDir() && st.Size() >= f.MinSize
}

// missing nennt die fehlenden Dateien eines Modells.
func (p Package) missing() []string {
	var m []string
	if p.Own {
		for _, f := range []string{p.Main, p.VAE, p.LLM, p.ClipL, p.T5, p.Proj} {
			if f != "" && !exists(f) {
				m = append(m, filepath.Base(f))
			}
		}
		return m
	}
	for _, f := range p.Files {
		if !fileOK(f) {
			m = append(m, filepath.Base(f.Path))
		}
	}
	return m
}
func (p Package) ready() bool { return len(p.missing()) == 0 }

// allPackages = Katalog plus eigene Modelle.
func allPackages() []Package {
	res := append([]Package(nil), catalog...)
	customMu.Lock()
	list, _ := loadCustom()
	customMu.Unlock()
	for _, m := range list {
		res = append(res, Package{ID: m.ID, Kind: m.Type, Name: m.Name, Note: "eigenes Modell", Own: true,
			Main: m.Main, VAE: m.VAE, LLM: m.LLM, ClipL: m.ClipL, T5: m.T5, Proj: m.Proj,
			Steps: m.Steps, CFG: m.CFG, Extra: strings.Fields(m.Extra)})
	}
	return res
}

func findPackage(kind, id string) *Package {
	for _, p := range allPackages() {
		if p.Kind == kind && p.ID == id {
			return &p
		}
	}
	return nil
}

// sdArgs baut die Modellparameter für stable-diffusion.cpp.
func (p Package) sdArgs() []string {
	main := "--diffusion-model"
	if p.Kind == "image" && p.VAE == "" && p.LLM == "" && p.ClipL == "" && p.T5 == "" {
		main = "-m" // eine einzelne Datei = Komplettmodell
	}
	a := []string{main, modelPath(p.Main)}
	for _, f := range [][2]string{{"--vae", p.VAE}, {"--llm", p.LLM}, {"--clip_l", p.ClipL}, {"--t5xxl", p.T5}} {
		if f[1] != "" {
			a = append(a, f[0], modelPath(f[1]))
		}
	}
	if p.Steps > 0 {
		a = append(a, "--steps", itoa(p.Steps))
	}
	if p.CFG != "" {
		a = append(a, "--cfg-scale", p.CFG)
	}
	if p.Sigmas != "" {
		a = append(a, "--sigmas", p.Sigmas)
	}
	return append(a, p.Extra...)
}

// ---------- Auswahl je Studio ----------

type Choice struct {
	Chat  string `json:"chat"`
	Model string `json:"model"`
}

func settingsFile() string { return filepath.Join(dataDir(), "einstellungen.json") }

func loadSettings() map[string]Choice {
	s := map[string]Choice{}
	if b, err := os.ReadFile(settingsFile()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// choice liefert die gewählten Modelle eines Studios; ohne Wahl das erste einsatzbereite.
func choice(studio string) (chat, model *Package) {
	settingsMu.Lock()
	c := loadSettings()[studio]
	settingsMu.Unlock()
	pick := func(kind, id string) *Package {
		if p := findPackage(kind, id); p != nil {
			return p
		}
		var first *Package
		for _, p := range allPackages() {
			if p.Kind == kind && p.ready() && (p.MinRAM == 0 || p.MinRAM <= totalRAM()) {
				return &p
			}
			if p.Kind == kind && first == nil {
				q := p
				first = &q
			}
		}
		return first
	}
	return pick("chat", c.Chat), pick(studio, c.Model)
}

func handleChoice(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	studio, kind, id := q.Get("studio"), q.Get("kind"), q.Get("id")
	if (studio != "image" && studio != "video") || (kind != "chat" && kind != studio) || findPackage(kind, id) == nil {
		fail(w, "Unbekanntes Modell.")
		return
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	s := loadSettings()
	c := s[studio]
	if kind == "chat" {
		c.Chat = id
	} else {
		c.Model = id
	}
	s[studio] = c
	b, _ := json.Marshal(s)
	if err := os.WriteFile(settingsFile(), b, 0o600); err != nil {
		fail(w, err.Error())
		return
	}
	writeJSON(w, 200, c)
}
