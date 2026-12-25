// Sprache und Darstellung. Die Meldungen entstehen auf Deutsch und werden für
// Englisch bei der Ausgabe übersetzt, so gilt ein Sprachwechsel sofort.
package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type preferences struct {
	Lang  string `json:"lang"`  // "", "de" oder "en"
	Theme string `json:"theme"` // "", "light" oder "dark"
	// Modellauswahl je Studio: "" (von selbst), "open" oder "closed".
	PanelImage string `json:"panelImage"`
	PanelVideo string `json:"panelVideo"`
}

var prefsMu sync.Mutex

func prefsFile() string { return filepath.Join(dataDir(), "darstellung.json") }

func loadPrefs() (p preferences) {
	prefsMu.Lock()
	defer prefsMu.Unlock()
	if b, err := os.ReadFile(prefsFile()); err == nil {
		_ = json.Unmarshal(b, &p)
	}
	return
}

func english() bool { return loadPrefs().Lang == "en" }

func handlePrefs(w http.ResponseWriter, r *http.Request) {
	p := loadPrefs()
	if v := r.URL.Query().Get("lang"); v == "de" || v == "en" {
		p.Lang = v
	}
	if v := r.URL.Query().Get("theme"); v == "light" || v == "dark" {
		p.Theme = v
	}
	for key, field := range map[string]*string{"panel_image": &p.PanelImage, "panel_video": &p.PanelVideo} {
		if v := r.URL.Query().Get(key); v == "open" || v == "closed" {
			*field = v
		}
	}
	b, _ := json.Marshal(p)
	prefsMu.Lock()
	_ = os.MkdirAll(dataDir(), 0o755)
	err := os.WriteFile(prefsFile(), b, 0o600)
	prefsMu.Unlock()
	if err != nil {
		fail(w, err.Error())
		return
	}
	writeJSON(w, 200, p)
}

