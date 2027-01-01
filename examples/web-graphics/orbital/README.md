# Orbital

Fly KRN 07 to the station, take over during a computer-guided approach,
or change a relative orbit with a short burn. All four exercises start
on standby. The standalone page works offline.

![Orbital in chase view above a sunlit cloud deck](../../../docs/images/orbital.jpg)

To inspect the same spacecraft and station without Three.js, build the
[WebGL 2 and WebGPU diagnostic](diagnostic/README.md). All renderers use the
camera planes chosen in Kern. The trajectory view uses a 10 m near plane
to keep solar cells distinct from their frames at orbital distances.
The chase and docking cameras retain their 25 mm near plane.

## Launch

Use the [web graphics prerequisites](../README.md#run-the-examples).
From the repository root run the following commands.

```sh
npm --prefix examples/web-graphics ci
npm --prefix examples/web-graphics run orbital
```

Open `dist/web-graphics/orbital/index.html` or run
`npm --prefix examples/web-graphics run dev:orbital` for a loopback URL.
Auto mode prefers WebGPU with a WebGL 2 fallback. Append
`?renderer=webgl2` or `?renderer=webgpu` to force a backend. The desktop
header identifies the actual renderer and target. The optional
`npm --prefix examples/web-graphics run orbital -- --target wasm64`
writes a separate `index64.html` for browsers that support memory64.

## First flight

Press **G** for Auto dock. Watch the main nozzle during acceleration.
Switch to **3** to see the unpowered path, then **2** when the range
falls below 10 m. In Scope, the brackets mark the station port. The
diamond indicates sideways velocity. Center both on the crosshair.
Try **1** again to watch the rings meet.

| Keys | Action |
| --- | --- |
| W / S | Accelerate toward the station plane / away from it |
| A / D | Translate left / right as seen through the nose |
| Q / E | Translate down / up |
| Shift | Hold for fine thrust, 0.08 instead of 0.48 m/s² per axis |
| M | Show the touch controls, including a latching fine mode |
| B | Match velocity and hold position, or release to coast |
| G | Engage automatic docking, or release to coast |
| 1 / 2 / 3 | Chase / Scope / Trajectory |
| P | Show or hide the coast forecast |
| Space / T / R | Play or pause / change time scale / restart |
| ? | Open the in-flight guide |

A manual burn takes control immediately. Releasing the key leaves
velocity intact. A negative closing speed means the gap along the
approach axis is opening. Offset measures the distance from the port axis.
The Δv bar tracks remaining impulse per unit mass. With no reserve left,
there is no thrust, even under automatic control.

| Exercise | Starting condition | Try |
| --- | --- | --- |
| Final approach | 38 m along track, 4.85 m off axis | Dock under manual control |
| Cross drift | 95 m along track with lateral velocity | Arrest drift before closing |
| Rendezvous | 250 m along track, receding | Compare a coast against the guided path |
| Free drift | 220 m along track with a small radial velocity | Follow the full ellipse, then change it with E |

In Final approach, this manual flight works at simulation time. Tap **E**
for 0.1 s, hold **W** for 2.4 s, coast for 19.3 s, hold **S** for 3.1 s,
hold **A** for 0.4 s and coast to contact. The test replay arrives about
7 cm off center. Human timing varies. Use fine thrust or Brake to adjust.
A soft capture requires offset ≤ 25 cm, closing speed ≤ 0.20 m/s and
lateral speed ≤ 0.08 m/s at the plane. Missing the port, hard contact and
leaving the 500 m exercise area each end the run.

![Docking scope with the projected point of contact and velocity marker](../../../docs/images/orbital-scope.jpg)

## What the path means

The dots show what happens if thrust stops now. They move during a burn.
Ordinarily they are spaced 2.5 s apart over the next minute. The first
crossing of the port plane ends the displayed path. Amber warns of a
miss or hard contact. Prediction beyond the exercise boundary is
illustrative. The exercise still ends at 500 m.

Choose **Free drift**, leave Trajectory selected, and press **Space**.
The ellipse takes about 46 real seconds at 120×. The coast forecast in
this view spans one revolution, about 92 simulated minutes.
Pulse **E** to change the ellipse. Try **W** to introduce along-track
drift. Thrust returns the 120× clock to 1×. Press **T** to cycle
through 1×, 4× and 120× while coasting. Activating guidance returns
the forecast to the one-minute horizon.

## Inside the example

[flight.kern](flight.kern) integrates the linearized Hill equations
around a circular reference orbit with a fixed 1/60 s midpoint step.
Positions are metres relative to the station. X is orbit normal, Y is
radially outward and Z is along track. The nose faces −Z. For mean
motion n = 0.001133 rad/s the coast accelerations are

```text
ax = −n² x
ay = 3 n² y + 2 n vz
az = −2 n vy
```

Free drift starts on the solution y = 50 sin(nt), z = 120 + 100 cos(nt).
The tests compare both the forecast and a complete simulated revolution
against this independent solution. Automatic docking shapes a target
closing rate from the remaining distance and offset, then limits the
resulting acceleration vector to the available thrust. This is a
translation exercise with locked attitude, a point contact test at the
port plane, and a simplified propellant budget. It omits full hull
collisions, attitude dynamics, drag and perturbations.

[parts.kern](parts.kern) and [hardware.kern](hardware.kern) revolve
profiles, assemble instanced hardware and drive the cameras and nozzles.
[main.kern](main.kern) wraps the standard scene records in ORB1. The
16-byte input prefix holds the tag, thrust mask, command and zero word.
The 384-byte output prefix carries eight header words, ten floats for
motion, burn and reserve, 24 XYZ predictions, then six floats for contact
time, X, Y, closing rate, predicted outcome and sample spacing.
[The host codec](../scene-orb1.mjs) validates these before publication.
The desktop and touch controls use the same input channel.

[Kern projection](projection.kern) maps the ship, predicted path and
contact point to HUD coordinates and computes the diagnostic renderers'
`viewProjection` matrices via `std/linalg`. The host passes the active
camera and viewport to an `ORBP` or `ORBM` request through the same
`scene_step` export. Both share one pre-reserved scratch page in the
flight instance and leave the ORB1 simulation state untouched. The host
draws the resulting markers on the overlay canvas.

The renderer builds its own solar cells, foil, thermal blankets and
reflection environment. [The sky shader](sky.mjs) intersects each view
ray with a sphere, layers cloud noise over a synthetic coastline, and
fades toward the atmospheric limb. The geography, sun and lighting are
art directed. No remote assets or tracking services are used.

## Verification

Build both flight targets first. From the repository root, build the
[procedural material maps](surfaces/README.md) and their preview before
running the flight, surface and browser checks.

```sh
node examples/web-graphics/orbital/surfaces/build.mjs
node --test tests/web-graphics/orbital/*.test.mjs
npm --prefix examples/web-graphics test
node tests/web-graphics/orbital/browser.mjs
WEBKIT=1 node tests/web-graphics/orbital/browser.mjs auto webgl2
python3 examples/web-graphics/test/safari.py --orbital
node tests/web-graphics/orbital/capture.mjs
```

The default browser matrix uses Chrome. The WebKit command needs the
Playwright WebKit browser. Safari uses its own WebDriver and requires
remote automation. The capture command requires FFmpeg. It advances the
browser clock at 25 frames per second while using the release controls.
Find the silent walkthrough at `dist/web-graphics/orbital/orbital.mp4`
and three stills in the adjacent `capture/` directory.
