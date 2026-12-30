# Measure the program

    kern profile app.kern
    kern build --opt=release -o demo
    kern bench --runs=10 -- ./demo

Profile runs in the interpreter and prints user function calls and
basic block visits to stderr as JSON. Inlining changes attribution.
Block visits show repeated work, not elapsed CPU time.

Use bench on a trusted, repeatable command. Each program runs once
to warm up, then once per round. Add --vs ./baseline to alternate
two programs. All runs must exit successfully with identical stdout.
Use --input=FILE before -- for a fresh stdin stream on each run.
The median includes launching the process and hashing its output.
