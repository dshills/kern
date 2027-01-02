# Standard Library

The kern standard library is embedded in the `kern` binary from [`std/`](../std/).
Core containers use [audited unsafe operations](unsafe-audit.md).
Higher-level containers such as `HashSet` reuse that storage through safe APIs.
Many container and String operations have [fallible alternatives](reports/fallible-alloc.md)
that return `Err(OutOfMemory)`. Check each API before relying on recovery.
For example, `fs.walk`, `Walker.next`, `cli.flag`, and `cli.value` can trap
on allocation failure. In a Wasm library, reachable calls that need the
system allocator fail at compile time with `WASM_UNAVAILABLE`, even when
the API has a `try_` prefix.

The [freestanding inventory](reports/freestanding-availability.md) lists
functions that reach hosted-only runtime entries in the test corpus.
It covers only the code compiled there. A generic function may need a host
for some element types and work on bare metal for others. Run
`kern check --env=freestanding` on your program to check its dependencies.

## Sorting (`std/sort`)

`sort.by[T](items, less)` sorts an editable slice of Copy values in place.
The comparator must define a strict weak ordering. If floating-point inputs
can include NaNs, place all NaNs together before or after the numbers.
Using `a < b` alone can leave the numbers out of order.

Iterative pattern-defeating
quicksort falls back to heapsort for O(n log n) worst-case time and uses
constant extra space. Equal values may change order.

```kern
module ordering
import "std/sort"

func earlier(a: u64, b: u64) -> bool { return a < b }

func order(times: edit[Vec[u64]]) {
    sort.by[u64](times.as_edit(), earlier)
}
```

See [kroute](../examples/kroute/README.md) for numeric keys and
[kload](../examples/kload/README.md) for multi-field event ordering.

## Ordered search (`std/search`)

Use the same comparator as `sort.by` on a sorted view of Copy values.
`lower_bound` finds the first possible insertion index, `upper_bound` the
index past the last equivalent element, and `binary_search` returns the first
equivalent index as an `Option[usize]`. The bounds can equal the slice length.
`r := search.equal_range(xs, key, less)` gives both bounds. The slice
`xs[r.lo:r.hi]` contains all matches. If no element matches, both bounds
equal the insertion index and `r.is_empty()` is true.
Each search uses logarithmically many comparisons and allocates nothing.

## Queues

- `collections.Heap[T].new(less)` in `std/collections` is a priority queue for
  Copy values. If `less(a, b)` is true, `a` comes out first. Use a sequence
  number as the last comparison key for predictable ties. `peek()` and
  `pop()` return `None` when empty. `try_push` preserves the heap on failure.
  When the values are already in a vector, `collections.Heap[T].from_vec(items, less)`
  takes ownership of the vector and builds the heap in linear time. It reuses
  the existing storage, including spare capacity, and makes at most two
  comparisons per element on average.
  `replace_top(value)` returns the previous root and restores heap order
  without allocating. An empty heap stays empty and returns `None`.
  To keep the largest k values, build a min-heap from the first k and
  replace the root only when the next value is larger.
- `std/map` provides `Hashable` implementations for `u8`, `u32`, `u64`,
  `usize`, `i64` and `str.String`. Both maps and sets use this interface.
  When an equal key already exists, `Map.insert` keeps the original key,
  drops the incoming key and returns the old value in `Some`.
- `deque.Deque[T].new()` in `std/deque` accepts move-only elements.
  Use `with_capacity(n)` to prepare exactly n slots in O(n) time or
  `try_with_capacity(n)` to handle allocation failure. Zero slots cost
  no allocation. `capacity()` reports the number of slots before growth.
  `push_front`, `push_back`, `pop_front` and `pop_back` take amortized
  constant time. The fallible pushes consume the argument even on failure.
  For `Copy` elements, `peek_front()` and `peek_back()` return a copy in
  `Some`, or `None` for an empty deque. Neither removes the element.
  Pop explicitly if destruction order matters. The deque drops remaining
  values from the highest occupied slot index to the lowest. This runs
  back to front when the occupied slots form a single unwrapped range.
  Even an empty deque needs the system allocator for cleanup. For a byte
  queue in Wasm, use `ring.Ring`.
- `ring.Ring.new(storage)` in `std/ring` queues bytes in a fixed buffer.
  Pass the same storage to each read or write. For a partial writer, use
  `peek` to copy the next `n` bytes. Check that the writer accepted at most
  `n` bytes before calling `discard` with its count. A larger count could
  remove bytes the writer never saw.
  If the writer blocks, leave the bytes queued and retry later.
  For direct transfers, slice the same storage with `front()` for output
  or `back()` for input. Check each count against the span length, then
  call `discard(k)` after writing or `commit(n)` after reading. Get fresh
  spans after each change. The ring works in Wasm. The
  [hosted relay example](../tests/run/ring_relay.kern) shows how to handle partial writes.

## Lexical paths (`std/path`)

`basename`, `dirname` and `extension` borrow bytes from the original path.
Trailing slashes are ignored. `dirname("file")` is empty. `extension(".env")`
is empty and `extension(".env.local")` is `.local`.
`is_absolute` checks for a leading slash.

`join` and `normalize` return owned strings and have fallible `try_` forms.
An absolute second argument to `join` replaces the base. An empty one leaves
it unchanged. `normalize` collapses repeated slashes, resolves dot components
lexically and returns `.` for an empty path. Use `io.canonicalize` to follow
symbolic links. Neither joining nor normalizing guarantees confinement to a
directory.

## Command-line options (`std/cli`)

Define flags with `cli.flag` and options requiring a value with `cli.value`.
Use `cli.try_flag` and `cli.try_value` to handle allocation failures when
copying long names. A short name longer than one byte still traps.
Both take a Copy identifier, a one-byte short name and a long name. Use
an empty name to omit either spelling. The [scanner example](../std/cli.kern)
uses a union for the identifiers so the compiler checks every match arm.

Start `cli.Scanner.new(1usize)` after the program name. Each `next` call
returns one option, positional argument or error. Read the returned spans
with `cli.text` against the original argument vector. Scanning itself does
not allocate. A value option consumes any following argument if its value
is detached, even `--`. Otherwise `--` ends option parsing. For example,
`-nj4` means the flag `n` followed by option `j` with value `4`.

## Signed numbers and delimiters (`std/str`)

`str.parse_i64` accepts ASCII decimal digits with an optional leading sign.
Whitespace, missing digits and values outside the signed 64-bit range return
`None`. Leading zeros are allowed.

`str.split_once(s, delimiter)` returns the byte bounds of the first match.
For `Some(b)`, the two parts are `s[0usize:b.lo]` and `s[b.hi:len(s)]`.
An empty or absent delimiter returns `None`. Both functions avoid allocation.

## Byte views (`std/bytes`)

`compare` orders unsigned bytes lexicographically. `equal_fold_ascii` ignores
ASCII letter case and compares all other bytes exactly. `reverse_find_byte`
and `reverse_find` return the last matching index as an option. An empty
needle matches at the end for `reverse_find`. The `count` function counts
non-overlapping matches from the left and returns zero for an empty needle.
These operations accept embedded zeros and allocate no storage.

`common_prefix_len(a, b)` and `common_suffix_len(a, b)` count matching bytes
from either end without allocating. The matches can overlap. For example,
`"aaa"` and `"aa"` share two bytes at each end. To isolate a changed region,
compute the prefix length first and compare the suffixes of the remaining
slices. Both lengths count raw bytes and can split a UTF-8 character.

