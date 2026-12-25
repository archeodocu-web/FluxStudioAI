package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompletePartIsFinished(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Range", "bytes */5")
		w.WriteHeader(416)
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "m.bin")
	os.WriteFile(dest+".part", []byte("hallo"), 0o600)
	// Prüfsumme von "hallo"
	sum, _ := fileSHA(context.Background(), dest+".part")
	if err := download(context.Background(), srv.URL, dest, sum, func(int64, int64) {}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "hallo" {
		t.Fatalf("Inhalt %q", b)
	}
}

func TestStalledDownloadEnds(t *testing.T) {
	old := stallAfter
	stallAfter = 200 * time.Millisecond
	defer func() { stallAfter = old }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.Write([]byte("abc"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "m.bin")
	err := download(context.Background(), srv.URL, dest, "", func(int64, int64) {})
	if !errors.Is(err, errStalled) {
		t.Fatalf("erwartet Stillstand, bekam %v", err)
	}
	if st, e := os.Stat(dest + ".part"); e != nil || st.Size() != 3 {
		t.Fatal("Teildatei muss zum Fortsetzen erhalten bleiben")
	}
}

func TestLatestDownloadWins(t *testing.T) {
	a, _ := jobFor("download", "x-test")
	a.set("error", "alt")
	b, _ := jobFor("download", "x-test")
	for i := 0; i < 20; i++ {
		n := 0
		for _, j := range latestDownloads() {
			if j.Ref == "x-test" {
				n++
				if j.ID != b.ID {
					t.Fatal("alter Auftrag geliefert")
				}
			}
		}
		if n != 1 {
			t.Fatal("genau ein Auftrag je Paket erwartet, nicht", n)
		}
	}
	b.cancel()
}

func TestStripThinking(t *testing.T) {
	for in, want := range map[string]string{
		"Hallo":                         "Hallo",
		"<think>\nx\n</think>\n\nHallo": "Hallo",
		"x\n</think>\nHallo":            "Hallo",
		"<think>nur nachgedacht":        "",
	} {
		if got := stripThinking(in); got != want {
			t.Errorf("%q -> %q, erwartet %q", in, got, want)
		}
	}
}

func TestGermanCSV(t *testing.T) {
	if got := textImport("csv", []byte("Name;Betrag\nMüller;1,5\n")); got != "CSV:59,34,76,1,,1031" {
		t.Fatal(got)
	}
	if got := textImport("csv", []byte("a,b\n1,2\n")); got != "CSV:44,34,76,1,,1033" {
		t.Fatal(got)
	}
	if got := textImport("csv", []byte("M\xfcller;1\n")); got != "CSV:59,34,1,1,,1031" {
		t.Fatal(got)
	}
}

func TestCSVAndTransparency(t *testing.T) {
	s := server(t)
	if ffmpeg() == "" || soffice() == "" {
		t.Skip("Werkzeuge fehlen")
	}
	j := convertOne(t, s, "a.csv", []byte("Name;Betrag\nMüller;1,5\n"), "ods")
	if j.Status != "done" {
		t.Fatal(j.Log)
	}
	ods := filepath.Join(outputDir("Umgewandelt"), j.Files[0])
	dir := t.TempDir()
	out, err := exec.Command(soffice(), "-env:UserInstallation=file://"+dir+"/p", "--headless", "--convert-to",
		"csv:Text - txt - csv (StarCalc):124,34,76", "--outdir", dir, ods).CombinedOutput()
	b, _ := os.ReadFile(filepath.Join(dir, "a.csv"))
	if err != nil || !strings.Contains(string(b), "Müller|1.5") && !strings.Contains(string(b), "Müller|1,5") {
		t.Fatalf("%v %s %q", err, out, b)
	}
	// Völlig durchsichtiges rotes Bild muss als JPG weiß werden.
	png := filepath.Join(dir, "t.png")
	exec.Command(ffmpeg(), "-v", "error", "-f", "lavfi", "-i", "color=c=red@0.0:s=16x16,format=rgba", "-frames:v", "1", png).Run()
	data, _ := os.ReadFile(png)
	j = convertOne(t, s, "t.png", data, "jpg")
	if j.Status != "done" {
		t.Fatal(j.Log)
	}
	px, _ := exec.Command(ffmpeg(), "-v", "error", "-i", filepath.Join(outputDir("Umgewandelt"), j.Files[0]), "-f", "rawvideo", "-pix_fmt", "rgb24", "-").Output()
	if len(px) < 3 || px[0] < 240 || px[1] < 240 || px[2] < 240 {
		t.Fatal("nicht weiß", px[:min(3, len(px))])
	}
}

// Sprachordner wie beim OCR PDF Studio: nur Sprachdateien, keine Steuerdateien.
func TestTessdataGetsConfigs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	studio := filepath.Join(localDir(), "OCR-PDF-Studio", "tessdata")
	os.MkdirAll(studio, 0o755)
	os.WriteFile(filepath.Join(studio, "xyz.traineddata"), []byte("x"), 0o644)
	old := unixTessdata
	unixTessdata = nil
	defer func() { unixTessdata = old }()
	dir := prepareTessdata()
	for _, f := range []string{"xyz.traineddata", "configs/hocr", "configs/txt", "configs/pdf"} {
		if !exists(filepath.Join(dir, f)) {
			t.Error("fehlt:", f)
		}
	}
}

