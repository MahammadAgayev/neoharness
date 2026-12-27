package main

import (
	"cmp"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	t.Setenv("NEOHARNESS_TEST_MAIN", "1")
	t.Setenv("NEOHARNESS_HOME", shortHome(t))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"-h"}, 0, "Available Commands:"},
		{[]string{"--help"}, 0, "Available Commands:"},
		{[]string{"help"}, 0, "Available Commands:"},
		{[]string{"server", "--help"}, 0, "restart"},
		{[]string{"events", "--help"}, 0, "--json"},
		{[]string{"do", "--help"}, 0, "KEY=VALUE"},
		{[]string{"version"}, 0, cmp.Or(version(), "unknown")},
		{[]string{"bogus"}, 2, `unknown command "bogus"`},
		{[]string{"server", "status"}, 1, "no server is running"},
		{[]string{"events", "--json"}, 1, "no server is running"},
	}
	for _, tc := range tests {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			out, err := exec.Command(exe, tc.args...).CombinedOutput()
			code := 0
			if err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Fatal(err)
				}
				code = exit.ExitCode()
			}
			if code != tc.code || !strings.Contains(string(out), tc.want) {
				t.Fatalf("exit %d, output %q; want exit %d and %q", code, out, tc.code, tc.want)
			}
		})
	}
}
