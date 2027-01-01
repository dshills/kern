# Hosted-only runtime entries in a freestanding program

**Date:** 2026-11-03. **Spec:** `specs/freestanding-availability/SPEC.md`.
**Plan:** `specs/freestanding-availability/PLAN.md`. Its two phases are one
commit: the code `ENV_HOSTED_ONLY` must be registered before the analysis
can build a diagnostic, and a registered `lang` code needs its fixture
pair, which is the second phase's. **Baseline:** the compiler at 7071ca3.

## What was built

- **The rule** (Rule 6.8, `docs/ownership.md`). In freestanding mode,
  `check`, `build` and `run` report `ENV_HOSTED_ONLY` at each call in the
  program's own source that reaches a runtime entry the freestanding
  runtime does not define, and exit 2 before anything is compiled to
  native code, linked, written or executed:

  ```
  call to `time.now` needs the hosted runtime (`kern_now_ns`), which a freestanding image does not have
  ```

  Before, `check` accepted the program, `build` failed with an `INTERNAL`
  linker error, and `run` executed it on the interpreter's emulation.
- **Recording.** `llvm.EmitRecorded` emits a module and returns, instead
  of the text, every request to declare a runtime entry (`kern_…`), with
  the IR instruction that made it, before deduplication. A recording also
  emits the functions the inliner copied everywhere, whose calls are
  still the program's. `EmitWith` is unchanged: the 36 freestanding
  images and every check output compared below are byte-identical.
- **The provided set.** `freestanding.Provided()` reads the external
  definitions of the embedded `rt.c` and startup sources.
  `TestProvidedMatchesObjects` checks it against `llvm-nm` of the compiled
  objects for both targets, and it matches exactly.
- **The analysis.** `analysis.HostedOnly` builds the library call graph
  from calls and function references, takes the fixed point of what each
  library function reaches, and reports, from the program's own
  functions:
  - each direct hosted-only request;
  - each call or reference to a library function that reaches one.

  Calls at one span are merged with the union of their entries. A call
  with no source position takes its function's declaration span.
  `ir.FuncRef` gained a `Pos` for this.

## Verification

- **R1.** For `time.now()`, a direct `now_ns()`, and `time.sleep` inside a
  function of the program, `check`, `build` and `run` give exit code 2
  with one diagnostic each, at both levels. `build` writes nothing and
  never calls the native build, and `run` never starts the interpreter.
  The same programs in hosted mode check, run and build as before. The
  analysis tests also cover:
  - a function value of `time.now`, reported at the reference;
  - a closure of the program's own, reported at the call inside it;
  - an uncalled function and a destructor;
  - a call under `if false`, which is reported because the rule reads
    the compiler's IR;
  - a generic function's instantiations, merged into one diagnostic;
  - a library cycle;
  - a call without a position.
- **R2.** Every freestanding fixture of the baseline corpus is accepted
  in its environment and runs as before. Each of the 9 fixtures was
  built with both compilers at both levels for both targets: 36 images,
  all byte-identical.
- **R3.** `Provided()` contains every symbol of ADR-011's table and equals
  the compiled objects' defined external symbols for both targets.
- **R4.** For R1's three programs, the analysis's entries equal the
  symbols `ld.lld` reports undefined, on both targets at `--opt=debug`
  (`TestHostedOnlyMatchesLinker`).
- **R5.** `ENV_HOSTED_ONLY` is registered under rule 6.8, category `lang`,
  in `codes.go`, `spec/rules.md` and `spec/rules.lock`. The fixture pair
  is `tests/freestanding/hosted_only.kern` and `hosted_only_ok.kern`. The
  harness now checks a reject fixture in its header's environment.
- **R6.** `check` on the 444 budget-free hosted files under `tests/` gives
  output byte-identical to the baseline compiler's, and a counting test
  shows that hosted `check` never enters the evaluation.

## Found on the way

- **Equality glue** (c88eea5, its own commit). The inventory over the
  corpus crashed the emitter on tasks-v1 t07's reference: the glue for a
  union with a struct payload copied its builder by value (a Go panic),
  and then rendered the struct's field address through a format string
  that the `%` of the LLVM type name broke. The interpreter also had no
  `==` for arrays. All three are fixed, with `tests/run/eq_glue.kern`.
