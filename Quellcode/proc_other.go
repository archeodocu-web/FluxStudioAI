//go:build !windows

// Nur für Entwicklung und Tests.
package main

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
)

func hideWindow(*exec.Cmd) {}
func bindChildren()        {}
func closeWindow()         {}
func killTree(c *exec.Cmd) func() error {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
}
func openWindow(url string) error { return exec.Command("xdg-open", url).Start() }
func totalRAM() uint64            { return 64 << 30 }

type videoCard struct{ Name, DriverVersion, DriverDate string }

func videoCards(context.Context) ([]videoCard, bool) { return []videoCard{}, false }
func pickFile(context.Context) (string, error)       { return "", errors.New("nur unter Windows") }

func runInstaller(ctx context.Context, path string) error {
	return exec.CommandContext(ctx, path).Run()
}

func openBrowser(url string) error { return exec.Command("xdg-open", url).Start() }