// Längere Wendungen stehen vor ihren Bestandteilen.
var toEnglish = strings.NewReplacer(
	"Bitte Flux GPT über die EXE starten.", "Please start Flux GPT from the EXE.",
	"Abgebrochen. „Laden“ setzt später fort.", "Cancelled. “Download” resumes later.",
	"Abgebrochen oder Zeitüberschreitung beim Laden", "Cancelled or timed out while loading",
	"Abgebrochen.", "Cancelled.",
	"Wartet …", "Waiting …",
	"Fertig geladen.", "Download complete.",
	"Fertig, aber ", "Finished, but ",
	" Datei(en) fehlgeschlagen. Details unten.", " file(s) failed. Details below.",
	"Fehlgeschlagen. Details unten.", "Failed. Details below.",
	"Fertig.", "Done.",
	"Upload fehlgeschlagen: ", "Upload failed: ",
	"Bitte Dateien und Zielformat wählen.", "Please choose files and a target format.",
	"Wandle um (", "Converting (",
	"FEHLER Zusammenführen: ", "ERROR merging: ",
	"Zusammengeführt", "Merged",
	"FEHLER ", "ERROR ",
	" wurde nicht gefunden (siehe Reiter „Werkzeuge“).", " was not found (see the “Tools” tab).",
	"Die Python-Umgebung von OCRmyPDF", "The OCRmyPDF Python environment",
	" lässt sich nicht in .", " cannot be converted to .",
	" umwandeln.", ".",
	"Das Werkzeug hat keine Ausgabedatei erzeugt.", "The tool produced no output file.",
	"Die Datei hat keine Tonspur, daraus lässt sich kein Audio erzeugen.", "The file has no audio track, so no audio can be created.",
	"Keine Seiten erzeugt.", "No pages were created.",
	"unbekannte Modellart", "unknown model type",
	"Name und Modelldatei sind erforderlich", "Name and model file are required",
	"Datei nicht gefunden: ", "File not found: ",
	"eigene-modelle.json ist nicht lesbar: ", "eigene-modelle.json cannot be read: ",
	"Ungültige Eingabe.", "Invalid input.",
	"Speichern fehlgeschlagen: ", "Saving failed: ",
	"Dateiauswahl nicht möglich, bitte den Pfad einfügen: ", "File dialog unavailable, please paste the path: ",
	"ungültiger Sprachcode", "invalid language code",
	"kein vorhandener Tesseract-Sprachordner gefunden", "no existing Tesseract language folder found",
	"Sprache konnte nicht geladen werden: ", "Could not download the language: ",
	"Download fehlgeschlagen", "Download failed",
	"Download unvollständig", "Download incomplete",
	"Sprache nicht installiert: ", "Language not installed: ",
	"Bitte Dateien auswählen.", "Please choose files.",
	"OCRmyPDF oder Tesseract fehlt (siehe Reiter „Werkzeuge“).", "OCRmyPDF or Tesseract is missing (see the “Tools” tab).",
	"Bitte mindestens eine Sprache wählen.", "Please choose at least one language.",
	"Texterkennung ", "Recognising text ",
	"Nur PDF, JPG, PNG und TIFF.", "Only PDF, JPG, PNG and TIFF.",
	"Führe PDFs zusammen …", "Merging PDFs …",
	"llama.cpp fehlt. Bitte im Studio unter „Engines“ laden.", "llama.cpp is missing. Download it under “Engines”.",
	"Lade Sprachmodell ", "Loading language model ",
	" … (beim ersten Mal mehrere Minuten)", " … (several minutes the first time)",
	"Das Sprachmodell ließ sich nicht laden. Tipp: llama.cpp unter „Engines“ aktualisieren. Letzte Meldungen der Engine:", "The language model failed to load. Tip: update llama.cpp under “Engines”. Last engine messages:",
	"Denke nach …", "Thinking …",
	"Keine Nachricht.", "No message.",
	"Sprachmodell oder llama.cpp fehlt. Bitte oben im Studio laden.", "Language model or llama.cpp is missing. Download it above.",
	"Chat fehlgeschlagen: ", "Chat failed: ",
	"leere Antwort", "empty reply",
	"das Modell hat keine sichtbare Antwort geliefert. Bitte erneut senden", "the model returned no visible reply. Please send again",
	"Bitte Prompt und Auflösung angeben.", "Please enter a prompt and a resolution.",
	"Videos sind auf 3 bis 5 Sekunden ausgelegt.", "Videos can be 3 to 5 seconds long.",
	"Für dieses Studio muss ein Sprachmodell geladen sein.", "This studio needs a downloaded language model.",
	"Das gewählte Modell ist noch nicht vollständig geladen.", "The selected model is not fully downloaded yet.",
	"stable-diffusion.cpp fehlt. Bitte im Studio unter „Engines“ laden.", "stable-diffusion.cpp is missing. Download it under “Engines”.",
	" und generiere … das kann einige Minuten dauern.", " and generating … this can take a few minutes.",
	"die Engine hat keine Datei erzeugt", "the engine produced no file",
	"Generierung fehlgeschlagen: ", "Generation failed: ",
	"Unbekanntes Modell.", "Unknown model.",
	"Unbekannte Engine.", "Unknown engine.",
	"Unbekanntes Programm.", "Unknown program.",
	"Seit längerer Zeit kamen keine Daten mehr. „Laden“ setzt den Download fort.", "No data for a while. “Download” resumes.",
	"Teil-Download war unbrauchbar und wurde gelöscht. Bitte erneut laden.", "The partial download was unusable and has been deleted. Please download again.",
	"Zugriff verweigert", "Access denied",
	"Datei gibt es beim Anbieter nicht", "The provider no longer has this file",
	"Schreiben fehlgeschlagen (Platte voll?): ", "Writing failed (disk full?): ",
	"Verbindung abgebrochen, „Laden“ setzt fort: ", "Connection lost, “Download” resumes: ",
	"„Laden“ setzt fort.", "“Download” resumes.",
	"Prüfsumme stimmt nicht. Die Datei wurde gelöscht, bitte erneut laden.", "Checksum mismatch. The file was deleted, please download again.",
	"Geladene Datei ist kleiner als erwartet: ", "The downloaded file is smaller than expected: ",
	"GitHub antwortet mit HTTP ", "GitHub replied with HTTP ",
	"(später erneut versuchen)", "(try again later)",
	"kein Windows-Vulkan-Paket in den letzten Releases gefunden", "no Windows Vulkan package found in recent releases",
	"keine passende Windows-Datei beim Anbieter gefunden", "no matching Windows file found at the provider",
	"Archiv enthält unzulässigen Pfad: ", "Archive contains an invalid path: ",
	"Suche neuestes Vulkan-Paket …", "Looking for the latest Vulkan package …",
	"Das Paket enthält keine ", "The package does not contain ",
	"Alte Engine läuft noch. Bitte „Alles stoppen“ und erneut laden.", "The old engine is still running. Press “Stop all” and try again.",
	"Entpacke …", "Unpacking …",
	"Bitte im Installationsfenster von Tesseract weiterklicken …", "Please continue in the Tesseract setup window …",
	"Installation nicht abgeschlossen: ", "Installation not completed: ",
	"Tesseract wurde nach der Installation nicht gefunden", "Tesseract was not found after installation",
	"Richte Python ein …", "Setting up Python …",
	"Installiere OCRmyPDF … das dauert ein paar Minuten", "Installing OCRmyPDF … this takes a few minutes",
	"Python-Umgebung: ", "Python environment: ",
	"OCRmyPDF-Installation: ", "OCRmyPDF installation: ",
	"uv (Python-Verwaltung)", "uv (Python manager)",
	"Suche ", "Looking for ",
	"Prüfe ", "Verifying ",
	"Lade ", "Loading ",
	"Datei ", "File ",
	" GB von ", " GB of ",
	"klein, sieht Bilder · ab ca. 16 GB RAM", "small, sees images · from about 16 GB RAM",
	"groß, sieht Bilder · ab 48 GB RAM", "large, sees images · from 48 GB RAM",
	"16 Schritte · generieren und bearbeiten", "16 steps · create and edit",
	"4 Schritte · schnell", "4 steps · fast",
	"20 Schritte · mehr Kontrolle", "20 steps · more control",
	"20 Schritte · Bearbeitung mit Vision", "20 steps · editing with vision",
	"Text oder Startbild zu Video · 3–5 s", "Text or start image to video · 3–5 s",
	"eigenes Modell", "your own model",
)

// tr übersetzt eine Meldung in die gewählte Sprache.
func tr(s string) string {
	if english() {
		return toEnglish.Replace(s)
	}
	return s
}

// localized ist die Ansicht eines Auftrags für die Oberfläche. Chat-Antworten bleiben unverändert.
func localized(j Job) Job {
	if english() && !(j.Kind == "chat" && j.Status == "done") {
		j.Message, j.Log = toEnglish.Replace(j.Message), toEnglish.Replace(j.Log)
	}
	return j
}