Use `cur := bytes.RunCursor.new()` to scan consecutive equal bytes without
copying. Each call to `cur.next(input)` returns `Some(run)` with the byte
in `run.value` and its range in `input[run.lo:run.hi]`. For example,
`"aaabb"` gives two runs of lengths 3 and 2, followed by `None`.
Save `cur.at` to resume later on the same input. Starting inside a run
returns just the remaining bytes of that run.

## Packed bits (`std/bitset`)

`bitset.BitSet.new(n)` creates a fixed-length set of cleared bits.
`try_new` reports allocation failure. `get`, `set` and `clear` require an
index below `len()`. Starting at `i`, `next_set(i)` finds the first set bit
and `next_clear(i)` finds the first clear bit. Both include `i` and return
`None` if no matching index exists. `count()` counts the set bits and
`clear_all()` resets them without changing the length. Use
`count_range(lo, hi)` to count set bits from `lo` up to but excluding `hi`.
An empty range returns zero. Reversed ranges and endpoints beyond `len()`
trap with `bounds`.

For sets of equal length, `a.union_with(b)`, `a.intersect_with(b)` and
`a.difference_with(b)` update `a` in place without allocating. The last
operation removes the bits set in `b`. Use `a.intersects(b)` to check for
a shared bit without modifying either set. All four return
`Err(LengthMismatch)` before changing any bits if the lengths differ.

## Dependency graphs (`std/graph`)

`graph.Sorter.new()` creates reusable storage for iterative dependency walks.
Node `i` needs the nodes in `prereqs[offsets[i]:offsets[i + 1]]`.
The offsets start at zero and end at the number of edges. Both calls check
the entire representation and report malformed indices.

- `sort(offsets, prereqs)` visits every node, including disconnected components.
- `closure(offsets, prereqs, roots)` visits only the nodes needed by the given roots.

Read `order()` after success to get prerequisites first. After a cycle
error, `cycle()` lists the loop without repeating its first node. A cycle
outside the requested closure is only reported by a full sort. To reject
all cycles before planning selected targets, run the full sort first.

For Wasm libraries or fixed storage, use
`graph.closure_into(offsets, prereqs, roots, state, next, path, sorted)`.
Supply a `u8` slice for `state` and three `usize` slices for the other buffers.
Each needs one entry per graph node. Empty roots need no storage.
Read `sorted[0:count]` on `Ok(count)` or `path[loop.from:loop.to]` on
`Cyclic(loop)`. The function checks the graph and roots before reporting
`Short(nodes)`. Invalid input and short buffers leave storage unchanged.
You can reuse all four buffers without clearing them.

Wasm libraries cannot use `Sorter`, `Distances`, `transpose` or `DisjointSets`
because they need the system allocator. For shortest paths with caller-owned
storage, use `graph.distances_into(offsets, targets, sources, dist, queue)`.
Provide two `usize` buffers with one slot per node. Each search sets
`dist[v]` to the minimum edge count from any source or `graph.unreached`.
An empty source list still requires both buffers and marks every node
unreachable. Invalid graphs, invalid sources and short buffers leave both
buffers untouched. You can reuse them without clearing them first.

For shortest paths in an unweighted graph, create `d := graph.Distances.new()`
and call `d.measure(offsets, targets, source)`. The search follows outgoing
edges in the listed direction. List each edge twice for an undirected graph,
once from each end. After success, `d.to(node)` returns the minimum number
of edges in `Some`, including zero for the source. It returns `None` for an
unreachable or out-of-range node, before the first search and after a failed
search. A bad edge target gives `BadPrereq(index)` and an invalid source
gives `BadRoot(0)`. Each search takes O(V + E) time and reuses O(V) storage.

For the minimum distance from any of several sources, use
`d.measure_many(offsets, targets, sources)`. A single search visits each
reachable node once. Repeated sources have no effect. An empty list leaves
every node unreachable. `BadRoot(i)` identifies the first invalid source
by its position in the list.

To find distances **to** one destination, reverse the edges first with
`back := graph.transpose(offsets, targets)?`, then call
`d.measure(back.offsets(), back.targets(), destination)`. The result owns
its arrays and preserves duplicate edges, self-edges and isolated nodes.
Each reversed list is ordered by original source index.

For undirected connectivity, `graph.DisjointSets.try_new(n)` creates one
set per node in `0..n`. No later operation allocates. `join(a, b)` returns
`Ok(true)` when it merges two sets. The larger set keeps its representative,
with ties going to the first argument's set. Use `same(a, b)` for membership,
`find(v)` for the representative, `size(v)` for the component size and
`count()` for the number of components. Lookups need edit access because
they shorten paths. An invalid index returns `BadNode` without changing
the sets.

## ASCII and hexadecimal bytes

`std/ascii` tests individual bytes for letters, digits, whitespace and
printable characters. `to_lower` and `to_upper` return a single byte.
`lowercase` and `uppercase` modify an editable slice in place. All four
leave non-ASCII bytes unchanged.

`std/hex` encodes to lowercase with `encode` or uppercase with
`encode_upper`. The decoder accepts either case and requires two digits
per byte with no whitespace. All three operations return the number of
bytes written. Invalid input or insufficient output space returns `None`
and leaves the destination untouched.

## CSV records (`std/csv`)

Create a `Reader` with a delimiter byte and pass the same complete input
to each `next` call. A field's `last` flag ends a record. Borrow its
contents with `csv.text` and use `csv.unescape` for doubled quotes when
`escaped` is true. Blank lines produce one empty field. Parsing errors
carry byte offsets and end the scan. Further calls repeat the error.
The reader accepts LF and CRLF.

For streaming input, call `next_part(window, ended)` until it returns
`None`. If `ended` is true, parsing is complete. Otherwise, remove up to
`consumed()` bytes from the front, call `discard(n)` with the number
removed, and append more input. Keep the unfinished field contiguous
and unchanged, including a trailing quote or carriage return. The reader
may recheck those bytes and cannot detect every accidental removal.
A trailing CR outside quotes needs the next byte or EOF to distinguish
CRLF from `BareReturn`. An open quoted field becomes `Unterminated` only
at EOF. The buffer must hold the field and its terminator.
Never infer EOF from reading into an empty slice. If the window fills,
grow it within your size limit or probe with one extra byte to distinguish
an exact fit at EOF from an oversized field. Handle read errors separately.
Field and error offsets are relative to the current window, so use them
before removing bytes. Set `ended` on the final call even if no new bytes
arrive, then drain any remaining fields.

`Writer.new(delimiter, crlf)` writes fields into a caller-supplied buffer.
After a successful `end_record`, use `written()` to select the output.
If a write reports `Full`, flush the existing bytes, rewind the writer
and retry with at least `need` bytes available. Validate user-supplied
delimiters with `valid_delimiter` before constructing a reader or writer.

## Calendar dates and UTC

`std/calendar` accepts Gregorian dates for years 0001 through 9999.
The arithmetic helpers `is_leap_year` and `days_in_month` apply Gregorian
rules to any `u32` year, including 0. Use `calendar.new` to validate a date.
`calendar.parse` accepts exactly `YYYY-MM-DDTHH:MM:SSZ`. The inverse
`DateTime.format()` rechecks the fields and returns `Result[[20]u8, Error]`.
Parsing and both Unix conversions also return a `Result`.
`calendar.from_unix` and
`DateTime.to_unix()` convert signed seconds relative to midnight UTC on
1970-01-01. Negative seconds represent earlier dates. The module rejects
leap seconds, fractional seconds and timezone offsets.

