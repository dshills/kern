# Measure the program

    kern profile app.kern
    kern build --opt=release -o demo
    kern bench --runs=10 -- ./demo

Profile prints user function calls and basic block visits to stderr
as JSON. The Go driver uses the interpreter. The Kern-built driver
instruments a native executable. Inlining changes attribution.
Use bench for elapsed time.

Use bench on a trusted, repeatable command. Each program runs once
to warm up, then once per round. Add --vs ./baseline to alternate
two programs. All runs must exit successfully with identical stdout.
Use --input=FILE before -- for a fresh stdin stream on each run.
The median includes launching the process and hashing its output.
The JSON report lists each command, samples_ns in run order, median_ns
and a shared stdout_sha256. Each command has a one-minute timeout.
