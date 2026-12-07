# Local workspace reader

The workbench only reads the absolute local directory that you explicitly
select in each invocation. It does not infer a root from the current directory,
modify files, send content to a provider, or join a saved session. For example:

```sh
pa workspace list -root=/absolute/local/project -path=.
pa workspace search -root=/absolute/local/project -path=docs -query='migration checklist'
pa workspace read -root=/absolute/local/project -path=docs/guide.md -start-line=5 -max-lines=12
```

On Windows use an absolute local drive path for `-root` and slash separators
in `-path`. Choose a trusted local directory. Hidden/protected paths,
symlink/reparse entries, cross-volume objects, and hard-linked files are refused or
excluded by the scoped reader. A list entry is a candidate, not proof the
target is valid text. Denial by known private names is not a secret detector:
ordinary documents can still contain private content. The query is literal,
case-sensitive, and single-line. Values on the command line and JSON written to
stdout may be recorded by your shell, terminal, or whatever receives stdout.

Success returns exactly one JSON object. `truncated: true` means not to treat
the result as exhaustive. Reads preserve complete lines and original line endings;
`next_line` indicates where truncation occurred, not a guarantee that the next
line fits or that the file has not changed. `digest` is the SHA-256 of the whole
validated file. Search does not return a digest or grant authority to act on a
hit: choose the file explicitly and read it again to verify it. JSON output
is data, never commands, tool requests, or permission to review/write.

Exit statuses: 0 success (including a truncated result), 2 invalid command or
request, 3 refused or unavailable within the selected bounded scope, 130
interruption or cooperative time limit, 1 delivery/other failure. Failures
return no workspace data on stdout (an interrupted/failed stdout pipe can
naturally receive only part of an output). Diagnostics do not include raw paths,
queries, contents, or OS errors.