## URL components

`url.split` separates the scheme, authority, path, query and fragment into
spans. Read them with `url.text` against the same bytes. An absent query
differs from an empty query after a trailing question mark. Splitting
preserves the input without validating the host or resolving references.

Split the raw path on `/` before decoding each segment. For example,
`a%2Fb/c` has two segments, which decode to `a/b` and `c`. Parse the raw
query according to its own syntax first, too. For `&`-separated pairs,
split on `&` and then on the first `=` in each pair. In `a=1%262&b=3`,
the value of `a` decodes to `1&2`.

`url.encode` percent-encodes one path segment, query name or query value
into a caller buffer. Add separators separately. `url.decode` rejects
malformed escapes and treats a plus sign literally.
Check `encoded_len` or `decoded_len` before reserving space. Both return a
result. Encoding and decoding leave the destination untouched on error.

## Reading lines across errors

`io.BufReader.read_line` can consume and append part of a line before
returning an error. If a read may need to be retried, keep a line buffer
`buf := io.LineBuf.new()` and call `buf.read_line(reader, line)`. It retains the
partial line internally and leaves the destination unchanged on error.
Retry with the same reader and line buffer so a CR and LF split across
reads still form one terminator.

## Buffered input without a heap

Use `b := io.FixedReader.new(storage)` with a caller-owned byte array.
Pass the same storage and reader to `b.read(storage, r, dst)`. A read
returns buffered bytes first, even when they only partly fill `dst`.
When the buffer is empty, a destination at least as large as the storage
reads directly from `r`. Zero-capacity storage always bypasses buffering.

Keep the storage intact until `b.buffered()` reaches zero. Before reading
directly from `r` or switching readers, collect those remaining bytes with
a nonempty destination. Dropping the buffer loses unread bytes. A read
into an empty destination returns zero without checking for EOF.

## Buffered output without a heap

Use `b := io.FixedWriter.new(storage)` with a caller-owned byte array.
Pass the same storage and writer to each `b.write(storage, w, data)`.
The returned count tells you how much input was accepted. A large write
can go straight to the writer and accept only part of the input.
Zero capacity sends all nonempty writes directly to the writer.
If a direct write returns `Ok(0)` for nonempty input, stop or wait for
the writer to become ready before retrying.

Call `b.flush(storage, w)` before changing writers or dropping the buffer.
If draining fails, the first `b.buffered()` bytes of storage hold the
unwritten suffix for retry. Passing the wrong storage length returns
`Other(0)` without writing. A different buffer of the same length cannot
be detected. Unlike `BufWriter`, `FixedWriter` works in Wasm libraries
with a heap-free writer and never flushes on drop.

## Structured logging

`log.Logger.new(storage, minimum)` takes ownership of a byte vector and
filters records below the selected severity. Start a record with `begin`,
add fields and call `emit` with an `io.Writer`. Each record is a single JSON
line. Use `field` for text, `field_i64` and `field_u64` for JSON numbers,
and `field_bool` for booleans. For large identifiers, prefer text if a
reader uses double precision and could round integers above 2^53.
Keep field names unique because readers
can disagree on how to interpret duplicate keys.

A filtered record returns `Ok(false)`. Invalid UTF-8 or insufficient
storage fails before writing.
The caller handles flushing and synchronization. Calling any field method or
`emit` without `begin` traps. An in-memory writer works on freestanding
targets. Writing to a file or standard error requires a host.

If a writer reports more bytes than supplied or makes no progress on
nonempty input, `io.write_to` returns `Other(0)`. The zero means there is
no operating system error number. Errors returned by the writer itself
pass through unchanged.

After `Write(e)`, the writer may hold part of a JSON line. This can
happen with `WouldBlock` on a nonblocking standard error stream. Once
the writer is ready, call `io.write_to(dst, "\n")` successfully before
sending another record to it, or switch to a fresh stream. Otherwise
the next record may be appended to the fragment and lost. Readers
should skip empty or malformed lines. If only the newline was missing,
retrying the record can create a duplicate.

## Formatting into fixed storage

Use `fmt.Writer.new()` with a caller-owned byte buffer. The writer remembers
the offset. Pass the same buffer to `text`, `text_padded`, `int`, `uint` and
`hex`. Select `fmt.none()`, `fmt.spaces(width)` or `fmt.zeros(width)`.
A negative sign precedes zero padding. Width counts bytes. A failed write
reports the space required and changes neither the buffer nor the offset.
`written()` returns the current length and `reset()` sets it to zero.

## Directory traversal

`fs.walk(root)` visits directories before their contents, sorting siblings
by byte name. Call `next()` for each entry or error, and `skip_subtree()`
after receiving a directory to avoid opening it. Stop by dropping the
walker. Symlink entries are visited without descending through them.
Earlier components of the root can resolve through links, and concurrent
changes to the directory tree may affect what the walker opens.

## Variable-length integers

`varint.encode_u64` writes unsigned LEB128. `encode_i64` first maps the
signed value using ZigZag. Ten bytes suffice for either type. A short
buffer returns `None` without changing the buffer. The matching decoders
return the decoded value and number of bytes consumed, leaving any suffix
to the caller. They reject non-minimal, truncated and overflowing encodings.

## Base64 and checksums

`base64.encode` and `base64.decode` use the standard padded alphabet.
Decoding rejects whitespace, malformed padding and nonzero unused bits.
Both return the number of bytes written or `None` without modifying the
output on failure.

`checksum.crc32` computes the IEEE CRC used in gzip. `checksum.adler32`
computes the zlib checksum. For incremental operation, pass the previous
result to `crc32_update` or `adler32_update`, starting with `crc32_init`
or `adler32_init`. These checksums detect accidental corruption.

## UTF-8 traversal

Start `utf8.Cursor.new` at zero to walk forward with `next` or at the
byte length to walk backward with `prev`. Pass the same input view each
time. A scalar carries its code point and byte bounds. Malformed input
returns a byte offset and leaves the cursor in place. To skip a malformed
byte after `next`, set `cur.at = e.at + 1usize`. After `prev`, use
`cur.at = e.at`. Retrying without moving repeats the error. `utf8.count` counts
Unicode scalars, which can differ from visible characters.

`utf8.offset(s, index)` returns the byte position of the zero-based scalar
index. The position just past the last scalar is `Some(len(s))`. Larger
indices give `None`. Only malformed bytes before the requested position
cause an error.

For streaming input, `next` treats a scalar split across chunks as malformed.
For example, the first three bytes of `a€b` end partway through `€`.
If more input may arrive and `len(s) - e.at < 4usize`, keep the bytes
from `e.at` onward (at most three), append more input and restart at
byte zero of that combined view. Repeat if the next chunk is also short.
This can delay reporting a genuinely malformed byte. At end of input,
process all remaining bytes using the normal error rule above. Add the
stream position of the view's first byte to each local offset.

## Moving windows (`std/window`)

Use `window.Mean.new(storage)` for the moving average of `i32` samples
or `window.Rms.new(storage)` for the root mean square of `i16` samples.
Both work in Wasm and use the buffer length as the window size. Pass the
same buffer to each `push(storage, sample)` and leave it untouched between
calls. A different length returns `WrongSize`. A different buffer of the
same length cannot be detected.

