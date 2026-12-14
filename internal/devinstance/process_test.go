package devinstance

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// sleeper starts `sleep` from the binary at bin and reaps it when it ends,
// so a stopped process does not stay as a zombie that still looks alive.
func sleeper(t *testing.T, bin string) (pid int, done <-chan struct{}) {
	t.Helper()
	cmd := exec.Command(bin, "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ch := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(ch)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-ch
	})
	return cmd.Process.Pid, ch
}

// copySleep puts a copy of sleep in dir, so its command line names dir.
func copySleep(t *testing.T, dir string) string {
	t.Helper()
	src, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep binary")
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "sleep")
	if err := os.WriteFile(dst, data, 0o700); err != nil {
		t.Fatal(err)
	}
	return dst
}

func stopped(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	case <-time.After(2 * time.Second):
		return false
	}
}

func TestDownLeavesAProcessOutsideTheInstanceAlone(t *testing.T) {
	src, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep binary")
	}
	pid, done := sleeper(t, src)

	err = Down(&Manifest{Dir: t.TempDir(), Broker: Process{PID: pid}})

	if err == nil {
		t.Fatal("Down stopped a process that does not run inside the instance directory")
	}
	if stopped(done) {
		t.Fatal("the process outside the instance was signalled")
	}
}

func TestDownStopsTheProcessesOfTheInstance(t *testing.T) {
	dir := t.TempDir()
	bin := copySleep(t, dir)
	broker, brokerDone := sleeper(t, bin)
	fake, fakeDone := sleeper(t, bin)

	if err := Down(&Manifest{Dir: dir, Broker: Process{PID: broker}, Fake: Process{PID: fake}}); err != nil {
		t.Fatal(err)
	}
	if !stopped(brokerDone) || !stopped(fakeDone) {
		t.Fatal("a process of the instance still runs")
	}
}

func TestDownAcceptsAProcessThatAlreadyEnded(t *testing.T) {
	dir := t.TempDir()
	pid, done := sleeper(t, copySleep(t, dir))
	if err := Down(&Manifest{Dir: dir, Broker: Process{PID: pid}}); err != nil {
		t.Fatal(err)
	}
	<-done

	if err := Down(&Manifest{Dir: dir, Broker: Process{PID: pid}}); err != nil {
		t.Fatalf("second Down: %v", err)
	}
}
