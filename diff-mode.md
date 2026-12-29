# :diff: the scope

`:diff` answers one question: an agent finished, is the work OK, or does it go
back? It shows only what is not pushed yet.

| When | Where |
|---|---|
| Work that is not pushed | `:diff`, one chunk at a time |
| A pull request, or a stack of them | GitHub: threads, viewed files, CI, other reviewers |
| Comments on a pull request | ask a session to read them with `gh` and fix them |

## How it works

- The base is the last commit on the branch that a remote has, so an agent's own
  commits show too. Without a remote it is `HEAD`. `:diff <base>` names another.
- One chunk is one git hunk. `]c` and `[c` move, and it opens on the chunk you left.
- `ga` puts `file:lines` in the session's prompt. Nothing else is stored.
- It holds still while agents work. `:diff!` reads it again.
- `:stage` is a separate list, to stage, discard and commit.

## Not in it

- Comments with a state, pull requests, the stack, checks and reviews. v0.1.7 had
  them; they were a weaker copy of GitHub.
- Side by side.
