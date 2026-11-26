package caddy

import (
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHelperProcess is not a real test: it is the child process started by
// the tests below, selected through CPM_TEST_HELPER.
func TestHelperProcess(t *testing.T) {
	switch os.Getenv("CPM_TEST_HELPER") {
	case "exit3":
		os.Exit(3)
	case "wait-term":
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGTERM)
		select {
		case <-ch:
			os.Exit(0)
		case <-time.After(30 * time.Second):
			os.Exit(2)
		}
	}
}

func startHelper(t *testing.T, mode string) *Process {
	t.Helper()
	t.Setenv("CPM_TEST_HELPER", mode)
	p, err := StartProcess([]string{os.Args[0], "-test.run=^TestHelperProcess$"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProcessUnexpectedExit(t *testing.T) {
	p := startHelper(t, "exit3")
	select {
	case <-p.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("process did not exit")
	}
	if err := p.Err(); err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("err = %v", err)
	}
}

func TestProcessStopForwardsSIGTERM(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGTERM bestaat niet op Windows")
	}
	p := startHelper(t, "wait-term")
	time.Sleep(200 * time.Millisecond)
	if err := p.Stop(10 * time.Second); err != nil {
		t.Fatalf("stop: %v", err)
	}
}

func TestProcessStopKillsAfterTimeout(t *testing.T) {
	t.Setenv("CPM_TEST_HELPER", "")
	p, err := StartProcess(sleepCommand())
	if err != nil {
		t.Skip("geen sleep-commando beschikbaar")
	}
	start := time.Now()
	_ = p.Stop(500 * time.Millisecond)
	if time.Since(start) > 5*time.Second {
		t.Fatal("process was not killed")
	}
	select {
	case <-p.Done():
	default:
		t.Fatal("process still running")
	}
}

func sleepCommand() []string {
	if runtime.GOOS == "windows" {
		return []string{"powershell", "-NoProfile", "-Command", "Start-Sleep 30"}
	}
	return []string{"sh", "-c", "trap '' TERM; sleep 30"}
}

func TestConfigPath(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"}, "/etc/caddy/Caddyfile"},
		{[]string{"caddy", "run", "--config=/x/Caddyfile"}, "/x/Caddyfile"},
		{[]string{"caddy", "run", "--resume"}, ""},
		{[]string{"caddy", "run", "--config"}, ""},
	} {
		if got := ConfigPath(tc.args); got != tc.want {
			t.Errorf("ConfigPath(%v) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestEnsureBootstrap(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "etc", "caddy")
	path := filepath.Join(dir, MainFile)
	if err := EnsureBootstrap(path, "localhost:2019"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "{\n\tadmin localhost:2019\n}\n" {
		t.Fatalf("bootstrap: %v %q", err, b)
	}

	if err := os.WriteFile(path, []byte(":80 {\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureBootstrap(path, "localhost:2019"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != ":80 {\n}\n" {
		t.Fatalf("existing Caddyfile overwritten: %q", b)
	}
}
