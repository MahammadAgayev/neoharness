// Command neoharness works with many Claude Code sessions at once, in the
// terminal: a coordinator per workspace and the sessions it opens.
//
// The server that runs the sessions is a background process, as the tmux
// server is: the first neoharness starts it, every other one shares it, and
// it runs on after they close, until `neoharness server stop`. Each session
// keeps its Claude session id on disk, so the first turn after a new server
// continues the conversation with --resume.
package main

import (
	"cmp"
	"fmt"
	"os"
)

const usage = `neoharness — many Claude Code sessions, in the terminal

  neoharness                 open this folder's project; starts the server if it is not running
  neoharness ls              every project and its sessions, with their states; starts no server
  neoharness do <action> [KEY=VALUE...]   run an action, from this folder's project
  neoharness actions         every action do can run, with its arguments
  neoharness events [--json]   what happens, a line each: session.state, session.waiting, turn.done, artifact.written
  neoharness server start    start the server in the background
  neoharness server stop     stop the running turns and the server
  neoharness server restart  stop the server and start a new one, e.g. after an upgrade
  neoharness server status   pid, uptime, running turns, version
  neoharness server serve    run the server in this terminal
  neoharness version         the commit this neoharness was built from
  neoharness help            this text

Projects and their sessions live in ~/.neoharness/. The server log is ~/.neoharness/server.log.
neoharness hub ... is the old name of neoharness server ... and still works.
`

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "-h", "--help", "help":
			fmt.Print(usage)
			return
		case "version":
			fmt.Println(cmp.Or(version(), "unknown"))
			return
		case "ls":
			if err := cmdLs(); err != nil {
				fmt.Fprintln(os.Stderr, "neoharness: "+err.Error())
				os.Exit(1)
			}
			return
		case "do", "actions", "events":
			var err error
			switch os.Args[1] {
			case "do":
				err = cmdDo(os.Args[2:])
			case "actions":
				err = cmdActions()
			default:
				err = cmdEvents(os.Args[2:])
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, "neoharness: "+err.Error())
				os.Exit(1)
			}
			return
		case "server", "hub":
			if err := cmdServer(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "neoharness: "+err.Error())
				os.Exit(1)
			}
			return
		}
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err := cmdTUI(); err != nil {
		fmt.Fprintln(os.Stderr, "neoharness: "+err.Error())
		os.Exit(1)
	}
}
