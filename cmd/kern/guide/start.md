# Start a project

    kern doctor
    kern new hello
    cd hello
    kern check
    kern dev --once
    kern run

Expect one passing test and 42. Try changing the last reading in the
program. Why does the test still pass? It supplies its own input.

The starter uses a kern.mod manifest, app.kern and app_test.kern.
The interpreter works without Clang. For a native build use kern build.
Run kern guide --search TERM to find a topic, or kern help for flags.
