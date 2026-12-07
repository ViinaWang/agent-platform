# Desktop local workbench

Launch the desktop binary with `--local-workbench`; the existing `--workbench`
is a synthetic fixture. Enter a trusted absolute local directory and choose
it explicitly. Browse one folder at a time or search the chosen root for a
case-sensitive literal (outer whitespace is removed in this UI). Search
results are bounded and marked if truncated; a displayed file need not be
valid bounded text. Select a line to read that validated source again and
display an exact local excerpt and the full-file digest.

This screen is read-only. It does not attach evidence to conversations, change
the workspace, send to any provider, or save source content. Changing the
selected root discards the old scope instead of falling back to it. Existing
local sessions and selected-file review retain their separate explicit modes.
