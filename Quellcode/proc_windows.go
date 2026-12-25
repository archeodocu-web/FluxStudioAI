package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const (
	createNoWindow  = 0x08000000
	createBreakaway = 0x01000000
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	inJob    bool
)

func hideWindow(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// bindChildren legt Flux GPT in ein Windows-Job-Objekt: Endet die App (auch durch
// Absturz oder Task-Manager), beendet Windows alle Unterprozesse mit.
func bindChildren() {
	type basic struct {
		PerProcessUserTime, PerJobUserTime int64
		LimitFlags                         uint32
		MinWS, MaxWS                       uintptr
		ActiveProcessLimit                 uint32
		Affinity                           uintptr
		PriorityClass, SchedulingClass     uint32
	}
	info := struct {
		Basic                                    basic
		IO                                       [6]uint64
		ProcessMem, JobMem, PeakProc, PeakJobUse uintptr
	}{}
	info.Basic.LimitFlags = 0x2000 | 0x800 // KILL_ON_JOB_CLOSE | BREAKAWAY_OK
	job, _, _ := kernel32.NewProc("CreateJobObjectW").Call(0, 0)
	if job == 0 {
		return
	}
	ok, _, _ := kernel32.NewProc("SetInformationJobObject").Call(job, 9, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if ok == 0 {
		return
	}
	self, _ := syscall.GetCurrentProcess()
	ok, _, _ = kernel32.NewProc("AssignProcessToJobObject").Call(job, uintptr(self))
	inJob = ok != 0 // Das Handle bleibt absichtlich offen bis zum Prozessende.
}

// killTree beendet ein Werkzeug samt dessen eigenen Unterprozessen.
func killTree(c *exec.Cmd) func() error {
	return func() error {
		k := exec.Command("taskkill.exe", "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid))
		hideWindow(k)
		if k.Run() != nil {
			return c.Process.Kill()
		}
		return nil
	}
}

var window *exec.Cmd

// openWindow öffnet ein eigenes Edge-Fenster mit eigenem Profil; es gehört zur App
// und wird mit ihr geschlossen. Ohne Edge: Standardbrowser.
func openWindow(url string) error {
	for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
		edge := filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe")
		if base != "" && exists(edge) {
			window = exec.Command(edge, "--app="+url, "--user-data-dir="+filepath.Join(dataDir(), "fenster"),
				"--no-first-run", "--window-size=1240,900", "--no-default-browser-check", "--disable-background-mode", "--hide-crash-restore-bubble")
			return window.Start()
		}
	}
	c := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)
	if inJob { // der Browser des Nutzers darf nicht mit beendet werden
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createBreakaway}
	}
	return c.Start()
}

func closeWindow() {
	if window != nil && window.Process != nil {
		_ = killTree(window)()
	}
}

func totalRAM() uint64 {
	var m struct {
		Length, Load                                                          uint32
		TotalPhys, AvailPhys, TotalPage, AvailPage, TotalVirt, AvailVirt, Ext uint64
	}
	m.Length = uint32(unsafe.Sizeof(m))
	kernel32.NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&m)))
	return m.TotalPhys
}

type videoCard struct {
	Name          string `json:"Name"`
	DriverVersion string `json:"DriverVersion"`
	DriverDate    string `json:"DriverDate"`
}

// videoCards liest Grafikkarten und Treiber aus Windows; loader = vulkan-1.dll vorhanden.
func videoCards(ctx context.Context) ([]videoCard, bool) {
	const script = `[Console]::OutputEncoding=[Text.Encoding]::UTF8
ConvertTo-Json -Compress @(Get-CimInstance Win32_VideoController | ForEach-Object { @{Name=$_.Name;DriverVersion=$_.DriverVersion;DriverDate=$(if($_.DriverDate){$_.DriverDate.ToString('dd.MM.yyyy')}else{''})} })`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-Command", script)
	hideWindow(cmd)
	cards := []videoCard{}
	if out, err := cmd.Output(); err == nil {
		_ = json.Unmarshal(out, &cards)
	}
	return cards, exists(filepath.Join(os.Getenv("SystemRoot"), "System32", "vulkan-1.dll"))
}

// pickFile zeigt den Windows-Dateidialog und liefert den Pfad (leer bei Abbruch).
func pickFile(ctx context.Context) (string, error) {
	const script = `[Console]::OutputEncoding=[Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
$d=New-Object System.Windows.Forms.OpenFileDialog
$d.Filter='Modelldateien (*.gguf;*.safetensors;*.ckpt)|*.gguf;*.safetensors;*.ckpt|Alle Dateien|*.*'
$o=New-Object System.Windows.Forms.Form -Property @{TopMost=$true}
if($d.ShowDialog($o) -eq 'OK'){[Console]::Write($d.FileName)}`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-STA", "-Command", script)
	// Kein HideWindow: sonst könnte auch der Dialog unsichtbar bleiben.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// runInstaller startet ein Setup-Programm (mit Windows-Rückfrage) und wartet darauf.
func runInstaller(ctx context.Context, path string) error {
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command",
		"$p = Start-Process -FilePath $env:FLUXGPT_SETUP -Wait -PassThru; exit $p.ExitCode")
	cmd.Env = append(os.Environ(), "FLUXGPT_SETUP="+path)
	hideWindow(cmd)
	return cmd.Run()
}

func openBrowser(url string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}
