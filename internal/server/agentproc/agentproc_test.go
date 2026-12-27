package agentproc

import (
	"context"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func shell(t *testing.T, script string) *exec.Cmd {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	return exec.Command("sh", "-c", script)
}

func closes(t *testing.T, p *Proc, what string) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case _, open := <-p.Lines():
			if !open {
				return
			}
		case <-timeout:
			t.Fatalf("Lines did not close: %s", what)
		}
	}
}

// TestAKilledProcessEndsItsReader: a process that writes between turns, when
// nothing reads, must not keep its reader goroutine after a kill.
func TestAKilledProcessEndsItsReader(t *testing.T) {
	cmd := shell(t, "while :; do echo line; sleep 0.01; done")
	base := runtime.NumGoroutine()
	p, err := Start(cmd, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // the reader now waits to hand over a line
	p.Kill()
	for deadline := time.Now().Add(5 * time.Second); runtime.NumGoroutine() > base; {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines after Kill, %d before Start: the reader is still blocked", runtime.NumGoroutine(), base)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestALineTooLongEndsTheProcess: the reader stops at MaxLine; the process
// must end then, not block on a pipe nobody reads.
func TestALineTooLongEndsTheProcess(t *testing.T) {
	big := MaxLine/(1<<20) + 1
	p, err := Start(shell(t, "head -c "+strconv.Itoa(big<<20)+" /dev/zero | tr '\\0' a; echo; sleep 60"), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	closes(t, p, "after a line over MaxLine")
	if got := p.Stderr.Take(); !strings.Contains(got, "longer than 16 MB") {
		t.Errorf("stderr = %q, want it to say why", got)
	}
}

// TestOutputKillsTheWholeGroup: a wrapper's child that holds stdout open
// must not keep Output waiting after its context ends.
func TestOutputKillsTheWholeGroup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := Output(ctx, shell(t, "sleep 60 & wait"))
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("Output = %v after %v, want the deadline", err, time.Since(start))
	}
}

func TestOutput(t *testing.T) {
	out, err := Output(context.Background(), shell(t, "echo hi"))
	if err != nil || string(out) != "hi\n" {
		t.Fatalf("Output = %q, %v", out, err)
	}
}

func TestTrim(t *testing.T) {
	if got := Trim("aaaabcde", 4); got != "bcde" {
		t.Errorf("Trim kept %q, want the end", got)
	}
	if got := Trim("  hi  ", 100); got != "hi" {
		t.Errorf("Trim = %q", got)
	}
}

type busy struct {
	*Proc
	work bool
}

func (b *busy) Busy() bool { return b.work }

func sleeper(t *testing.T, key string) *busy {
	t.Helper()
	p, err := Start(shell(t, "sleep 60"), key, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Kill)
	return &busy{Proc: p}
}

func TestPool(t *testing.T) {
	pool := NewPool[*busy]()
	a := sleeper(t, "k1")
	pool.Put("c1", a, time.Minute)
	if got, ok := pool.Take("c1", "k1"); !ok || got != a {
		t.Fatalf("Take = %v, %v", got, ok)
	}
	pool.Put("c1", a, time.Minute)
	if _, ok := pool.Take("c1", "k2"); ok {
		t.Fatal("Take with another key gave the process")
	}
	closes(t, a.Proc, "a process with another key")

	idle, work := sleeper(t, "k"), sleeper(t, "k")
	work.work = true
	pool.Put("idle", idle, 20*time.Millisecond)
	pool.Put("work", work, 20*time.Millisecond)
	closes(t, idle.Proc, "an idle process after idleFor")
	if _, ok := pool.Take("work", ""); !ok {
		t.Fatal("a busy process ended while idle")
	}

	pool.Close()
	late := sleeper(t, "k")
	pool.Put("late", late, time.Minute)
	closes(t, late.Proc, "a process given back after Close")
}