func TestNewestMagick(t *testing.T) {
	l := `ImageMagick-7.1.2-9-portable-Q16-HDRI-x64.7z ImageMagick-7.1.2-38-portable-Q16-HDRI-x64.7z ImageMagick-6.9.13-63-portable-Q16-HDRI-x64.7z ImageMagick-7.1.2-38-portable-Q16-x64.7z`
	if got := newestMagick(l); got != "ImageMagick-7.1.2-38-portable-Q16-HDRI-x64.7z" {
		t.Fatal(got)
	}
}

func TestEnglishMessages(t *testing.T) {
	for in, want := range map[string]string{
		"Wandle um (1/2): a.png":                                     "Converting (1/2): a.png",
		"Datei 1/3 x.gguf: 1.00 GB von 2.00 GB":                      "File 1/3 x.gguf: 1.00 GB of 2.00 GB",
		"Fertig, aber 2 Datei(en) fehlgeschlagen. Details unten.":    "Finished, but 2 file(s) failed. Details below.",
		"Lade Sprachmodell Qwen … (beim ersten Mal mehrere Minuten)": "Loading language model Qwen … (several minutes the first time)",
	} {
		if got := toEnglish.Replace(in); got != want {
			t.Errorf("%q -> %q", in, got)
		}
	}
	if got := localized(Job{Kind: "chat", Status: "done", Message: "Fertig."}).Message; got != "Fertig." {
		t.Error("Chat-Antwort verändert", got)
	}
}

// Installation von Anfang bis Ende mit einem nachgestellten Anbieter.
func TestInstallPortableTool(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var z bytes.Buffer
	zw := zip.NewWriter(&z)
	f, _ := zw.Create("pandoc-9/pandoc.exe")
	f.Write([]byte("x"))
	zw.Close()
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/p.zip" {
			w.Write(z.Bytes())
			return
		}
		sum := sha256.Sum256(z.Bytes())
		fmt.Fprintf(w, `[{"assets":[{"name":"pandoc-9-windows-x86_64.zip","digest":"sha256:%x","browser_download_url":"%s/p.zip"}]}]`, sum, base)
	}))
	defer srv.Close()
	base = srv.URL
	old := githubAPI
	githubAPI = srv.URL + "/"
	defer func() { githubAPI = old }()
	j, _ := jobFor("download", "tool-test")
	if err := installTool(j, "pandoc"); err != nil {
		t.Fatal(err)
	}
	if ownTool("pandoc", "pandoc.exe") == "" {
		t.Fatal("nicht gefunden")
	}
	j.set("done", "")
}
