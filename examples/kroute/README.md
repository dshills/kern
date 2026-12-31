# kroute

A journey planner over a timetable of direct services, written in Kern with
its standard library and nothing else. For each query it prints the earliest
arrival, and the fewest legs that any journey arriving then takes.

From the root of the repository, with Go and clang:

```sh
go build -o /tmp/kern ./cmd/kern
/tmp/kern build --opt=release -o /tmp/kroute examples/kroute/kroute.kern
/tmp/kroute <<'END'
T Airport Centre 0 20
T Centre  Harbour 20 35
T Airport Harbour 5 50
Q Airport Harbour 0
Q Airport Harbour 1
Q Harbour Airport 0
Q Museum  Museum  7
END
```

```text
35 2
50 1
NONE
7 0
```

`--opt=debug` makes a debug build, and
`/tmp/kern run examples/kroute/kroute.kern` runs the interpreter.

## Input

Lines end with LF or CRLF, the last one optionally. Fields are separated by
any ASCII whitespace, a lone carriage return included, and blank lines are
ignored.

| Record | Meaning |
| --- | --- |
| `T FROM TO DEPART ARRIVE` | A service in one direction. Any number, in any order, duplicates allowed. |
| `Q FROM TO START` | A query. One or more, after every service. |

- A station is 1 to 32 letters, digits and underscores; case matters.
- A time is a decimal whole number from 0 to 1000000000, without a sign.
  Leading zeros are accepted. A service arrives later than it departs.
- A connection may wait any time, or none: a service that departs at the
  very time another arrives can be caught.
- From a station to itself the answer is `START 0`, whether or not a service
  names the station. Any other query about an unknown station is `NONE`.

The answers are written only when the whole input is valid.

| Exit status | |
| --- | --- |
| 0 | Every query was answered. |
| 1 | The input is not valid, or could not be read, or the output could not be written. Standard error says which, with the line. |
| 2 | An argument was given; kroute takes none. |

## Method

A query is one pass over the services in order of arrival. Just before an
arrival at time *t* takes effect, every service departing before *t* is
boarded, with one leg more than the fewest known to its station. Exactly the
arrivals up to its departure have been counted by then, since any later one
would have boarded it first. So a later arrival with fewer legs is used by
the services it can still catch, without keeping a list of alternatives
per station. The first arrival at the destination ends the search, once the
others at that same time have been seen.

With *N* services, reading takes O(*N* log *N*), and a query O(*N*) time and
memory at worst. The only limits are memory and 2^32 services.

## Tests

```sh
python3 examples/kroute/test_kroute.py
```

This builds the compiler, then kroute for debug and release, in a temporary
directory (`KERN=/path/to/kern` uses a compiler already built). It runs the
rules above case by case on both builds and in the interpreter, compares 400
random timetables and one of 20,000 services, 1,000 stations and 100 queries
with an independent search by rounds, and answers 100 queries of 10,000 legs.