Before the first sample or after `clear()`, `mean()` and `rms()` return
`None`. A partial window uses only the samples received. Once full, each
push replaces the oldest sample. A zero-length window drops every sample.

## Streaming statistics

Push finite values into `stats.Summary.new()` or initialize with
`Summary.from_slice`. Merge disjoint samples with `stats.merge(a, b)`.
Means and population variances require at least one observation. Sample
variance requires two. Undefined results return `None`. Floating-point
rounding can depend on merge order, and extreme values may overflow.

For paired finite observations, start with `c := stats.Covariance.new()`
and call `c.push(x, y)`. Use `c.merge(other)` for disjoint batches.
`population_covariance()` returns `None` for an empty stream and zero for
a single pair. `sample_covariance()` needs at least two pairs. Both use
constant space. Both accumulators carry a rounding residual per mean
across pushes and merges. This preserves small updates at large offsets,
but cannot recover input differences already lost to rounding. Products
of extreme deviations can overflow.

## Procedural textures and media output

- `std/noise` samples seeded 2D value noise. Use `noise.value_2d(seed, x, y)`
  for values in [0, 1) or `noise.signed_2d` for [−1, 1). Coordinates outside
  ±2⁵², infinities and NaNs produce NaN. Sample fractional coordinates to
  interpolate between lattice points. Keep coordinates near the origin when
  fine detail matters. At 2⁵⁰, an `f64` has only four positions per cell.
  When combining octaves, use a different seed for each one so they do
  not all sample the same lattice value at the origin.
  For seamless tiling, wrap the integer coordinates of all four corners
  before calling `noise.lattice_2d`, then interpolate using the original
  fractional offsets. Wrapping only the sample position can leave a seam.
- `std/ppm` writes binary P6 pixmaps. Pass `ppm.encode` the width, height,
  packed RGB bytes in row order and a destination sized by `ppm.encoded_len`.
  For streaming output, write just `ppm.encode_header` followed by RGB rows.
- `std/wav` encodes signed 16-bit PCM. Pass `wav.encode_mono` or
  `wav.encode_stereo` a sample rate in Hz, samples and a destination.
  Stereo samples alternate left and right. `wav.encoded_len` takes the
  channel layout and total sample count across both channels.

Both encoders return the number of bytes written and leave the destination
unchanged on error. Neither requires a file system or a heap.

## Lines in memory (`std/lines`)

Create a `lines.Cursor.new()` and call `cur.next(input)` on the same byte
view until it returns `None`. Each `Some(line)` gives the contents at
`input[line.lo:line.hi]` and a terminator width of 2 for CRLF, 1 for LF,
or 0 for a final unterminated line. Lone CR bytes stay in the contents.
A trailing newline adds no extra line. Use `io.LineBuf` for streaming input.

For a backward scan, start with `cur := lines.ReverseCursor.new(input)`.
Each `cur.next(input)` gives the same bounds and terminator widths in reverse
order. Set `cur.at` to a line’s `lo` to resume immediately before that line.
Neither direction allocates.

## Retry delays (`std/backoff`)

`backoff.Backoff.new(time.millis(100u64), time.seconds(1u64))` starts
at 100 ms. Calls to `next()` return 100, 200, 400, 800, then 1,000 ms
on every subsequent call. The first delay must be positive and no
greater than the limit. Use `peek()` to inspect the next delay and
`reset()` to restart the sequence after success.

To spread retries across clients, give each client a differently seeded
`rand.Rng`. Each call to `next_jittered(rng)` advances the same sequence
and returns a uniform delay from zero through the current delay, inclusive.
The caller decides whether to sleep and how many times to retry.
When converting a delay to a deadline, leave room for the current clock
reading. `time.after(delay)` traps if the sum exceeds `u64` nanoseconds.

## Render resolution and exposure (`std/render`)

The same allocation-free functions run on native and web targets. This
example requests a balanced drawing buffer for a high-density phone.
The result is 585 × 1266 pixels. For camera metering and the web stage,
see [Kern Render](../examples/web-graphics/render/README.md).

```kern
module example
import "std/render"

func phone_size() -> render.Size {
    return render.resolution(390.0f64, 844.0f64, 3.0f64, render.balanced, render.webgpu)
}
```

## Rate limiting (`std/ratelimit`)

`ratelimit.Bucket.new(100u64, time.seconds(1u64), 20u64, now)` creates
a full bucket with room for 20 tokens. After a burst consumes all 20,
one more token is available every 10 milliseconds. The caller supplies
each `time.Instant`, so the bucket works without a system clock.

- `try_take(now, n)` takes all requested tokens or leaves them available.
  Both outcomes advance the timestamp and preserve fractional credit
  until the bucket fills. An earlier timestamp returns `Backward` without
  changing the bucket.
- `available(now)` and `wait(now, n)` leave the bucket unchanged. A wait
  of `None` means the request exceeds capacity or would pass the last
  representable instant.

This example spends the initial burst and checks when the next token arrives.

```kern
module demo
import "std/time"
import "std/ratelimit"

func main() {
    start := time.Instant { ns: 0u64 }
    match ratelimit.Bucket.new(100u64, time.seconds(1u64), 20u64, start) {
        Ok(b) => {
            match b.try_take(start, 20u64) {
                Ok(taken) => expect(taken)
                Err(e) => trap()
            }
            match b.wait(start, 1u64) {
                Ok(delay) => {
                    match delay {
                        Some(d) => expect(d.as_nanos() == 10000000u64)
                        None => trap()
                    }
                }
                Err(e) => trap()
            }
        }
        Err(e) => trap()
    }
}
```

The rate and capacity must be positive. After reducing tokens per
nanosecond to a fraction, `denominator * (numerator + 1)`
must fit in a `u64`. Otherwise construction returns `TooFine`.

## Duration text and arithmetic (`std/duration`)

`duration.parse` reads whole counts in descending units (`h`, `m`, `s`,
`ms`, `us`, `ns`) and distinguishes invalid syntax from nanosecond overflow.
For example, `90m` and `1h30m` give the same `time.Duration`.
`duration.write` normalizes both to `1h30m` and writes zero as `0s`.
A buffer with `duration.max_text` bytes free fits any duration.
A successful parse only guarantees that the duration fits. Both
`Instant.plus` and `time.after` trap if adding it to the starting
instant exceeds the `u64` nanosecond limit.

`duration.add(a, b)`, `duration.subtract(a, b)` and `duration.scale(d, by)`
return `Some` with the exact duration or `None` if the result is negative
or exceeds the `u64` nanosecond limit. The scale factor is a `u64`.

## Byte sizes (`std/units`)

`units.parse` accepts a whole number and a case-sensitive symbol, with an
optional space between them. For example, `64KiB` is 65,536 bytes and
`64 kB` is 64,000 bytes. Ambiguous `KB`, missing units and fractional
counts are rejected. `to_bytes` checks for overflow and `from_bytes`
requires an exact multiple of the unit.

Use `write_iec` or `write_si` with a `fmt.Writer` for display. Both round
fractional counts down to one decimal place, so 1,536 and 1,600 bytes
both display as `1.5 KiB` with `write_iec`. Keep the byte count for storage.
Allow `units.max_text` (10) bytes or the requested padding width, whichever
is larger. For whole units, `parse` accepts zero padding but rejects
leading spaces.

## UUIDs (`std/uuid`)

