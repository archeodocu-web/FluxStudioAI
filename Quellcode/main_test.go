package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func server(t *testing.T) *httptest.Server {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	s := httptest.NewServer(handler())
	t.Cleanup(s.Close)
	token, hostPort = "secret", strings.TrimPrefix(s.URL, "http://")
	return s
}

func call(t *testing.T, s *httptest.Server, method, path, ctype string, body []byte) (int, []byte) {
	req, _ := http.NewRequest(method, s.URL+path, bytes.NewReader(body))
	req.Header.Set("X-Session-Token", "secret")
	req.Header.Set("Content-Type", ctype)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b bytes.Buffer
	b.ReadFrom(resp.Body)
	return resp.StatusCode, b.Bytes()
}

func convertOne(t *testing.T, s *httptest.Server, name string, data []byte, target string) Job {
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	m.WriteField("target", target)
	f, _ := m.CreateFormFile("file", name)
	f.Write(data)
	m.Close()
	code, body := call(t, s, "POST", "/api/convert", m.FormDataContentType(), b.Bytes())
	if code != 202 {
		t.Fatalf("%d %s", code, body)
	}
	var id map[string]string
	json.Unmarshal(body, &id)
	for i := 0; i < 600; i++ {
		var j Job
		_, body = call(t, s, "GET", "/api/job/"+id["id"], "", nil)
		json.Unmarshal(body, &j)
		if j.Status != "queued" && j.Status != "running" {
			return j
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("timeout")
	return Job{}
}

func TestAccessRequiresToken(t *testing.T) {
	s := server(t)
	for _, path := range []string{"/", "/api/status", "/api/models"} {
		resp, err := http.Get(s.URL + path)
		if err != nil || resp.StatusCode != 403 {
			t.Fatal(path, resp.StatusCode, err)
		}
	}
}

func TestConversions(t *testing.T) {
	s := server(t)
	if ffmpeg() == "" || soffice() == "" {
		t.Skip("Werkzeuge fehlen")
	}
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde\x00\x00\x00\x0cIDATx\x9cc\xf8\xcf\xc0\x00\x00\x03\x01\x01\x00\xc9\xfe\x92\xef\x00\x00\x00\x00IEND\xaeB`\x82")
	for _, c := range []struct {
		name, target string
		data         []byte
	}{
		{"Bild ü [1].png", "jpg", png}, {"a.png", "webp", png}, {"a.png", "avif", png},
		{"Brief.txt", "pdf", []byte("Hallo Welt äöü")}, {"Brief.txt", "docx", []byte("Hallo")},
		{"t.csv", "xlsx", []byte("a,b\n1,2\n")},
	} {
		j := convertOne(t, s, c.name, c.data, c.target)
		if j.Status != "done" || len(j.Files) != 1 {
			t.Errorf("%s -> %s: %s %s\n%s", c.name, c.target, j.Status, j.Message, j.Log)
			continue
		}
		if c.target == "pdf" {
			pdf, _ := os.ReadFile(filepath.Join(outputDir("Umgewandelt"), j.Files[0]))
			back := convertOne(t, s, "x.pdf", pdf, "docx")
			if back.Status != "done" {
				t.Errorf("pdf->docx: %s\n%s", back.Message, back.Log)
			}
		}
	}
	if j := convertOne(t, s, "a.png", png, "mp3"); j.Status != "error" {
		t.Error("unsinnige Umwandlung wurde angenommen")
	}
}

func TestCustomModels(t *testing.T) {
	s := server(t)
	f := filepath.Join(t.TempDir(), "eigen.gguf")
	os.WriteFile(f, []byte("x"), 0o600)
	body, _ := json.Marshal(customModel{Type: "image", Name: "Test", Main: `"` + f + `"`})
	code, out := call(t, s, "POST", "/api/models", "application/json", body)
	var list []customModel
	json.Unmarshal(out, &list)
	if code != 200 || len(list) != 1 || findPackage("image", list[0].ID) == nil {
		t.Fatal(code, string(out))
	}
	p := findPackage("image", list[0].ID)
	if a := p.sdArgs(); !p.ready() || a[0] != "-m" || a[1] != f {
		t.Fatal(a)
	}
	call(t, s, "DELETE", "/api/models?id="+list[0].ID, "", nil)
	if findPackage("image", list[0].ID) != nil || !exists(f) {
		t.Fatal("Eintrag nicht entfernt oder Datei gelöscht")
	}
	if code, _ := call(t, s, "POST", "/api/models", "application/json", []byte(`{"type":"chat","name":"n","main":"/fehlt"}`)); code != 400 {
		t.Fatal(code)
	}
}

func TestNames(t *testing.T) {
	for in, want := range map[string]string{`..\..\a.txt`: "a.txt", "../..": "Datei", "a:b?.png": "a_b_.png"} {
		if got := safeName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
