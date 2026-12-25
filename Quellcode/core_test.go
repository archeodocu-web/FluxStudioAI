package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDownloadResumeAndVerify(t *testing.T) {
	data := bytes.Repeat([]byte("flux"), 1<<16)
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	mux := http.NewServeMux()
	// wie Hugging Face: Weiterleitung mit Prüfsumme
	mux.HandleFunc("/m", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Linked-Etag", `"`+sha+`"`)
		http.Redirect(w, r, "/cdn", http.StatusFound)
	})
	mux.HandleFunc("/bad", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Linked-Etag", `"`+strings.Repeat("0", 64)+`"`)
		http.Redirect(w, r, "/cdn", http.StatusFound)
	})
	var gotRange string
	mux.HandleFunc("/cdn", func(w http.ResponseWriter, r *http.Request) {
		gotRange = r.Header.Get("Range")
		http.ServeContent(w, r, "m", time.Time{}, bytes.NewReader(data))
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	dest := filepath.Join(t.TempDir(), "sub", "m.gguf")
	os.MkdirAll(filepath.Dir(dest), 0o755)
	os.WriteFile(dest+".part", data[:1000], 0o600)
	if err := download(context.Background(), s.URL+"/m", dest, "", func(int64, int64) {}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); !bytes.Equal(b, data) || gotRange != "bytes=1000-" {
		t.Fatal("Fortsetzen fehlerhaft", gotRange)
	}
	bad := dest + "2"
	if err := download(context.Background(), s.URL+"/bad", bad, "", func(int64, int64) {}); err == nil || exists(bad) || exists(bad+".part") {
		t.Fatal("falsche Prüfsumme akzeptiert")
	}
	if err := download(context.Background(), s.URL+"/fehlt", bad, "", func(int64, int64) {}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatal(err)
	}
}

func TestUnzipRejectsEscape(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.zip")
	f, _ := os.Create(p)
	z := zip.NewWriter(f)
	w, _ := z.Create("../raus.exe")
	w.Write([]byte("x"))
	z.Close()
	f.Close()
	if unzip(p, t.TempDir()) == nil {
		t.Fatal("Zip-Slip angenommen")
	}
}

func TestClosingLastWindowQuits(t *testing.T) {
	s := server(t)
	closeDelay = 300 * time.Millisecond
	open := func() context.CancelFunc {
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, "GET", s.URL+"/api/alive?token=secret", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 200 {
			t.Fatal(err)
		}
		return cancel
	}
	quitted := func(d time.Duration) bool {
		select {
		case <-quit:
			return true
		case <-time.After(d):
			return false
		}
	}
	a := open()
	a()
	time.Sleep(50 * time.Millisecond)
	b := open() // Neuladen der Seite
	if quitted(700 * time.Millisecond) {
		t.Fatal("beim Neuladen beendet")
	}
	b()
	if !quitted(3 * time.Second) {
		t.Fatal("nicht beendet")
	}
}

func TestCancelJob(t *testing.T) {
	s := server(t)
	j := startDownload("t", downloadSem, func(j *Job) error { <-j.ctx.Done(); return j.ctx.Err() })
	if startDownload("t", downloadSem, nil) != j {
		t.Fatal("doppelter Download")
	}
	call(t, s, "POST", "/api/job/"+j.ID+"/cancel", "", nil)
	for i := 0; i < 100; i++ {
		jobsMu.Lock()
		st := j.Status
		jobsMu.Unlock()
		if st == "error" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("nicht abgebrochen")
}
