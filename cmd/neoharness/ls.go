package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/MahammadAgayev/neoharness/internal/client"
	"github.com/MahammadAgayev/neoharness/internal/scripting"
	"github.com/MahammadAgayev/neoharness/internal/shared/protocol"
)

// cmdLs is `neoharness ls`: every project and its sessions, as `tmux ls`
// lists the server's sessions. It starts no server.
func cmdLs() error {
	c := client.Find()
	if c.Ping() != nil {
		return errors.New("no server is running")
	}
	ws, err := c.Workspaces()
	if err != nil {
		return err
	}
	sessions := map[string][]protocol.SessionView{}
	for _, w := range ws {
		if sessions[w.Name], err = c.Sessions(w.Name); err != nil {
			return err
		}
	}
	home, _ := os.UserHomeDir()
	listSessions(os.Stdout, ws, sessions, home, time.Now())
	return nil
}

// listSessions writes the projects, the last used first, each with its
// sessions and their state. Resolved sessions are only counted.
func listSessions(out io.Writer, ws []protocol.WorkspaceView, sessions map[string][]protocol.SessionView, home string, now time.Time) {
	if len(ws) == 0 {
		fmt.Fprintln(out, "no projects yet")
		return
	}
	ws = slices.Clone(ws)
	slices.SortStableFunc(ws, func(a, b protocol.WorkspaceView) int { return b.LastUsed.Compare(a.LastUsed) })
	for i, w := range ws {
		if i > 0 {
			fmt.Fprintln(out)
		}
		fmt.Fprintf(out, "%s  %s\n", w.Shown(), scripting.ShortDir(w.Pin, home))
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		resolved := 0
		for _, v := range sessions[w.Name] {
			if v.State == protocol.StateResolved {
				resolved++
				continue
			}
			row := "  " + v.Name + "\t" + string(v.State) + "\t" + scripting.Ago(now.Sub(v.UpdatedAt))
			if why := waitingFor(v); why != "" {
				row += "\t" + why
			}
			fmt.Fprintln(tw, row)
		}
		tw.Flush()
		if resolved > 0 {
			fmt.Fprintf(out, "  %d resolved\n", resolved)
		}
	}
}

// waitingFor is what a waiting session waits for, in one short line.
func waitingFor(v protocol.SessionView) string {
	if v.State != protocol.StateWaiting {
		return ""
	}
	why := v.Waiting
	if p := v.Permission; p != nil {
		why = "permission · " + p.Tool + "  " + p.Detail
	}
	why = strings.Join(strings.Fields(why), " ")
	if r := []rune(why); len(r) > 60 {
		why = string(r[:59]) + "…"
	}
	return why
}
