# Diff mode: plan

`:diff` is one buffer with one source. The work tree is one source. A commit, a
range, a branch of the stack or a PR is another. All sources use the same
renderer: inline hunks, word marks, folds, `]c [c gf ga`.

## Status

| Part | State |
|---|---|
| Work tree view: unstaged, staged, untracked, diffs inline, word marks | done, `5add81e` `de064b3` |
| Live refresh after each tool call of a session; the cursor and a Visual selection hold their lines | done, `de064b3`; run on a scratch server with a real agent |
| `s u - X` on a file, a hunk or Visual lines; `=`; `cc` `ca`; `ga` | done, `c16633a` |
| `bind(..., { ft = "diff" })`: binds for one filetype | done, `8f39592` |
| `:diff` for the work tree; `:diff turn` for the turn diff | done |
| Phase 1: `:diff <rev>` `a..b` `a...b` `@` `<branch>`, read-only ranges, header, `gf` at the head, `ga` `:comment` `:comments` `:comments send` | done; run on a scratch server, a comment sent to a real agent |
| Comments show under their lines with how far they are; a picker asks who gets them; a chat shows them as one row | done |
| Phase 2: `:diff #N`, `:stack`, `]p` `[p`, `gx`, checks and review in the header; git-only stack without `gh` or when it fails | done; `gh` tested with a fake, as `gh` gave HTTP 502 here |
| Phase 3 | plan |

`ga` always makes a comment, in the work tree too; `:comments send` gives them to a session. One term everywhere: comment.

## Commands

| Command | Source |
|---|---|
| `:diff` | the work tree |
| `:diff turn` | what the turn under the cursor changed (today's `:diff`) |
| `:diff <rev>` | one commit: `<rev>^..<rev>` |
| `:diff <a>..<b>`, `:diff <a>...<b>` | a range; `...` from the merge base |
| `:diff @` | this branch against its parent in the stack |
| `:diff #123` | PR 123, its base and head from `gh` |
| `:diff!` | read the same source again |

- `<Tab>` completes branches, tags and `#N` of open PRs.
- `<leader>g` stays the work tree.

## Keys by source

| Key | Work tree | Range or PR |
|---|---|---|
| `s u - X` `cc ca` | stage, unstage, toggle, discard; commit | off: `read-only: a range` |
| `=` `]c [c` | fold, next/previous change | same |
| `gf` `<CR>` | the file at the line | the file at the head; a read-only `git show` buffer when the checkout is another branch |
| `ga` | a comment for a session | same |
| `]p [p` | none | next/previous PR in the stack |
| `gx` | none | the PR in the browser |

`]p [p` and `gx` are the only new keys. They join `]c [c`, and `gx` is Vim's own.

## The stack

With `gh`: one call, cached for the session, run in the background.

```sh
gh pr list --author @me --json number,title,headRefName,baseRefName,state,statusCheckRollup,reviewDecision
```

A PR's parent is the PR whose head is its base. The base comes from the PR. It
is never guessed.

Without `gh`, git only. The parent of a branch is the first of:

1. its upstream, when that is a local branch;
2. the nearest local branch whose tip is an ancestor of HEAD (`git for-each-ref`, `git merge-base --is-ancestor`, the fewest commits);
3. `main` or `master`.

With 2 or 3, the header says `base guessed`. `:diff a..b` is always exact.

`:stack` (or `:diff <Tab>`) opens the picker over the stack, the work tree first:

```
 work tree
 #412 add retry      feat/retry <- feat/base   ci ok
 #409 split client   feat/base  <- main        ci fail
```

## The buffer in range mode

```
#409 split client                    main <- feat/base
5 files  +120 −34   ci fail (lint)   changes requested
```

- Love only for `ci fail`. Gold for what waits for you.
- `gh` data comes in late. It changes only the header, so nothing moves under the cursor.
- A range of several commits shows a row per commit. `<CR>` on one narrows the buffer to it, `<C-o>` widens it again.

## The review loop with agents

Read the diff, mark lines, give them to a session, see the fix come in.

- `ga` on a hunk or Visual lines adds a comment: `file:line`, the code, and a line you type. It shows under its lines; the header counts the ones to send.
- `:comments send [session]` sends them as one message: the source, then each comment. One message is one turn, so the agent fixes all of them in one pass.
- Without a name, a picker asks. First is the session that opened the diff, else the one that moved last.
- `:comments` lists them; `X` on one drops it. They stay with their source, across `]p`.
- When the session is done, the comment says so, and `:diff!` shows the fix. On another branch, the header says `head moved +2 commits` and `:diff!` reads it again.

## Phases

Ranked by daily use: one commit or range, the stack, comments to an agent, CI and
review state, comments, which session wrote a hunk.

### Phase 1: git only, no network

- `gitView.src`: the work tree, or a range.
- `:diff turn`, `:diff <rev>`, `:diff a..b`, `:diff @` with the git-only parent.
- In range mode: `s u - X cc ca` off; the header `base <- head`, `files +N −M`.
- `gf` on a range: the `git show` buffer, before `gf` turns on there.
- `ga` comments and `:comments send`.
- `<Tab>` completes branches.

Cost: one `git diff a..b` into the existing `parseDiff`, plus the header and the key gate.

### Phase 2: the stack and gh

- The stack picker, `]p [p`, `:diff #123`, `gx`.
- CI and review state in the header.
- Without `gh`, `#123` fails in one line: `gh not found: use :diff a..b`.

### Phase 3

- Review threads as muted lines under their line, folded; `zo` opens them. Read-only.
- Rows per commit in a range.
- The session that wrote a hunk, muted at the end of its header, from the server's tool calls. For a range, from commit trailers. Unknown shows nothing.

## Not now

- Side by side. Inline is the design.
- Posting review comments, approve, merge, checkout, rebase, restack. `gh` and git in a shell do these.
- Stack data from git-branchless or Graphite.
- A mode label or a banner. The header and the comment count are enough.

## Risks

- The parent guess can be wrong when two branches point at one commit. `base guessed` says so.
- `gf` on a range that is not checked out opens the wrong text until the `git show` buffer exists.
