package lua

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"
)

func (e *Engine) luaExec(l *lua.LState) int {
	w := e.waiting
	if w == nil || w.thread != l || e.reading {
		return failure(l, errors.New("exec needs a server callback"))
	}
	return runCommand(l, w.parent(), func(run func()) {
		w.release()
		defer w.acquire()
		run()
	})
}

// runCommand reads Lua arguments before waiting so the runtime can run another callback.
func runCommand(l *lua.LState, ctx context.Context, wait func(func())) int {
	list, opts := l.CheckTable(1), l.OptTable(2, l.NewTable())
	var argv []string
	for i := 1; i <= list.Len(); i++ {
		arg, ok := list.RawGetInt(i).(lua.LString)
		if !ok {
			return failure(l, errors.New("exec arguments must be strings"))
		}
		argv = append(argv, string(arg))
	}
	if len(argv) == 0 || argv[0] == "" {
		return failure(l, errors.New("exec needs a command"))
	}
	seconds := 30.0
	if raw := opts.RawGetString("timeout"); raw != lua.LNil {
		n, ok := raw.(lua.LNumber)
		if !ok || n <= 0 || n > 3600 || math.IsNaN(float64(n)) {
			return failure(l, errors.New("timeout must be between 0 and 3600 seconds"))
		}
		seconds = float64(n)
	}
	var env []string
	if values, ok := opts.RawGetString("env").(*lua.LTable); ok {
		env = os.Environ()
		values.ForEach(func(k, v lua.LValue) { env = append(env, k.String()+"="+v.String()) })
	}
	dir, input := lua.LVAsString(opts.RawGetString("cwd")), lua.LVAsString(opts.RawGetString("stdin"))
	var result map[string]any
	var err error
	wait(func() {
		ctx, cancel := context.WithTimeout(ctx, time.Duration(seconds*float64(time.Second)))
		defer cancel()
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		stdout, stderr := &limitedOutput{}, &limitedOutput{}
		cmd.Dir, cmd.Env, cmd.Stdin = dir, env, strings.NewReader(input)
		cmd.Stdout, cmd.Stderr, cmd.WaitDelay = stdout, stderr, time.Second
		if err = cmd.Start(); err != nil {
			return
		}
		waitErr := cmd.Wait()
		result = map[string]any{"ok": waitErr == nil, "code": cmd.ProcessState.ExitCode(),
			"stdout": stdout.String(), "stderr": stderr.String(), "timed_out": ctx.Err() == context.DeadlineExceeded}
	})
	if err != nil {
		return failure(l, err)
	}
	l.Push(ViaJSON(l, result))
	return 1
}

type limitedOutput struct{ buf bytes.Buffer }

func (b *limitedOutput) Write(p []byte) (int, error) {
	n := min(len(p), (1<<20)-b.buf.Len())
	_, _ = b.buf.Write(p[:n])
	return len(p), nil
}

func (b *limitedOutput) String() string { return b.buf.String() }