`uuid.parse` accepts exactly 36 bytes of hyphenated hex in either case.
`Uuid.format` returns lowercase text. Use `from_slice` for 16 bytes in
network order. All bit patterns are accepted. `version` reads the high
nibble of byte six without validating the variant.
For the same ordering as lowercase canonical text, compare the underlying
bytes with `bytes.compare(a.as_bytes(), b.as_bytes())`. This avoids
formatting either UUID.

## Scalar math and 3D geometry

`std/math` provides f64 classification, rounding, min, max, clamp and
linear interpolation. `lerp` preserves finite bounds for t in [0, 1].
Extrapolation may overflow. `round` breaks ties away from zero.

For single precision, use `is_nan_f32`, `is_inf_f32`, `is_finite_f32`,
`negative_zero_f32`, `abs_f32`, `min_f32`, `max_f32` and `clamp_f32`.
These operate directly on `f32`. As with `f64`, min, max and clamp
propagate NaNs and order negative zero below positive zero.

`std/geometry` uses right-handed column vectors. `Vec3.normalized`
returns `None` for zero or nonfinite vectors. `outer.compose(inner)`
applies the inner transform first. Use `point` for positions and
`direction` to skip translation.

In `std/spatial`, `box.intersect(ray, spatial.forward())` returns the
interval of nonnegative parameters inside an axis-aligned box. Touching
counts as a hit. Invalid inputs and misses return `None`. Supply a
custom `Interval` to limit the search. Parameters measure distance only
when the direction vector has unit length.

## IP prefixes (`std/cidr`)

`cidr.parse("192.0.2.19/24")` returns the network `192.0.2.0/24`.
Use `cidr.prefix(ip, bits)` for a `net.IpAddr` you already have. Both
return `None` for lengths beyond the address width. `cidr.contains(p, ip)`
checks membership within one address family. IPv4-mapped IPv6 addresses
remain IPv6, even when testing an IPv4 `/0`.

`cidr.write(w, buf, p)` appends canonical text through a `fmt.Writer`.
Reserve `cidr.max_text` bytes (43) for any prefix. If the text does
not fit, the writer and buffer remain unchanged.

For either address family, `net.ip_text(dst, ip)` writes canonical text
to a `[39]u8` buffer without allocating. It returns the number of bytes
written and leaves the rest untouched. For raw IPv6 bytes, `net.v6_text(dst, bytes)` formats
the first 16 address bytes into a `[39]u8` buffer and returns the number
of bytes written. It works without a heap, including in Wasm libraries.
A shorter input traps.

## Path matching (`std/glob`)

`glob.matches(pattern, path)` matches the entire slash-separated path.
`?` consumes one byte, `*` stays inside one component, and a standalone
`**` component consumes zero or more components. Leading dots are ordinary
bytes. `[a-z]` matches one byte in a range. `[!a-z]` and `[^a-z]` negate it.
A backslash quotes the following byte within a component. Braces such
as `{a,b}` are literal, and named classes such as `[[:alpha:]]` are errors.
Use `glob.check` to validate a pattern independently. Both calls
report the first error encountered while scanning left to right. For
example, `[z-a` reports a reversed range at byte 1. The scan detects
the reversed range before it reaches the missing closing bracket.

## Color (`std/color`)

`Rgba8` uses straight alpha. `pack_rgba` produces `0xRRGGBBAA`.
`parse_hex` accepts `#RRGGBB` and `#RRGGBBAA` in either case.
`over(src, dst)` composites directly in the supplied channel space and
returns transparent black when both alpha values are zero.

## Byte and bit cursors

`std/pack` reads and writes fixed-width integers. For example,
`pack.Reader.new()` starts at byte zero and `r.u32_le(buf)` reads a
little-endian word. A short buffer leaves the position and bytes
unchanged and returns a `pack.Short` error. Its `need` and `have` fields
give the required and available byte counts.

`std/bits` reads and writes up to 64 bits at a time, most significant
bit first. Use `read_at` and `write_at` for bit offsets or a `Reader`
and `Writer` for sequential fields. Failed operations leave the cursor
and buffer unchanged. `remaining` counts bits in the buffer, but the
end offset must also fit in `usize`. On wasm32, a 512 MiB buffer has
one bit left at offset 4,294,967,295. Reading it returns `ShortBuffer`
because advancing by one would overflow the cursor.

## String construction (`std/str`)

`try_join(parts, delimiter)` joins a slice of Strings, retaining empty
parts. `try_replace(s, needle, replacement)` replaces nonoverlapping
byte sequences from left to right. An empty needle returns a copy.
Both return an owned String or an allocation error.

`String.pop_byte()` removes the last byte and returns it as `Some(byte)`,
or returns `None` for an empty string. It retains capacity and can split
a UTF-8 sequence.

## Easing and splines (`std/animation`)

`normalize` maps time to [0, 1] across forward or reversed intervals.
Use quadratic or cubic easing, `smoothstep`, or `smootherstep` to
shape progress. `lerp` allows extrapolation. `cubic_bezier` and
`catmull_rom` clamp their time parameter and operate on one f64 channel.

Floating-point rounding can make `smoothstep`, `smootherstep`, and even
`cubic_bezier` with ordered control points decrease slightly between
adjacent representable inputs.

## Histograms (`std/histogram`)

`Histogram.new(bounds)` copies a nonempty, strictly increasing slice of
i64 upper bounds. With bounds [10, 20], the three buckets count values
up to 10, 11 through 20, and above 20. `record_count` adds a weighted
observation. `merge` requires identical bounds. Overflow leaves all
counts unchanged.

`bucket_at_rank(r)` returns the bucket containing the observation at
zero-based rank `r` in ascending order. With bounds [10, 20] and observations
[18, 5, 12], rank 1 falls in (10, 20]. The histogram retains the interval
and its count, so the exact value may be unknown. Ranks at or above
`total()` return `None`, including every rank in an empty histogram.

## Prelude (`std/core.kern`)

Every program imports the prelude implicitly. The target determines which
operations it can use.

- **Containers**: `Box`, `Vec`, `Pool`, `Arena`, and allocator-parameterized
  `BoxIn`, `VecIn`, `PoolIn`, `ArenaIn`, with in-place initializers
  (`new_with`, `alloc_with`) and fallible `try_*` forms.
- **Concurrency and synchronization**. Hosted and bare-metal programs can
  use `Atomic`. Only hosted programs can use `Shared`, `Mutex` (with `try_with`),
  `Condvar` (with timed `wait_ns`), `park`, `park_ns`, `unpark_one`, `unpark_all`
  and threads (`thread.spawn`, `thread.scope`, `thread.available_parallelism`).
  WebAssembly libraries support none of these operations.
- **Integer arithmetic** includes `wrapping_add`, `wrapping_sub`, `wrapping_mul`,
  `wrapping_neg`, `wrapping_shl` and `wrapping_shr`. The `saturating_add`,
  `saturating_sub` and `saturating_mul` operations clamp to the type's range.
  The `checked_add`, `checked_sub`, `checked_mul`, `checked_div`, `checked_rem`,
  `checked_shl` and `checked_shr` operations return `Option`. A left shift
  checks whether any set bit leaves the word. For example,
  `checked_shl(64i8, 1u32)` returns `Some(-128i8)`.
- **Numeric helpers** include `count_leading_zeros`, `count_trailing_zeros`,
  `count_ones`, IEEE-754 `sqrt` for `f32` and `f64`, and SIMD operations
  `simd_add`, `simd_sub`, `simd_mul`, `simd_and`, `simd_or`, `simd_xor`,
  `simd_shuffle` and `simd_reduce_add`.
