package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/MahammadAgayev/neoharness/api/model"
	"github.com/MahammadAgayev/neoharness/api/serverapi"
)

// serverClient is the running server's client; these commands start no server.
func serverClient() (*serverapi.Client, error) {
	c := serverapi.Find()
	if c.Ping() != nil {
		return nil, errors.New("no server is running")
	}
	return c, nil
}

// cmdDo is `neoharness do <action> [KEY=VALUE...]`. It runs from the
// project of this folder, when it has one.
func cmdDo(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: neoharness do <action> [KEY=VALUE...]; neoharness actions lists them")
	}
	c, err := serverClient()
	if err != nil {
		return err
	}
	acts, err := c.Actions()
	if err != nil {
		return err
	}
	var types map[string]string
	if i := slices.IndexFunc(acts, func(a model.Action) bool { return a.Name == args[0] }); i >= 0 {
		types = acts[i].Args
	}
	in, err := model.ParseArgs(args[1:], types)
	if err != nil {
		return err
	}
	call := serverapi.Call{Name: args[0], Args: in}
	if dir, err := projectDir(); err == nil {
		ws, _ := c.Workspaces()
		call.Project = projectOf(ws, dir)
	}
	out, err := c.Do(call)
	if err != nil {
		return err
	}
	if s := strings.TrimSpace(string(out)); s != "{}" && s != "null" && s != "" {
		fmt.Println(s)
	}
	return nil
}

// projectOf is the project pinned to dir, or "". The server pins the path
// with its links followed, as /var is /private/var on macOS.
func projectOf(ws []model.WorkspaceView, dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	if i := slices.IndexFunc(ws, func(w model.WorkspaceView) bool { return w.Pin == dir }); i >= 0 {
		return ws[i].Name
	}
	return ""
}

// cmdActions is `neoharness actions`: what do can run.
func cmdActions() error {
	c, err := serverClient()
	if err != nil {
		return err
	}
	acts, err := c.Actions()
	if err != nil {
		return err
	}
	listActions(os.Stdout, acts)
	return nil
}

func listActions(out io.Writer, acts []model.Action) {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tWHERE\tARGS\tTITLE")
	for _, a := range acts {
		var args []string
		for _, k := range slices.Sorted(maps.Keys(a.Args)) {
			args = append(args, k+":"+a.Args[k])
		}
		where := a.Where
		// "hub" is the server's name on the wire, from before the rename.
		if where == "hub" {
			where = "server"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", a.Name, where, strings.Join(args, " "), a.Title)
	}
	tw.Flush()
}

// cmdEvents is `neoharness events [--json]`: the signals as they happen,
// one line each, until the server stops.
func cmdEvents(args []string) error {
	asJSON := slices.Contains(args, "--json")
	c, err := serverClient()
	if err != nil {
		return err
	}
	// Subscribe first, so no change falls between the seed and the stream.
	ch, err := c.Updates(context.Background())
	if err != nil {
		return err
	}
	var tr model.SignalTracker
	ws, err := c.Workspaces()
	if err != nil {
		return err
	}
	for _, w := range ws {
		if vs, err := c.Sessions(w.Name); err == nil {
			tr.Seed(w.Name, vs)
		}
	}
	for u := range ch {
		for _, s := range tr.Next(u) {
			printSignal(os.Stdout, s, asJSON)
		}
	}
	return nil
}

func printSignal(out io.Writer, s model.Signal, asJSON bool) {
	if asJSON {
		b, _ := json.Marshal(s)
		fmt.Fprintln(out, string(b))
		return
	}
	line := s.Name + "  " + s.Project
	if s.Session != "" {
		line += "/" + s.Session
	}
	switch {
	case s.Artifact != "":
		line += "  " + s.Artifact
	case s.Name == model.SignalState:
		old := string(s.Old)
		if old == "" {
			old = "new"
		}
		line += "  " + old + " → " + string(s.New)
	case s.Why != "":
		line += "  " + s.Why
	}
	fmt.Fprintln(out, line)
}
