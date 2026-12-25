// Eigene Modelle: Der Nutzer trägt vorhandene Dateien ein; nichts wird kopiert oder gelöscht.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type customModel struct {
	ID    string `json:"id"`
	Type  string `json:"type"` // chat, image, video
	Name  string `json:"name"`
	Main  string `json:"main"`
	VAE   string `json:"vae"`
	LLM   string `json:"llm"`  // Text-Encoder (Sprachmodell)
	ClipL string `json:"clip"` // CLIP-L
	T5    string `json:"t5"`   // T5/UMT5
	Proj  string `json:"proj"` // Projektor (Chat sieht Bilder, Bildmodell mit Vision)
	Steps int    `json:"steps"`
	CFG   string `json:"cfg"`
	Extra string `json:"extra"` // zusätzliche Argumente der Engine
	Ready bool   `json:"ready"`
}

var customMu sync.Mutex

func customFile() string { return filepath.Join(dataDir(), "eigene-modelle.json") }

func loadCustom() ([]customModel, error) {
	b, err := os.ReadFile(customFile())
	if os.IsNotExist(err) {
		return []customModel{}, nil
	}
	list := []customModel{}
	if err == nil {
		err = json.Unmarshal(b, &list)
	}
	for i := range list {
		list[i].Ready = list[i].check() == nil
	}
	return list, err
}

func saveCustom(list []customModel) error {
	b, _ := json.MarshalIndent(list, "", "  ")
	_ = os.MkdirAll(dataDir(), 0o755)
	tmp := customFile() + ".neu"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, customFile())
}

func (m customModel) check() error {
	if !slices.Contains([]string{"chat", "image", "video"}, m.Type) {
		return errors.New("unbekannte Modellart")
	}
	if strings.TrimSpace(m.Name) == "" || m.Main == "" {
		return errors.New("Name und Modelldatei sind erforderlich")
	}
	for _, p := range []string{m.Main, m.VAE, m.LLM, m.ClipL, m.T5, m.Proj} {
		if p != "" && !exists(p) {
			return errors.New("Datei nicht gefunden: " + p)
		}
	}
	return nil
}

func handleModels(w http.ResponseWriter, r *http.Request) {
	customMu.Lock()
	defer customMu.Unlock()
	list, err := loadCustom()
	if err != nil {
		fail(w, "eigene-modelle.json ist nicht lesbar: "+err.Error())
		return
	}
	switch r.Method {
	case http.MethodPost:
		var m customModel
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&m); err != nil {
			fail(w, "Ungültige Eingabe.")
			return
		}
		// Windows „Als Pfad kopieren“ setzt Anführungszeichen.
		for _, p := range []*string{&m.Main, &m.VAE, &m.LLM, &m.ClipL, &m.T5, &m.Proj} {
			*p = strings.Trim(strings.TrimSpace(*p), `"`)
		}
		if err := m.check(); err != nil {
			fail(w, err.Error())
			return
		}
		m.ID, m.Ready = randomHex(6), true
		list = append(list, m)
		err = saveCustom(list)
	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		list = slices.DeleteFunc(list, func(m customModel) bool { return m.ID == id })
		err = saveCustom(list)
	}
	if err != nil {
		fail(w, "Speichern fehlgeschlagen: "+err.Error())
		return
	}
	writeJSON(w, 200, list)
}

func handlePick(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	path, err := pickFile(ctx)
	if err != nil {
		fail(w, "Dateiauswahl nicht möglich, bitte den Pfad einfügen: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"path": path})
}
