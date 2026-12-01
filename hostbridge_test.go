package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInLinglong(t *testing.T) {
	t.Setenv("LINGLONG_APPID", "")
	if inLinglong() {
		t.Fatal("expected false without LINGLONG_APPID")
	}
	t.Setenv("LINGLONG_APPID", "cn.org.linyaps.builder.desktop")
	if !inLinglong() {
		t.Fatal("expected true with LINGLONG_APPID")
	}
}

func TestBuilderCommandLocal(t *testing.T) {
	t.Setenv("LINGLONG_APPID", "")
	a := &App{}
	cmd, err := a.builderCommand("build", "/tmp/proj", false, "build", "linglong.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cmd.name != "ll-builder" {
		t.Fatalf("name = %q", cmd.name)
	}
	if cmd.dir != "/tmp/proj" {
		t.Fatalf("dir = %q", cmd.dir)
	}
	if got := strings.Join(cmd.args, " "); got != "build -f linglong.yaml" {
		t.Fatalf("args = %q", got)
	}
	if cmd.unit != "" {
		t.Fatalf("unit = %q", cmd.unit)
	}
}

func TestBuilderCommandHost(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LINGLONG_APPID", "cn.org.linyaps.builder.desktop")
	a := &App{}
	cmd, err := a.builderCommand("run", "/home/u/proj", true, "run", "linglong.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cmd.name != "systemd-run" {
		t.Fatalf("name = %q", cmd.name)
	}
	if cmd.dir != "" {
		t.Fatalf("dir should be empty, got %q", cmd.dir)
	}
	if !strings.HasPrefix(cmd.unit, "llbuilder-run-") {
		t.Fatalf("unit = %q", cmd.unit)
	}

	script := filepath.Join(home, ".local", "share", "linglong-builder-desktop", "host-run.sh")
	if st, err := os.Stat(script); err != nil || st.Mode()&0o111 == 0 {
		t.Fatalf("host runner not executable: %v", err)
	}
	if buf, err := os.ReadFile(script); err != nil || string(buf) != hostRunnerScript {
		t.Fatalf("host runner content mismatch: %v", err)
	}

	args := strings.Join(cmd.args, " ")
	for _, want := range []string{
		"--user", "--wait", "--pipe", "--collect",
		"--unit=" + cmd.unit, "/bin/sh", script,
		"run /home/u/proj linglong.yaml 1",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("args missing %q: %q", want, args)
		}
	}
}

func TestFilterHostChatter(t *testing.T) {
	in := "Running as unit: x\nFinished with result: success\nhello\nMemory peak: 1M\nworld\n"
	if got := filterHostChatter(in); got != "hello\nworld\n" {
		t.Fatalf("filterHostChatter = %q", got)
	}
	if !isHostChatter("Service runtime: 4ms") {
		t.Fatal("expected chatter")
	}
	if isHostChatter("Successfully build app") {
		t.Fatal("unexpected chatter")
	}
}

func TestHostDataDirXDGUnderHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	xdg := filepath.Join(home, "xdg-data")
	t.Setenv("XDG_DATA_HOME", xdg)
	got, err := hostDataDir()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(xdg, "linglong-builder-desktop")
	if got != want {
		t.Fatalf("hostDataDir = %q, want %q", got, want)
	}
}

func TestHostDataDirXDGOutsideHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "/var/tmp/xdg-data")
	got, err := hostDataDir()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".local", "share", "linglong-builder-desktop")
	if got != want {
		t.Fatalf("hostDataDir = %q, want %q", got, want)
	}
}

func TestBuilderCommandHostForwardsEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LINGLONG_APPID", "cn.org.linyaps.builder.desktop")
	t.Setenv("DISPLAY", ":7")
	t.Setenv("XAUTHORITY", "/run/linglong/Xauthority")
	t.Setenv("LANG", "zh_CN.UTF-8")

	a := &App{}
	cmd, err := a.builderCommand("run", "/home/u/proj", false, "run", "linglong.yaml")
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(cmd.args, "\x00")
	if !strings.Contains(args, "--setenv=DISPLAY=:7") {
		t.Fatalf("DISPLAY not forwarded: %q", args)
	}
	if !strings.Contains(args, "--setenv=LANG=zh_CN.UTF-8") {
		t.Fatalf("LANG not forwarded: %q", args)
	}
	if strings.Contains(args, "XAUTHORITY") {
		t.Fatalf("XAUTHORITY must not be forwarded (container path): %q", args)
	}
	if !strings.Contains(hostRunnerScript, "XAUTHORITY") {
		t.Fatal("host-run.sh should normalize XAUTHORITY")
	}
}
