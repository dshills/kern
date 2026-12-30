# Keep a compiler session open

    kern dev --stdio --affected --explain

Send check, test or run followed by a newline. Read one JSON reply per
request. Inspect ok and diagnostics each time. For test replies inspect
result.tests and result.selection.reasons to see what ran and why.
Save complete edits between requests. Recheck after applying fixes.

Use kern version to discover schema versions. Use kern guide costs
for evidence to attach to a review. Report skipped tests explicitly.