- **Floats were hosted.** Formatting and parsing a float
  (`String.push_f64`, `str.parse_f64`, `json.as_f64`,
  `json.number_f64`) reached `kern_str_f64_digits` or
  `kern_str_parse_f64`, which the freestanding runtime did not define, so
  such a program was rejected at the call. *Since 2026-11-04*
  (`specs/freestanding-float`, `docs/reports/freestanding-float.md`) the
  freestanding runtime defines both, and the inventory below no longer
  lists the four functions.
- **Robustness.** `check --env freestanding` over the 184 single-file
  programs of the corpus at both levels (368 checks) gave no internal
  error. 116 of the checks report `ENV_HOSTED_ONLY`, from hosted programs
  that use the clock, files or processes.

## Cleanup follow-up

The [self-hosted comparison](selfhost-correctness.md#freestanding-images)
found two omissions in the original recording. A cached drop body could
lose later use sites, and a library destructor called inside generated
code could be absent from the call graph. The inventory below includes
those dependencies. Each row combines the specializations reached by the
corpus. For example, a vector of files needs a close operation, while a
vector of integers does not.

## Library functions that reach the hosted runtime (R7)

The list covers the library functions the corpus compiles, not every
function of `std/`: the programs under `bench/kern/`, `examples/`,
`tests/run/`, `tests/trap/` and `tests/positive/`, and the agent suites'
references. `TestHostedOnlyInventory` generates it and fails when it is
stale.

<!-- hosted-only inventory: generated by TestHostedOnlyInventory -->
599 of 599 corpus programs lowered, at `--opt=debug`.

The two freestanding targets give the same list.

| library function | hosted-only entries it reaches |
|---|---|
| `ArenaIn.destructor` | `kern_mem_page_size`, `kern_mem_unmap` |
| `ArenaIn.release` | `kern_mem_page_size`, `kern_mem_unmap` |
| `ArenaIn.try_alloc` | `kern_mem_map`, `kern_mem_page_size`, `kern_mem_unmap` |
| `ArenaIn.try_grow` | `kern_mem_map`, `kern_mem_page_size`, `kern_mem_unmap` |
| `BoxIn.destructor` | `kern_mem_page_size`, `kern_mem_unmap` |
| `BoxIn.release` | `kern_mem_page_size`, `kern_mem_unmap` |
| `BoxIn.try_new_in` | `kern_mem_map`, `kern_mem_page_size` |
| `BufReader.fill` | `kern_io_read`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_read` |
| `BufReader.read_line` | `kern_io_read`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_read` |
| `BufWriter.destructor` | `kern_io_flush_stdout`, `kern_io_write`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_write` |
| `BufWriter.drain` | `kern_io_write`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_write` |
| `BufWriter.flush` | `kern_io_flush_stdout`, `kern_io_write`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_write` |
| `BufWriter.into_inner` | `kern_io_close`, `kern_io_write`, `kern_proc_close`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_write` |
| `BufWriter.write` | `kern_io_write`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_write` |
| `Channel.acquire` | `kern_park` |
| `Channel.await_item` | `kern_park` |
| `Channel.await_item_ns` | `kern_park_ns` |
| `Channel.await_space` | `kern_park` |
| `Channel.close` | `kern_unpark_all` |
| `Channel.destructor` | `kern_io_close`, `kern_net_close` |
| `Channel.gave` | `kern_unpark_one` |
| `Channel.len` | `kern_park`, `kern_unpark_one` |
| `Channel.recv` | `kern_park`, `kern_unpark_one` |
| `Channel.recv_ns` | `kern_park`, `kern_park_ns`, `kern_unpark_one` |
| `Channel.release` | `kern_io_close`, `kern_net_close` |
| `Channel.send` | `kern_park`, `kern_unpark_one` |
| `Channel.took` | `kern_unpark_one` |
| `Channel.try_recv` | `kern_park`, `kern_unpark_one` |
| `Channel.try_send` | `kern_park`, `kern_unpark_one` |
| `Channel.unlock` | `kern_unpark_one` |
| `Child.destructor` | `kern_proc_close`, `kern_proc_release` |
| `Child.id` | `kern_proc_pid` |
| `Child.kill` | `kern_proc_signal` |
| `Child.signal` | `kern_proc_signal` |
| `Child.take_fd` | `kern_proc_errno` |
| `Child.take_stderr` | `kern_proc_errno` |
| `Child.take_stdin` | `kern_proc_errno` |
| `Child.take_stdout` | `kern_proc_errno` |
| `Child.terminate` | `kern_proc_signal` |
| `Child.try_wait` | `kern_proc_wait` |
| `Child.wait` | `kern_proc_close`, `kern_proc_flush_inherited`, `kern_proc_release`, `kern_proc_wait` |
| `Child.wait_timeout` | `kern_proc_close`, `kern_proc_flush_inherited`, `kern_proc_wait` |
| `Command.check` | `kern_proc_errno` |
| `Command.child_env` | `kern_proc_env_at`, `kern_proc_env_count` |
| `Command.output` | `kern_join_drop`, `kern_join_get`, `kern_proc_close`, `kern_proc_env_at`, `kern_proc_env_count`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_flush_inherited`, `kern_proc_read`, `kern_proc_release`, `kern_proc_spawn`, `kern_proc_wait`, `kern_proc_write`, `kern_scope_drop`, `kern_scope_new`, `kern_scope_spawn` |
| `Command.output_timeout` | `kern_join_drop`, `kern_join_get`, `kern_proc_close`, `kern_proc_env_at`, `kern_proc_env_count`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_flush_inherited`, `kern_proc_read`, `kern_proc_release`, `kern_proc_signal`, `kern_proc_spawn`, `kern_proc_wait`, `kern_proc_write`, `kern_scope_drop`, `kern_scope_new`, `kern_scope_spawn` |
| `Command.spawn` | `kern_proc_env_at`, `kern_proc_env_count`, `kern_proc_errno`, `kern_proc_spawn` |
| `Command.spawn_modes` | `kern_proc_env_at`, `kern_proc_env_count`, `kern_proc_errno`, `kern_proc_spawn` |
| `Command.start_child` | `kern_proc_env_at`, `kern_proc_env_count`, `kern_proc_errno`, `kern_proc_spawn` |
| `Command.status` | `kern_proc_close`, `kern_proc_env_at`, `kern_proc_env_count`, `kern_proc_errno`, `kern_proc_flush_inherited`, `kern_proc_release`, `kern_proc_spawn`, `kern_proc_wait` |
| `Conn.exchange` | `kern_io_err_kind` |
| `Conn.next_request` | `kern_io_err_kind` |
| `Conn.receive` | `kern_io_err_kind` |
| `Conn.refuse` | `kern_io_err_kind` |
| `Conn.respond` | `kern_io_err_kind` |
| `Conn.serve` | `kern_io_err_kind` |
| `Context.accept` | `kern_io_err_code`, `kern_net_accept`, `kern_net_poller_set` |
| `Context.begin` | `kern_net_poller_set` |
| `Context.collect` | `kern_net_poller_wait` |
| `Context.disarm` | `kern_net_poller_set` |
| `Context.pause` | `kern_net_poller_wait` |
| `Context.read` | `kern_io_err_code`, `kern_net_close`, `kern_net_poller_set`, `kern_net_recv`, `kern_net_recv_fd` |
| `Context.retire` | `kern_net_poller_set` |
| `Context.spawn` | `kern_net_close` |
| `Context.still_watched` | `kern_io_err_code`, `kern_net_poller_set` |
| `Context.wait_for` | `kern_io_err_code`, `kern_net_poller_set` |
| `Context.write` | `kern_io_err_code`, `kern_net_poller_set`, `kern_net_send_timeout` |
| `Deque.make_room` | `kern_net_close`, `kern_shared_drop` |
| `Deque.push_back` | `kern_net_close`, `kern_shared_drop` |
| `Deque.push_front` | `kern_shared_drop` |
| `Deque.try_push_back` | `kern_net_close`, `kern_shared_drop` |
| `Deque.try_push_front` | `kern_shared_drop` |
| `Descriptor.adopt` | `kern_net_close`, `kern_net_fd_adopt` |
| `Descriptor.destructor` | `kern_net_close` |
| `Descriptor.into_file` | `kern_net_close`, `kern_net_fd_adopt` |
| `Descriptor.into_tcp_listener` | `kern_net_close`, `kern_net_fd_adopt` |
| `Descriptor.into_tcp_stream` | `kern_net_close`, `kern_net_fd_adopt` |
| `Descriptor.into_udp_socket` | `kern_net_close`, `kern_net_fd_adopt` |
| `Descriptor.into_unix_datagram` | `kern_net_close`, `kern_net_fd_adopt` |
| `Descriptor.into_unix_listener` | `kern_net_close`, `kern_net_fd_adopt` |
| `Descriptor.into_unix_stream` | `kern_net_close`, `kern_net_fd_adopt` |
| `Descriptor.kind` | `kern_net_fd_kind` |
| `File.close` | `kern_io_close` |
| `File.destructor` | `kern_io_close` |
| `File.lock` | `kern_io_flock` |
| `File.lock_range` | `kern_io_lock_range` |
| `File.metadata` | `kern_io_fstat` |
| `File.read` | `kern_io_read` |
| `File.read_all` | `kern_io_fstat`, `kern_io_read`, `kern_io_seek` |
| `File.seek` | `kern_io_err_code`, `kern_io_seek` |
| `File.set_len` | `kern_io_set_len` |
| `File.sync` | `kern_io_sync` |
| `File.try_lock` | `kern_io_err_kind`, `kern_io_flock` |
| `File.try_lock_range` | `kern_io_err_kind`, `kern_io_lock_range` |
| `File.unlock` | `kern_io_flock` |
| `File.unlock_range` | `kern_io_lock_range` |
| `File.write` | `kern_io_write` |
| `File.write_all` | `kern_io_write` |
| `Input.fill` | `kern_io_err_kind` |
| `Input.line` | `kern_io_err_kind` |
| `Input.move_to` | `kern_io_err_kind` |
| `LineBuf.read_line` | `kern_io_read` |
| `Logger.emit` | `kern_io_write` |
| `Loop.abort` | `kern_net_close`, `kern_net_poller_set` |
| `Loop.admit` | `kern_net_close` |
| `Loop.finish` | `kern_net_close`, `kern_net_poller_set` |
| `Loop.make` | `kern_net_poller_new` |
| `Loop.new` | `kern_net_poller_new` |
| `Loop.round` | `kern_net_close`, `kern_net_poller_set` |
| `Loop.run` | `kern_net_close`, `kern_net_poller_set`, `kern_net_poller_wait` |
| `Loop.settle` | `kern_net_close`, `kern_net_poller_set` |
| `Loop.simulated` | `kern_net_poller_new` |
| `Loop.spawn` | `kern_net_close`, `kern_net_poller_set` |
| `Loop.step_one` | `kern_net_close`, `kern_net_poller_set` |
| `Loop.turn` | `kern_net_close`, `kern_net_poller_set`, `kern_net_poller_wait` |
| `MapIn.destructor` | `kern_mem_page_size`, `kern_mem_unmap` |
| `MapIn.drop_table` | `kern_mem_page_size`, `kern_mem_unmap` |
| `MapIn.free_table` | `kern_mem_page_size`, `kern_mem_unmap` |
| `MapIn.release` | `kern_mem_page_size`, `kern_mem_unmap` |
| `MapIn.try_insert` | `kern_mem_map`, `kern_mem_page_size`, `kern_mem_unmap` |
| `MapIn.try_rebuild` | `kern_mem_map`, `kern_mem_page_size`, `kern_mem_unmap` |
| `MapIn.try_table` | `kern_mem_map`, `kern_mem_page_size`, `kern_mem_unmap` |
| `Mapping.destructor` | `kern_mem_unmap` |
| `Mapping.release` | `kern_mem_unmap` |
| `Mapping.sync` | `kern_mem_sync` |
| `Mutex.try_with` | `kern_mutex_data`, `kern_mutex_try_lock`, `kern_mutex_unlock` |
| `Once.call` | `kern_park`, `kern_unpark_all` |
| `PageAllocator.alloc` | `kern_mem_map`, `kern_mem_page_size` |
| `PageAllocator.free` | `kern_mem_page_size`, `kern_mem_unmap` |
| `Pipe.destructor` | `kern_proc_close` |
| `Pipe.read` | `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_read` |
| `Pipe.read_all` | `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_read` |
| `Pipe.read_timeout` | `kern_io_read_timeout`, `kern_proc_errno`, `kern_proc_fault_take` |
| `Pipe.write` | `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_write` |
| `Pipe.write_all` | `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_write` |
| `Poller.collect` | `kern_net_poller_wait` |
| `Poller.destructor` | `kern_net_close` |
| `Poller.new` | `kern_net_poller_new` |
| `Poller.unwatch` | `kern_net_poller_set`, `kern_signal_fd` |
| `Poller.wait` | `kern_net_poller_wait` |
| `Poller.wait_timeout` | `kern_net_poller_wait` |
| `Poller.watch` | `kern_io_err_code`, `kern_net_poller_set`, `kern_signal_fd` |
| `Pool.seed_generation` | `kern_test_require_hooks` |
| `PoolIn.destructor` | `kern_mem_page_size`, `kern_mem_unmap` |
| `PoolIn.release` | `kern_mem_page_size`, `kern_mem_unmap` |
| `PoolIn.try_alloc` | `kern_mem_map`, `kern_mem_page_size`, `kern_mem_unmap` |
| `PoolIn.try_grow` | `kern_mem_map`, `kern_mem_page_size`, `kern_mem_unmap` |
| `Rng.from_os` | `kern_rand_fill` |
| `RwLock.changed` | `kern_unpark_all` |
| `RwLock.read` | `kern_park`, `kern_unpark_all` |
| `RwLock.read_unlock` | `kern_unpark_all` |
| `RwLock.sleep` | `kern_park` |
| `RwLock.write` | `kern_park`, `kern_unpark_all` |
| `RwLock.write_unlock` | `kern_unpark_all` |
| `Signals.add` | `kern_signal_catch` |
| `Signals.descriptor` | `kern_signal_fd` |
| `Signals.destructor` | `kern_signal_close` |
| `Signals.try_next` | `kern_signal_wait` |
| `Signals.wait` | `kern_signal_wait` |
| `Signals.wait_timeout` | `kern_signal_wait` |
| `Stdin.read` | `kern_io_read` |
| `Stdout.flush` | `kern_io_flush_stdout` |
| `Stdout.write` | `kern_io_write` |
| `TcpListener.accept` | `kern_net_accept` |
| `TcpListener.accept_timeout` | `kern_net_accept` |
| `TcpListener.bind` | `kern_net_tcp_listen` |
| `TcpListener.bind_with_backlog` | `kern_net_tcp_listen` |
| `TcpListener.destructor` | `kern_net_close` |
| `TcpListener.local_addr` | `kern_net_addr` |
| `TcpStream.connect` | `kern_net_connect` |
| `TcpStream.connect_timeout` | `kern_net_connect` |
| `TcpStream.destructor` | `kern_net_close` |
| `TcpStream.hop_limit` | `kern_io_err_code`, `kern_net_get_opt` |
| `TcpStream.keepalive` | `kern_net_get_opt` |
| `TcpStream.linger` | `kern_net_get_opt` |
| `TcpStream.nodelay` | `kern_net_get_opt` |
| `TcpStream.read` | `kern_net_recv` |
| `TcpStream.read_timeout` | `kern_net_recv` |
| `TcpStream.recv_buffer` | `kern_io_err_code`, `kern_net_get_opt` |
| `TcpStream.send_buffer` | `kern_io_err_code`, `kern_net_get_opt` |
| `TcpStream.set_hop_limit` | `kern_io_err_code`, `kern_net_set_opt` |
| `TcpStream.set_keepalive` | `kern_net_set_opt` |
| `TcpStream.set_linger` | `kern_net_set_opt` |
| `TcpStream.set_nodelay` | `kern_net_set_nodelay` |
| `TcpStream.set_recv_buffer` | `kern_net_set_opt` |
| `TcpStream.set_send_buffer` | `kern_net_set_opt` |
| `TcpStream.try_read` | `kern_net_recv` |
| `TcpStream.try_write` | `kern_net_send_timeout` |
| `TcpStream.write` | `kern_net_send` |
| `TcpStream.write_all` | `kern_net_send` |
| `TcpStream.write_timeout` | `kern_net_send_timeout` |
| `UdpSocket.bind` | `kern_net_udp_bind` |
| `UdpSocket.broadcast` | `kern_net_get_opt` |
| `UdpSocket.destructor` | `kern_net_close` |
| `UdpSocket.hop_limit` | `kern_io_err_code`, `kern_net_get_opt` |
| `UdpSocket.local_addr` | `kern_net_addr` |
| `UdpSocket.recv_buffer` | `kern_io_err_code`, `kern_net_get_opt` |
| `UdpSocket.recv_from` | `kern_net_recv_from` |
| `UdpSocket.recv_from_timeout` | `kern_net_recv_from` |
| `UdpSocket.send_buffer` | `kern_io_err_code`, `kern_net_get_opt` |
| `UdpSocket.send_to` | `kern_net_send_to` |
| `UdpSocket.set_broadcast` | `kern_net_set_opt` |
| `UdpSocket.set_hop_limit` | `kern_io_err_code`, `kern_net_set_opt` |
| `UdpSocket.set_recv_buffer` | `kern_net_set_opt` |
| `UdpSocket.set_send_buffer` | `kern_net_set_opt` |
| `UnixDatagram.bind` | `kern_io_err_code`, `kern_net_unix_dgram` |
| `UnixDatagram.destructor` | `kern_net_close` |
| `UnixDatagram.recv_from` | `kern_net_unix_recv_from` |
| `UnixDatagram.recv_from_timeout` | `kern_net_unix_recv_from` |
| `UnixDatagram.send_to` | `kern_net_unix_send_to` |
| `UnixListener.accept` | `kern_net_accept` |
| `UnixListener.accept_timeout` | `kern_net_accept` |
| `UnixListener.bind` | `kern_net_unix_listen` |
| `UnixListener.bind_with_backlog` | `kern_net_unix_listen` |
| `UnixListener.destructor` | `kern_net_close` |
| `UnixStream.connect` | `kern_net_unix_connect` |
| `UnixStream.destructor` | `kern_net_close` |
| `UnixStream.pair` | `kern_net_unix_pair` |
| `UnixStream.peer_credentials` | `kern_net_peer_cred` |
| `UnixStream.read` | `kern_net_close`, `kern_net_recv`, `kern_net_recv_fd` |
| `UnixStream.read_timeout` | `kern_net_close`, `kern_net_recv`, `kern_net_recv_fd` |
| `UnixStream.recv_buffer` | `kern_io_err_code`, `kern_net_get_opt` |
| `UnixStream.recv_with` | `kern_net_recv_fd` |
| `UnixStream.recv_with_timeout` | `kern_net_recv_fd` |
| `UnixStream.send_buffer` | `kern_io_err_code`, `kern_net_get_opt` |
| `UnixStream.send_file` | `kern_net_send_fd` |
| `UnixStream.send_with` | `kern_net_send_fd` |
| `UnixStream.set_recv_buffer` | `kern_net_set_opt` |
| `UnixStream.set_send_buffer` | `kern_net_set_opt` |
| `UnixStream.try_read` | `kern_net_close`, `kern_net_recv`, `kern_net_recv_fd` |
| `UnixStream.try_write` | `kern_net_send_timeout` |
| `UnixStream.write_all` | `kern_net_send` |
| `UnixStream.write_timeout` | `kern_net_send_timeout` |
| `Vec.clear` | `kern_io_close`, `kern_join_drop`, `kern_net_close`, `kern_proc_close`, `kern_proc_release`, `kern_shared_drop`, `kern_thread_drop` |
| `Vec.destructor` | `kern_io_close`, `kern_join_drop`, `kern_net_close`, `kern_proc_close`, `kern_proc_release`, `kern_shared_drop`, `kern_thread_drop` |
| `Vec.release` | `kern_io_close`, `kern_join_drop`, `kern_net_close`, `kern_proc_close`, `kern_proc_release`, `kern_shared_drop`, `kern_thread_drop` |
| `Vec.remove_prefix` | `kern_net_close` |
| `Vec.try_with_capacity` | `kern_net_close`, `kern_shared_drop` |
| `VecIn.destructor` | `kern_mem_page_size`, `kern_mem_unmap` |
| `VecIn.release` | `kern_mem_page_size`, `kern_mem_unmap` |
| `VecIn.seed_len` | `kern_test_require_hooks` |
| `VecIn.try_grow` | `kern_mem_map`, `kern_mem_page_size`, `kern_mem_unmap` |
| `VecIn.try_push` | `kern_mem_map`, `kern_mem_page_size`, `kern_mem_unmap` |
| `VecIn.try_reserve` | `kern_mem_map`, `kern_mem_page_size`, `kern_mem_unmap` |
| `WaitGroup.done` | `kern_unpark_all` |
| `WaitGroup.wait` | `kern_park`, `kern_unpark_all` |
| `Walker.next` | `kern_io_err_code`, `kern_io_list`, `kern_io_stat` |
| `Walker.visit` | `kern_io_stat` |
| `fs.names_in` | `kern_io_err_code`, `kern_io_list`, `kern_io_stat` |
| `http.error_from` | `kern_io_err_kind` |
| `http.finish` | `kern_io_err_kind` |
| `http.finish_chunked` | `kern_io_err_kind` |
| `http.read_body` | `kern_io_err_kind` |
| `http.read_chunks` | `kern_io_err_kind` |
| `http.read_fields` | `kern_io_err_kind` |
| `http.read_request` | `kern_io_err_kind` |
| `http.read_request_body` | `kern_io_err_kind` |
| `http.read_request_head` | `kern_io_err_kind` |
| `http.read_response` | `kern_io_err_kind` |
| `http.start_line` | `kern_io_err_kind` |
| `http.stream_result` | `kern_io_err_kind` |
| `http.write_chunk` | `kern_io_err_kind` |
| `http.write_last_chunk` | `kern_io_err_kind` |
| `http.write_request` | `kern_io_err_kind` |
| `http.write_response` | `kern_io_err_kind` |
| `http.write_response_head` | `kern_io_err_kind` |
| `io.args` | `kern_io_arg`, `kern_io_argc` |
| `io.canonicalize` | `kern_io_getcwd`, `kern_io_readlink`, `kern_io_realpath` |
| `io.copy_file` | `kern_io_close`, `kern_io_err_code`, `kern_io_open`, `kern_io_read`, `kern_io_write` |
| `io.create` | `kern_io_err_code`, `kern_io_open` |
| `io.create_dir_all` | `kern_io_err_code`, `kern_io_err_kind`, `kern_io_mkdir`, `kern_io_stat` |
| `io.current_dir` | `kern_io_getcwd`, `kern_io_readlink`, `kern_io_realpath` |
| `io.error_of` | `kern_io_err_code` |
| `io.exists` | `kern_io_stat` |
| `io.flush_stdout` | `kern_io_flush_stdout` |
| `io.hard_link` | `kern_io_link` |
| `io.is_dir` | `kern_io_stat` |
| `io.is_terminal` | `kern_io_is_terminal` |
| `io.kind` | `kern_io_err_kind` |
| `io.kind_of` | `kern_io_kind` |
| `io.list_dir` | `kern_io_list` |
| `io.make_dir` | `kern_io_mkdir` |
| `io.make_temp_dir` | `kern_io_temp` |
| `io.make_temp_file` | `kern_io_temp` |
| `io.make_tree` | `kern_io_err_code`, `kern_io_err_kind`, `kern_io_mkdir`, `kern_io_stat` |
| `io.metadata` | `kern_io_stat` |
| `io.open` | `kern_io_err_code`, `kern_io_open` |
| `io.open_append` | `kern_io_err_code`, `kern_io_open` |
| `io.open_read` | `kern_io_err_code`, `kern_io_open` |
| `io.read_dir` | `kern_io_list`, `kern_io_stat` |
| `io.read_file` | `kern_io_close`, `kern_io_fstat`, `kern_io_open`, `kern_io_read`, `kern_io_seek` |
| `io.read_from` | `kern_io_fstat`, `kern_io_read`, `kern_io_seek` |
| `io.read_link` | `kern_io_getcwd`, `kern_io_readlink`, `kern_io_realpath` |
| `io.read_stdin` | `kern_io_fstat`, `kern_io_read`, `kern_io_seek` |
| `io.read_to_end` | `kern_io_read`, `kern_net_recv` |
| `io.remove_dir` | `kern_io_rmdir` |
| `io.remove_dir_all` | `kern_io_err_code`, `kern_io_list`, `kern_io_remove`, `kern_io_rmdir`, `kern_io_stat` |
| `io.remove_file` | `kern_io_remove` |
| `io.rename` | `kern_io_rename` |
| `io.set_mode` | `kern_io_chmod` |
| `io.symlink` | `kern_io_symlink` |
| `io.symlink_metadata` | `kern_io_stat` |
| `io.temp_path` | `kern_io_temp` |
| `io.text_of` | `kern_io_getcwd`, `kern_io_readlink`, `kern_io_realpath` |
| `io.write_all` | `kern_io_write` |
| `io.write_file` | `kern_io_close`, `kern_io_open`, `kern_io_write` |
| `io.write_from` | `kern_io_write`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_write` |
| `io.write_stderr` | `kern_io_write` |
| `io.write_stdout` | `kern_io_write` |
| `io.write_to` | `kern_io_write`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_write` |
| `mem.map_file` | `kern_io_err_code`, `kern_io_fstat`, `kern_mem_map_file` |
| `mem.page_size` | `kern_mem_page_size` |
| `mem.pages_for` | `kern_mem_page_size` |
| `net.interface_index` | `kern_net_if_index` |
| `net.interface_name` | `kern_net_if_name` |
| `net.opt_count` | `kern_io_err_code`, `kern_net_get_opt` |
| `net.opt_flag` | `kern_net_get_opt` |
| `net.opt_get` | `kern_net_get_opt` |
| `net.opt_set` | `kern_net_set_opt` |
| `net.opt_set_flag` | `kern_net_set_opt` |
| `net.opt_set_hops` | `kern_io_err_code`, `kern_net_set_opt` |
| `net.parse_addr` | `kern_net_if_index` |
| `net.parse_scope` | `kern_net_if_index` |
| `net.resolve` | `kern_net_resolve` |
| `net.sock_addr` | `kern_net_addr` |
| `net.unix_recv` | `kern_net_close`, `kern_net_recv`, `kern_net_recv_fd` |
| `process.env` | `kern_proc_env_at`, `kern_proc_env_count` |
| `process.env_entry` | `kern_proc_env_at` |
| `process.env_entry_into` | `kern_proc_env_at` |
| `process.errno_err` | `kern_proc_errno` |
| `process.fail_next_io` | `kern_proc_fault_arm` |
| `process.gather` | `kern_join_drop`, `kern_join_get`, `kern_proc_close`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_read`, `kern_proc_write`, `kern_scope_drop`, `kern_scope_new`, `kern_scope_spawn` |
| `process.gather_timed` | `kern_join_drop`, `kern_join_get`, `kern_proc_close`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_flush_inherited`, `kern_proc_read`, `kern_proc_signal`, `kern_proc_wait`, `kern_proc_write`, `kern_scope_drop`, `kern_scope_new`, `kern_scope_spawn` |
| `process.is_epipe` | `kern_proc_errno` |
| `process.read_end` | `kern_proc_close`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_read` |
| `process.stop` | `kern_proc_close`, `kern_proc_flush_inherited`, `kern_proc_signal`, `kern_proc_wait` |
| `process.write_end` | `kern_proc_close`, `kern_proc_errno`, `kern_proc_fault_take`, `kern_proc_write` |
| `rand.below` | `kern_rand_fill` |
| `rand.fill` | `kern_rand_fill` |
| `rand.system_u64` | `kern_rand_fill` |
| `rand.u64` | `kern_rand_fill` |
| `signal.catch` | `kern_signal_catch`, `kern_signal_close`, `kern_signal_open` |
| `signal.ignore` | `kern_signal_set` |
| `signal.raise` | `kern_signal_raise` |
| `signal.reset` | `kern_signal_set` |
| `testing.seed_generation` | `kern_test_require_hooks` |
| `time.wall_nanos` | `kern_time_wall_ns` |
<!-- end of the hosted-only inventory -->
