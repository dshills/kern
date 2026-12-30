# Read, edit or transfer a value

A view lends read access. An edit lends exclusive access. Both end
when the borrow ends. Passing a non-copyable owner by value moves it.
The compiler tracks which values must be destroyed on each exit path.

    func increment(n: edit[u64]) {
        n = n + 1u64
    }

Call increment(count) with a mutable local. Replacing edit with view
makes the assignment invalid. Ask who can access a value on a line.

    kern explain-ownership --line=5 app.kern
    kern show-copies app.kern
