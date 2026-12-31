# transit-routes

Finds the route with the fewest hops between stations of a fictional transit
map, with `Distances` from `std/graph`.

Alder, Birch, Cedar, Dune and Elm are linked. Every link runs both ways except
the one from Elm to Alder. No link serves Fern.

```text
Alder --- Birch
  |         |
Cedar --- Dune --- Elm ---> Alder
```

`measure` finds the hops from one station to all others, but a rider needs the
hops to a destination:

- **Measure.** Reverse the links with `graph.transpose` and measure from the destination.
  `to(station)` is then the hops left from that station. One measure serves
  every start.
- **Ride.** Follow the links as they really run, each time to a station with
  one hop less. When several qualify, take the lowest numbered. The order in
  which links are listed changes nothing.

`to` gives `None` for a station that cannot reach the destination. No other
station can reach Fern, or be reached from it.

On V stations and E links, building both sets of links and measuring takes
O(V + E) time. A route looks at each link leaving its stops once.

`first_route` is the reference. It tries every list of stops, shorter lists
first and lists of one length in station order, and takes the first that rides
the links. It is compared with every route on this map, and with the routes to
the last station on every map of up to 4 stations. A mismatch makes the program
exit with status 1.

## Run

From the repository root, with `kern` on `PATH`:

```sh
kern run examples/transit-routes/main.kern
mkdir -p dist
kern build --opt=release -o dist/transit-routes examples/transit-routes/main.kern
dist/transit-routes
```

## Expected output

Stations are numbered in alphabetical order. Each line gives the hops and the
stops.

```text
to Elm
  3: Alder > Birch > Dune > Elm
  2: Birch > Dune > Elm
  2: Cedar > Dune > Elm
  1: Dune > Elm
  0: Elm
  -: Fern has no route
to Alder
  0: Alder
  1: Birch > Alder
  1: Cedar > Alder
  2: Dune > Birch > Alder
  1: Elm > Alder
  -: Fern has no route
to Fern
  -: Alder has no route
  -: Birch has no route
  -: Cedar has no route
  -: Dune has no route
  -: Elm has no route
  0: Fern
reference agrees on this map and 4165 small ones
```
