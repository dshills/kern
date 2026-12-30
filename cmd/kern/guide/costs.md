# Check the cost of a change

From the starter project inspect the total function.

    kern show-reach --opt=release --root=samples.total app.kern
    kern show-bounds-checks app.kern
    kern show-allocations app.kern

The budget on total allows zero allocation sites. In a project with a
committed kern.gate.json, run kern gate --human to compare reachable
sites against the baseline. Review any new sites before updating it.
A site may run many times or never. Measure runtime effects separately.
