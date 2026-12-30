# Test an edit

Define func test_name() in app_test.kern in the same module.
Use expect(condition) for assertions. From the project directory run

    kern dev --once
    kern dev --affected --explain

The second command watches for changes. Use selection for isolated
tests. Rerun the full suite when files, time or external state matter.
With Clang, kern test --human also exercises native builds.

For a failing property, kern test --capture saves a reduced input.
Reuse the printed --replay command to reproduce the exact case.