- **Memory and slices** include raw pointers (`RawPtr[T]`), `size_of`,
  `align_of`, `needs_drop`, `zero`, `swap_at` and endian loads and stores
  (`load_be`, `load_le`, `store_be`, `store_le`).
- **Testing & diagnostics**: `expect`, `expect_msg`, `trap_kind`.

## Modules

In this table, freestanding means a bare-metal image with a heap.
WebAssembly libraries have no system allocator. Use caller-owned buffers
or a container such as `VecIn` with a caller-supplied allocator.

For WebAssembly libraries, the compiler checks the operations reachable
from exports, including cleanup. An unused hosted helper may remain in a
module. A reachable dependency on the system allocator or native runtime
fails the [library checks](runtime.md#14-webassembly-libraries). This rules
out some operations that work on bare metal, including `str.parse_f64`,
`Atomic`, console printing and `time.now`.

For example, `str.String.from("ab")` and `path.join("a", "b")` fit inline
on native targets. Wasm still rejects them because the reachable code for
owned strings includes allocator operations. Use borrowed byte views or
write into a caller-owned buffer instead.

| Module | Environment | Summary |
|---|---|---|
| `std/scene` | WebAssembly and native | [Scene writer](../std/scene.kern) for meshes, instances, materials, lights, cameras and model placements. The [browser starter](../examples/web-graphics/README.md) supplies storage and a Three.js renderer. |
| `std/str` | Hosted & freestanding | Owned `String` with 23-byte small-string optimization (zero heap allocations up to 23 bytes), decimal, signed, hexadecimal, padded and round-trip floating-point formatting, and fallible `try_` appends. Byte-view helpers cover search, prefix and suffix tests, trimming, `split_once`, and `parse_u64`, `parse_i64` and `parse_f64`. `try_join` and `try_replace` build new strings. UTF-8 decoding, validation, counting and encoding. |
| `std/set` | Hosted & freestanding | `HashSet[K]` owns `map.Hashable` keys. `insert` reports a new key, `contains` and `remove` borrow named keys, and `for k in s` visits read-only views in unspecified order. `try_new` and `try_insert` report allocation failure. `try_insert` consumes its key even on `Err`, which leaves the set unchanged. The key may already be present, because the table can grow before the lookup, so `Err` does not mean the key was absent. |
| `std/lines` | Hosted & freestanding | Forward and reverse zero-copy line offsets and terminator widths for complete byte views. |
| `std/map` | Hosted & freestanding | Hash map over `Hashable` keys (`Map` and `MapIn` over a caller's allocator), borrowed-key lookup and removal (`find`, `remove_ref`), slot access (`value_at`, `value_at_mut`, `remove_at`), `String`-key lookup and removal by `view[]u8` (`find_text`, `find_text_in`, `remove_text`, `remove_text_in`), closure visits (`each`/`each_mut`), `for k, v in m` cursor iteration in unspecified order, and `reserve`/`try_reserve` |
| `std/json` | Hosted & freestanding | JSON values, a parser that keeps numbers' text and rejects invalid UTF-8, numbers read and written as integers or floats, and a writer |
| `std/toml` | Hosted & freestanding | [TOML 1.0](toml.md) parsing, queries and deterministic serialization. Requires a heap. |
| `std/yaml` | Hosted & freestanding | [YAML configuration](yaml.md) reader and writer for a subset of YAML 1.2.2. Requires a heap. |
| `std/backoff` | Hosted & freestanding | Capped exponential retry delays with optional full jitter. |
| `std/ratelimit` | Hosted & freestanding | Token bucket with exact fractional credit and caller-supplied timestamps. |
| `std/ring` | Hosted & freestanding | Fixed-capacity byte queue in caller-owned storage. Reads and writes can be partial. A full queue never overwrites unread bytes. |
| `std/regex` | Hosted & freestanding | Regular expressions over bytes in POSIX extended syntax, written in kern with no `unsafe` ([`docs/regex.md`](regex.md), [`specs/std-regex/SPEC.md`](../specs/std-regex/SPEC.md)) |
| `std/skeleton` | Hosted & freestanding | [Joint hierarchies](skeleton.md), bind inverses and model-space transforms. |
| `std/pose` | Hosted & freestanding | [Rest poses and masked blending](skeleton.md) in local joint space. |
| `std/motion` | Native and WebAssembly | [Clip sampling, fades and root movement](motion.md) for skeletal animation. |
| `std/ik` | Native and WebAssembly | [Two-bone inverse kinematics](ik.md) with reach clamping and bend-plane continuity. |
| `std/skin` | Hosted & freestanding | [Linear blend skinning](skin.md) with rigid joint palettes, four influences per vertex and posed normals and tangents. |
| `std/animation` | Hosted & freestanding | Easing curves, `smoothstep`, interpolation and cubic splines on finite `f64` values, without allocation |
| `std/spline` | Hosted & freestanding | [3D camera paths](spline.md) with cubic Bézier and centripetal Catmull–Rom curves, distance sampling and parallel transport. |
| `std/refine` | Hosted & freestanding | [Subdivide triangle meshes](refine.md) with shared edge midpoints while preserving winding and UV seams. |
| `std/icosphere` | Hosted & freestanding | [Indexed geodesic spheres](icosphere.md) with shared vertices, radial normals and caller-owned scratch storage. |
| `std/render` | Hosted & freestanding | [Choose a render resolution and meter a camera](../examples/web-graphics/render/README.md#resolution-and-exposure-in-kern) from viewport size, pixel budget, view direction and sunlight. |
| `std/lod` | Hosted & freestanding | [Select scene detail](lod.md) from projected size or sphere outline error, with per-object hysteresis for visible IDs. |
| `std/revolve` | Hosted & freestanding | [Surfaces of revolution](revolve.md) from radius and height profiles, with smooth or sharp creases, axis poles and UV seams. |
| `std/sweep` | Hosted & freestanding | [Sweep meshes](sweep.md) along 3D paths with open or closed profiles, per-frame taper on one or both axes, crease normals, UV seams and optional caps. |
| `std/ascii` | Hosted & freestanding | ASCII byte classification and in-place case conversion, without allocation |
| `std/base64` | Hosted & freestanding | Padded RFC 4648 encoding and decoding into caller buffers, without allocation |
| `std/bigint` | Hosted & freestanding | [Signed arbitrary-precision integers](bigint.md) with decimal parsing and formatting, checked conversions, arithmetic and division with remainder. |
| `std/bits` | Hosted & freestanding | `Reader` and `Writer` for fields of up to 64 bits, most significant bit first, over caller buffers |
| `std/bitset` | Hosted & freestanding | `BitSet`, a fixed-length heap-allocated bit array with set- and clear-bit search, range counts and in-place set operations. |
| `std/bytes` | Hosted & freestanding | Lexicographic comparison, common prefixes and suffixes, ASCII case-insensitive equality, reverse search, counting and equal-byte runs on byte views |
| `std/calendar` | Hosted & freestanding | `DateTime` for Gregorian UTC dates in years 0001 through 9999, with timestamp parsing, formatting and Unix-second conversion. It reads no clock. |
| `std/cidr` | Hosted & freestanding | IPv4 and IPv6 prefix parsing, masking, membership and formatting without allocation. |
| `std/checksum` | Hosted & freestanding | CRC-32 (IEEE) and Adler-32, one-shot or incremental. Neither is cryptographic. |
| `std/cli` | Hosted & freestanding | `Scanner` for short and long options over an argument vector the caller supplies. Hosted programs get theirs from `io.args`. |
| `std/collections` | Hosted & freestanding | `Heap[T: Copy]`, a priority queue ordered by a comparator, with a fallible `try_push` |
| `std/color` | Hosted & freestanding | `Rgba8` packing, hexadecimal parsing and formatting, and straight-alpha compositing |
| `std/compress` | Hosted & freestanding | [Raw DEFLATE and gzip](compress.md) compression and decompression with a caller-specified output limit and per-member gzip checksum verification. |
| `std/csv` | Hosted & freestanding | `Reader` and `Writer` for delimiter-separated records over caller buffers, without allocation |
| `std/duration` | Hosted & freestanding | Checked arithmetic, parsing and normalized formatting of `time.Duration` without a clock. |
| `std/decimal` | Hosted & freestanding | [Fixed-point decimal arithmetic](decimal.md) with a 128-bit magnitude, scales from 0 to 38, checked conversions and seven rounding modes. |
| `std/deque` | Hosted & freestanding | `Deque[T]`, a growable double-ended queue that accepts move-only elements, with fallible pushes |
| `std/fmt` | Hosted & freestanding | `Writer` for padded text, integers and hexadecimal in a caller buffer, without allocation |
| `std/dynamics` | Hosted & freestanding | [Linear velocity kicks and position drifts](physics.md) over 3D vectors |
| `std/fracture` | Hosted & freestanding | [Axial spring forces and irreversible tensile damage](physics.md) in caller-owned slices |
| `std/geometry` | Hosted & freestanding | `f64` vectors and affine transforms in three dimensions |
| `std/linalg` | Hosted & freestanding | [Linear algebra](linalg.md) with fixed-size matrices, quaternions, camera transforms and pivoted linear solvers. |
| `std/mesh` | Hosted & freestanding | [Normals, tangents and quality checks](mesh.md) for indexed triangles, with seam welding and mirrored UV splitting in caller-owned storage. |
| `std/meshlet` | Hosted & freestanding | [Cluster indexed triangles](meshlet.md), update bounds after deformation and collect visible index ranges. |
| `std/curvature` | Hosted & freestanding | [Discrete Gaussian curvature](curvature.md) from vertex angle deficits and mixed Voronoi areas. |
| `std/mass` | Hosted & freestanding | [Surface area, signed volume and centroid](mass.md) of closed, consistently wound triangle meshes. |
| `std/edges` | Hosted & freestanding | [Mesh edges and silhouettes](edges.md) with optional vertex welding and reusable adjacency for moving cameras. |
| `std/section` | Hosted & freestanding | [Plane sections](section.md) of indexed meshes, with directed segments and caller-selected tolerance. |
| `std/contour` | Hosted & freestanding | [Join section segments](contour.md) into directed loops and open paths, with explicit gaps and junctions. |
| `std/projectshadow` | Hosted & freestanding | [Planar shadows](projectshadow.md) from convex polygons with directional lighting, clipping and coverage in caller-owned storage. |
| `std/triangulate` | Hosted & freestanding | [Triangulation](triangulate.md) for simple concave polygons in either winding, retaining collinear boundary vertices. |
| `std/extrude` | Hosted & freestanding | [Closed building meshes](extrude.md) from concave footprints with hard edges and continuous wall UVs. |
| `std/frustum` | Hosted & freestanding | [View frustum culling](frustum.md) for points, spheres and boxes in WebGL and WebGPU clip space. |
| `std/cull` | Hosted & freestanding | [Hierarchical scene culling](cull.md) with stable instance IDs, draw ranges and incremental bounds updates. |
| `std/texture` | Hosted & freestanding | [RGBA8 mipmaps](texture.md) with linear-light filtering, alpha handling, height-to-normal conversion and normal map filtering in caller-owned buffers. |
| `std/atlas` | Hosted & freestanding | [Texture atlas packing](atlas.md) with gutters, optional rotation, multiple pages and pixel-center UVs. |
| `std/glob` | Hosted & freestanding | Wildcard matching of whole slash-separated paths, including `**`, without allocation or file access |
| `std/graph` | Hosted & freestanding | `components_into` labels undirected components by minimum member ID. `closure_into` computes dependency closures and `distances_into` computes unweighted shortest paths in caller-owned storage. Both work in Wasm. `Sorter` (dependency order and cycle reporting), `Distances`, `transpose` (edge reversal) and `DisjointSets` (incremental connectivity) require the system allocator. |
| `std/hex` | Hosted & freestanding | Hexadecimal encoding and decoding into caller buffers, without allocation |
| `std/histogram` | Hosted & freestanding | `Histogram`, exact `u64` counts over fixed `i64` buckets with inclusive upper bounds and an overflow bucket. Supports weighted recording, cumulative counts, rank queries and merging. Construction and `try_clone` allocate and report failure. An overflowing operation reports `histogram.HistogramErr.CountOverflow` and changes nothing. |
| `std/math` | Hosted & freestanding | Classification, magnitude, min, max and clamp for `f32` and `f64`, plus rounding and `lerp` for `f64` |
| `std/noise` | Hosted & freestanding | Seeded 2D value noise with smooth interpolation. |
| `std/ppm` | Hosted & freestanding | Binary P6 pixmap headers and packed RGB images. |
| `std/pack` | Hosted & freestanding | `Reader` and `Writer` for fixed-width big-endian and little-endian integers in caller buffers |
| `std/path` | Hosted & freestanding | Lexical POSIX path splitting, joining and normalization, without file access. `join` fits results up to 23 bytes inline. `normalize` needs no allocation for inputs up to 23 bytes. Both have `try_` forms. |
| `std/search` | Hosted & freestanding | `lower_bound`, `upper_bound`, `equal_range` and `binary_search` on sorted views of Copy values, without allocation |
| `std/sort` | Hosted & freestanding | `sort.by`, an unstable in-place sort of Copy values with O(n log n) worst-case time and constant extra space |
| `std/isosurface` | Hosted & freestanding | [Extract indexed triangle meshes](isosurface.md) from sampled scalar fields using marching tetrahedra and caller-supplied storage. |
| `std/sdf` | Hosted & freestanding | [Signed distance fields](sdf.md) for spheres, boxes, rounded boxes, capsules and tori with union, intersection, subtraction and smooth blending. |
| `std/spatial` | Hosted & freestanding | Axis-aligned boxes, rays and their intersection intervals, over `std/geometry` vectors |
| `std/bvh` | Hosted & freestanding | [Nearest-triangle picking](bvh.md) with a bounding volume hierarchy and optional front or back face filtering. Use `build_into` and `nearest_in` for caller-owned storage. |
| `std/occlusion` | Hosted & freestanding | [Bake ambient occlusion](occlusion.md) with deterministic hemisphere sampling over a triangle BVH. |
| `std/window` | Hosted & freestanding | Moving mean (`i32`) and root mean square (`i16`) over up to 4,194,304 samples in caller-owned storage. Both maintain exact sums in constant time per update. |
| `std/stats` | Hosted & freestanding | `Summary`, a mergeable running count, minimum, maximum, mean and variance of finite `f64` values. `Covariance` summarizes paired observations. Neither allocates. |
| `std/unicode` | Hosted & freestanding | [Unicode 17.0.0 normalization](unicode.md) (`NFC`, `NFD`, `NFKC`, `NFKD`) and default full case folding (`CaseFolding.txt` `C` + `F`) with explicit invalid UTF-8 errors and lossy `U+FFFD` forms. Allocation-free primitives (`combining_class`, `canonical_compose`, `canonical_order`, `casefold_scalar`, `equal_casefold`) also work in Wasm; string-building functions require the system allocator. |
| `std/units` | Hosted & freestanding | Checked byte-size conversions, integer parsing and IEC or SI display without allocation. |
| `std/url` | Hosted & freestanding | URI reference splitting and percent-encoding, without allocation or name resolution |
| `std/utf8` | Hosted & freestanding | `Cursor` for forward and backward traversal of Unicode scalars with byte bounds, `count` for scalar counts and `offset` for scalar-to-byte positions. |
| `std/wav` | Hosted & freestanding | Mono or stereo 16-bit PCM in a RIFF/WAVE buffer. |
| `std/uuid` | Hosted & freestanding | UUID parsing, formatting and byte conversion. It does not generate UUIDs. |
| `std/png` | Hosted & freestanding | [PNG images](png.md) in memory with 8-bit RGB and RGBA pixels, filtered encoding and bounded decoding. |
| `std/zip` | Hosted & freestanding | [Classic ZIP archives](zip.md) in memory with stored and DEFLATE entries, CRC verification and configurable limits. |
| `std/varint` | Hosted & freestanding | Canonical LEB128 for `u64` and ZigZag-mapped `i64` |
| `std/rand` | Mixed | `Rng`, a seeded generator whose sequence is identical everywhere (`below`, `fill`, `shuffle`, usable on bare metal); system CSPRNG (`Rng.from_os`, `fill`, `u64`, `below`, hosted only; [`docs/reports/runtime-signal-rand.md`](reports/runtime-signal-rand.md)) |
| `std/time` | Mixed | Durations, and a monotonic clock, deadlines and sleep that also work on bare metal ([`docs/reports/freestanding-clock.md`](reports/freestanding-clock.md)). The wall clock (`wall_nanos`) is hosted only. The `Clock` capability (`time.clock`) has `SystemClock`, whose `wall_nanos` is hosted only, and `FakeClock`, which needs no platform clock ([`docs/capabilities.md`](capabilities.md), [`docs/reports/std-time.md`](reports/std-time.md)). WebAssembly libraries have no platform clock or sleep. |
| `std/prop` | Mixed | [Shrinkable generators](generators.md) for scalars, bytes, ASCII, Unicode (`rune`, `utf8`), vectors (`vec`, `vec_u64`, `vec_i64`) and optional values (`optional`). Compose callbacks to build records. `Gen.new` reads the test runner's environment and is hosted only. `Gen.from_seed` also works on bare metal. |
| `std/stateful` | Mixed | [Stateful tests](stateful-testing.md) with named operations and invariant checks. `run` creates a generator with `Gen.new` and is hosted only. `run_with` continues an existing generator and `explore` enumerates a finite state model, and both also work on bare metal. |
| `std/io` | Mixed | The `Reader` and `Writer` interfaces, `BufReader`, `BufWriter`, `FixedReader`, `FixedWriter`, `write_to`, `LineBuf`, the [`Fs` capability](capabilities.md) (`io.fs`) and `MemFs` work freestanding. [Host filesystem operations](reports/runtime-files.md) include `HostFs`, `File`, `OpenOptions`, seeking, locking, `sync`, `set_len`, metadata, links, renames, `canonicalize`, `copy_file`, directories and temporary files. Standard streams, arguments and conversion between `IoErr` and `ErrKind` via `io.kind` and `io.error_of` also require a host. |
| `std/fs` | Hosted only | `Walker`, a sorted, depth-first directory traversal with `skip_subtree`, over `std/io` |
| `std/log` | Hosted & freestanding | `Logger` takes ownership of a `Vec[u8]` for JSON-line records, so it requires the system allocator and cannot run in Wasm. The `io.Writer` determines whether it also needs a host. |
| `std/process` | Hosted only | Child processes with arguments, environment edits, working directory, inherited, null or piped streams, and [file-backed stdin](reports/std-process.md#file-backed-stdin). Supports waiting, polling, signals, deadlock-free `output` and process environment. |
| `std/async` | Hosted only | [Cooperative event loop](async.md) for tasks that wait on sockets, signals, timers, other tasks or explicit wakes. |
| `std/sync` | Hosted only | `RwLock`, `Once`, `WaitGroup`, and bounded `Channel`, written in kern over the prelude's `park` and `Atomic` ([`docs/reports/runtime-sync.md`](reports/runtime-sync.md)) |
| `std/mem` | Hosted only | Page size, `PageAllocator` (OS-mapped allocations), and `map_file` ([`docs/reports/runtime-memory.md`](reports/runtime-memory.md)) |
| `std/net` | Mixed | `parse_ip`, `ip_text` and `v6_text` work on bare metal and in Wasm. Bare-metal programs can also use `format_ip` and `format_addr`. `parse_addr`, interface lookups, the resolver and sockets require a host. `TcpListener`, `TcpStream`, `UdpSocket`, `UnixListener`, `UnixStream`, `UnixDatagram` with timed waits, socket options, fd passing, and peer credentials; `Poller` multiplexing sockets and caught signals; streams implement `io.Reader` and `io.Writer` ([`docs/reports/runtime-net.md`](reports/runtime-net.md), [`docs/reports/std-streams.md`](reports/std-streams.md)) |
| `std/http` | Hosted only | [HTTP/1.1 client and server](http.md) over TCP or any `io.Reader` and `io.Writer`, with reusable `Conn` connections, `Content-Length` and chunked framing, strict ambiguity checks, and configurable message limits and deadlines. |
| `std/tls` | Native only | [TLS client and server streams](tls.md) over TCP using the optional OpenSSL bridge. Clients verify the certificate chain and server identity. |
| `std/sqlite` | Native only | [SQLite](sqlite.md) connections, transactions, savepoints, prepared statements and typed rows. Requires the optional C bridge and SQLite library. |
| `std/signal` | Hosted only | Signals caught, ignored, reset, and raised; caught signals are queued and delivered synchronously via `wait` or `net.Poller` ([`docs/reports/runtime-signal-rand.md`](reports/runtime-signal-rand.md)) |

### Deterministic time in tests

Providing `time.FakeClock` controls reads through the `time.clock` capability.
Use `with_wall(mono, wall)` to start with different readings and `set(mono, wall)`
to simulate a wall-clock adjustment while holding monotonic time steady.
`advance(ns)` adds the same interval to both readings and traps if either
addition overflows.

Direct calls to `time.now()`, `time.wall_nanos()`, `time.after()`,
`Instant.elapsed()`, `Deadline.expired()` and `Deadline.remaining()` bypass
the provided clock. To test code that uses these calls, run
`kern test --clock-ns=17 --human` with either driver. Each interpreter
test, property attempt and replay starts again at 17 nanoseconds. Both
`now_ns()` and `time.wall_nanos()` read the same clock. A call to
`time.sleep(time.seconds(2u64))` advances it to 2000000017 immediately.
Overflow traps. Native execution cannot use this flag.

Only explicit sleeps advance time. Polling a clock in a loop can time out.
Threads share the clock and concurrent sleeps add their durations. I/O,
host scheduling and the test runner's real deadline remain independent.
For schedule-sensitive code see also `kern test --det-seed=42`.
