# Freefall · Des Moines, Iowa

The default flight is a 60-second film with an original orchestral and
electronic score. Press **Play with score** to start. The audio clock
drives the Kern camera and traffic so slower frames do not delay a cue.
The player loops with the music. The older silent flights are available
at `?classic` (eight shots) and `?tour` (one continuous take). Each lasts
136 seconds.

| Time | Flight |
| --- | --- |
| 0–7.5 s | Approach 801 Grand above the rooftops. |
| 7.5–13.125 s | Roll into a steep dive and level out on the downbeat. |
| 13.125–20.625 s | Race along Grand Avenue, passing traffic under the skywalk. |
| 20.625–30 s | Pitch up beside 801 Grand and bank around its crown. |
| 30–46.875 s | Dive toward the river, skim the spillway and pass under four bridges. |
| 46.875–60 s | Climb clear, then cut to the gold dome as the music resolves. |

## Watch and control the flight

Follow the [web graphics prerequisites](../README.md#run-the-examples).
From the repository root run

```sh
npm --prefix examples/web-graphics ci
npm --prefix examples/web-graphics run dev:des-moines
```

Open the printed loopback URL. For an offline copy, run
`npm --prefix examples/web-graphics run des-moines` and open
`dist/des-moines/index.html` directly. This single file includes the
wasm32 scene, host, survey, imagery, sky and score. No tile service, access key
or Python environment is needed to watch or build the flight.

Try [Kern Render](../render/README.md) with `?render=all`. For a direct
comparison, pause at the same point with `?render=classic&t=16.5` and
`?render=all&t=16.5`. The individual modes are `materials`, `atmosphere`,
`lighting`, `illumination` and `volumetric`. Compare `?render=atmosphere&t=43`
with `?render=volumetric&t=43` to see the cloud decks and river mist.
Use `cityStats().renderMode` to check the active mode.
Try `?render=illumination&t=16.5` to isolate the light reflected by nearby
buildings on Grand Avenue. In illumination and all modes, `cityStats().probes`
reports grid cells, occupied ray samples and one-time bake time in milliseconds.
Add `&taa=1` to any render preset or use `?taa=1` alone to try
[temporal anti-aliasing](../render/README.md#temporal-anti-aliasing).
Press Play to build history. `cityStats().taa` reports frame age and the
maximum history weight before per-pixel rejection. In capture mode
`shoot(t, true)` stays independent of earlier frames. Use
`shoot(t, true, true)` on successive animation frames to retain history.
These options leave the flight, soundtrack and tree detail settings alone.

| Control | Action |
| --- | --- |
| Click the scene or press Space | Pause or resume |
| M or speaker icon | Mute or restore the score |
| Drag horizontally | Look to the side until release |
| Scrub or use ← / → | Seek to a moment or jump five seconds |
| H | Hide or restore the overlay. Tap the clean view to restore it. |
| Fullscreen icon | Enter or leave fullscreen where available |

Use `?t=14` for the street run, `?t=18.35` for the signs by the skywalk, `?t=23` for 801 Grand,
`?t=41` for the river or `?t=54` for the Capitol. Use `?clean` and press
Space for playback without controls. Controls fade during playback and return on pointer or keyboard
input. Reduced motion starts paused. The altitude is in metres relative
to the river datum. The header reports the actual backend. Auto tries
WebGPU first. Use `?renderer=webgpu` or `?renderer=webgl2` to require one.

## Verify and export

After the build, run

```sh
npm --prefix examples/web-graphics run test:des-moines
npm --prefix examples/web-graphics run film:des-moines
```

The test checks Freefall at 48 samples per second, including street
height, clearance between road bridge piers, cuts and wraparound. It
also checks the three rows of cars for speed, spacing and camera clearance,
and checks street trees for clearance over vehicles and beside storefronts.
Across the city it matches trunks to the original canopy returns and terrain,
checks that discarded peaks overlap taller or equal crowns and verifies
that the bank plantings follow the slope beside the pedestrian bridge.
It checks that the ground stays below the promenade coping, that grading
only lowers nearby terrain and that the bridge landings stay seated.
It checks that the pool above the Center Street Dam ends inside the bank
walls, the concrete return or the spillway, that its taper stays under I-235
and that every route clears the raised water.
[forest-test.mjs](forest-test.mjs) compares the culled trees with a scan of
every tree along all three flights, for the camera and its reflection.
It also checks each tree's level of detail, its hysteresis and seeks.
For the Capitol it checks the trunks against the rendered ground artwork,
tests the spacing of neighboring crowns and verifies tree heights against
the terrain. It samples both older routes ten times per second and verifies
tree and shrub counts.
It checks projected roof coordinates, heights of the five Capitol finials
and the number of round dormers on each dome. It checks parked cars for
clearance, open transfer aisles and tire contact against the original
terrain triangles. Along Grand Avenue it verifies door setbacks and both
sides of the skywalk. At 801 Grand it checks window counts by floor and
sill projections on all four sides. It captures the skyline, street,
tower close-up, dam, Capitol and east lots
after seeking. It exercises the standalone page offline
in Chrome, including score playback, muting, picking, scrubbing, resizing and both forced renderers.
Pass `-- auto webgl2` to select modes on a machine without WebGPU.

The optional export needs Chrome with H.264 WebCodecs and FFmpeg on PATH.
It renders 2,880 frames at 1920 × 1080 and 48 fps, with stereo AAC
audio from [freefall.mp3](freefall.mp3), into `dist/des-moines/Freefall.mp4`.
The upper-right [Made with Kern](https://kernlang.org/) badge uses the
[official Kern mark](../../../docs/brand/kern-mark-dark.svg). It remains
visible when controls fade. Press H or use `?clean` to hide it in the
player. The film includes the same mark and domain throughout. Both fixed-time export and interactive
playback use the same scene and camera. Each movie frame blends two
time samples for motion blur. The encoder flushes after each frame to
avoid repeating stale images during offline capture.

## Scene and data

[main.kern](main.kern) uses `std/scene` for the camera, controls, light
placements, bridge structures, moving traffic, architectural profiles,
tree crowns and rooftop equipment. [build.mjs](build.mjs) embeds the
canopy and roof placement tables and a crop of the terrain elevations into
a staging copy before compilation.
The 8 m survey grid is coarser than the promenade, so the raw bank cuts
through its coping. The build compiles the scene once to read the coping
from Kern, and [terrain.mjs](terrain.mjs) makes the smallest height changes
that keep the ground below it. A second compile places trees and shrubs on
the graded bank. `survey.gz` keeps the measured heights.
[film.mjs](film.mjs) loads the static survey as a model through the shared
Three.js scene view and shades the façades, grass, water, glass and sky.
The fourth aerial band distinguishes vegetation from pavement. The river
reflects the city through a moving ripple field. The spillway has a
separate raised mesh that stays clear of the dam crest as it moves. Above
the dam a second water surface sits 1.18 m over the datum, between the bank
walls. It slopes back to the river beneath the I-235 deck, where the change
in level is out of sight. Both levels share one material and one mirror,
which follows the level of the water under the camera. Contact shadows,
height-dependent haze and a subtle bloom pass tie the layers together.

The camera interpolates position, heading, pitch, bank and field of view
between timed keys in each shot. The page applies the bank after the
shared host points the camera at its target.

### River crossings

At `?render=all&t=31.5`, look along the cables of the Women of Achievement
Bridge for the hanger collars, transverse ribs and walkway joints. At
`?render=all&t=41` the camera passes under the road girders. At 43 seconds
the raised rail, drainage pipes and pointed pier ends stand out against the
water. These are illustrative structural details fitted to the existing
spans. They do not reproduce engineering drawings of individual bridges.

Kern batches the new parts with the existing materials. The renderer gives
only the bridge concrete a weathered finish and sets the wet band from
the local river level. The rest of the city keeps its original materials.

### Grand Avenue

This part of the route follows the westbound direction in the map data.
Kern generates three car bodies from transverse sections and places
18 moving vehicles and nine parked cars. Wheel rotation follows distance
travelled. The host shades the glass, bodywork, rear lights, rims and
fictional plates in vehicle coordinates. The moving contact shadows stay
separate from the static city shadow map. The lane layout, traffic,
shopfronts, signals and skywalk are illustrative.

Four blocks have modeled transoms, recessed entrances, canopies and
stone returns. Kern places one fascia and one projecting sign at each of
32 entrances. The names and symbols are fictional. The renderer draws
a shared texture atlas locally, with one row per pair in instance order.
The shop shader projects the view onto a ceiling and back
wall so fixtures and displays move behind the frames. The skywalk has
two glazed elevations around columns, rails and overhead lights.

Each block has a slatted bench, a ribbed litter bin, three loop bicycle
stands and a hydrant on each sidewalk. The transit flags and timetable
cases face the approaching camera. Pay stations stand on the parking
side. These are illustrative placements. The tests check the curbside
strip against doorways, tree grates, lamp posts and intersections, and
compare hydrant positions with parked cars. Try `?t=15.45` for the bench
and bike stands on opposite sides of the street.

At `?t=15.7` a pair walks past the shops and a passenger sits across
the street. Kern animates 32 walkers and four seated figures across
the four blocks. The body parts are meshes built from elliptical sections.
Walkers follow short paths, with three pairs sharing pace but taking
different strides. During stance the shoe moves back relative to the hip
by the distance travelled. A two-segment leg solve places the knee.
The renderer adds individual fabric colours, hair, skin, shoes and soft
contact shadows. Kern shapes each head from horizontal sections, with
a continuous bridge, recessed eye sockets and cheekbones. The renderer
paints the eyes, brows, lips and skin shading in local millimetres on
one texture layer per person. Mipmaps filter those details as the camera
pulls away. These are fictional figures designed for street-pass distances.
The tests check facial contours, grounding, foot slip, spacing and seating
from the exported transforms throughout the 48 fps street sequence.

A lidar canopy peak can fall several metres from the base of a tree.
The converter excludes peaks within estimated road widths using the
transportation layer of the same vector tiles as the buildings.
On the modeled blocks it reserves the sidewalk too. Kern places 32
street trees in sidewalk grates with tapered branches and denser foliage.
The planting locations and road widths are estimates.

### City trees and riverbanks

The build samples the surveyed ground triangle below each lidar peak to
1/80 m and packs the peaks in descending height order. During setup Kern
uses a 16 m grid to reject duplicates. Outside the Capitol grounds it keeps
21,754 trees from 25,572 returns. Trees along Grand Avenue have narrower
crowns to leave room for the storefronts. The riverbank planting beds
follow the embankment sections and leave both bridge approaches clear.

All three flight paths contribute to detail selection. Kern samples the
camera position and field of view 256 times at startup. Trees near the
camera use all 600 leaf sprays and the full branch structure. The other
two versions use 150 and 45 sprays of the same four crown shapes. The
selected geometry stays fixed through playback, turns and seeks unless
`?lod=1` is set. The renderer uses a soft shade texture under the crowns in addition to the
directional shadows.

[forest/main.kern](forest/main.kern) culls these trees with
[`std/cull`](../../../docs/cull.md). It sorts them along a Morton curve and
builds one hierarchy of bounds at startup. [forest.mjs](forest.mjs) runs it as
a second wasm32 module. The camera and the river's reflection each query it
with their own projection, then draw only the matching trees with one
instanced call per mesh. Each pass has separate matrix buffers because the
reflection renders partway through the main pass. The classic sun map draws the original batches once. In lighting and all
modes each cascade queries the same hierarchy with its own orthographic
camera. Shadows keep authored detail even with adaptive camera LOD. Park and street trees are not part of this set.

Use `?lod=1` to adapt the detail of these trees with
[`std/lod`](../../../docs/lod.md). It is off by default and needs culling.
The mesh chosen at setup is the finest a tree can use. Smaller trees switch to
a coarser mesh of the same crown shape.

- Kern measures the projected diameter of each tree's box in an image 1,080
  pixels tall, so the window size does not matter. Below 120 pixels a tree
  uses 150 sprays, and below 44 pixels 45. That is about half the size at
  which setup accepts the same meshes.
- A tree refines at once. It coarsens only 15% below a limit, so small camera
  movements do not make it flicker. Switches are not blended.
- The camera and the reflection keep separate levels. A seek, a new loop or a
  time jump over a second forgets them, so the trees drawn then depend only on
  the time and view. Every captured frame is a seek.
- Matrices, positions and colour indices stay the same. The boxes cover every
  mesh that a tree can use. Shadows and picks always use the setup meshes.

Over the 160 views in the forest test, the mean falls from 1.30 to 0.66
million tree triangles for the camera and from 1.31 to 0.65 million for the
reflection. These are submitted triangles, not frame times.

Use `?cull=0` to compare with the renderer's own culling, which tests whole
batches of up to 1,024 trees. `cityStats()` in the console describes the
latest draw in either mode.

| Field | Meaning |
| --- | --- |
| `cull`, `lod`, `backend` | Whether `std/cull` and `std/lod` are on, and the renderer in use |
| `render` | Render calls, draw calls and triangles over all passes |
| `trees` | Trees in the hierarchy |
| `view`, `mirror` | Results of the latest query for each pass |
| ↳ `count` | Trees submitted |
| ↳ `levels` | Trees drawn at each level of detail, finest first |
| ↳ `groups`, `objects` | Group and individual box tests |
| ↳ `ms` | CPU time of the query, including detail and matrix copies |
| ↳ `queries`, `fallbacks` | Queries so far, and those that drew every tree or could not adapt detail |

`trees`, `view` and `mirror` appear only with culling on. An unchanged camera
reuses its last query. The first draw also counts the shadow map. Three.js
updates the scene once per animation frame, so wait for two after a seek.

### Survey

The 6.144 × 4.096 km ground mosaic is centred at easting 448320,
northing 4604160 in NAD83 / UTM zone 15N. Positive X points east and
positive Z south. Local Y is elevation minus 238 m. The model includes
3,819 mapped building parts, 25,801 canopy peaks, 480 riverbank shrubs
and 374 roof equipment sites. These counts include overlapping building
sections and multiple peaks within individual trees.

This is a reconstruction across several survey dates. The footprint
heights use map tags and estimates from nearby lidar returns. The flight
uses simplified rooflines, hand-built landmarks and procedural materials.
The cars, river motion, lighting and architectural finishes are illustrative.
Some streets and distant buildings appear only in the aerial texture.

### Iowa State Capitol

The closing shot looks west past the east entrance. The [Greater Des
Moines aerial photograph](https://www.greaterdsmusa.com/stories/20-cool-things-you-didnt-know-about-dsm)
helped distinguish the enclosed east entrance from the open columns
on the west. The presentation starts near the lantern, then pulls back
to include both wings, the approach steps and the east parking area. Use `?t=51.7` to inspect
the gilding and `?t=58` to see the complete building.

The model uses three main references from the Iowa Legislature.

- The [Capitol guide](https://www.legis.iowa.gov/docs/publications/IF/793559.pdf)
  gives the heights of the central and corner domes as 275 and 152 ft.
- The [2016 Capitol Dome Study](https://www.legis.iowa.gov/docs/publications/SD/766817.pdf)
  documents the 78 ft 6 in drum, paired columns, 12 exterior ribs and
  one round dormer per bay. The windows project from the shell.
- The [2020 Four Small Dome Study](https://www.legis.iowa.gov/docs/publications/SD/1127869.pdf)
  shows the roof plan on page 22 and the corner tower and finial in
  photographs on pages 24–25. Each patinated copper dome has 16 ribs,
  eight round windows, a white lantern and a gilded cap.

Kern builds the structure in metres. The host shades metal courses,
gilded ribs and masonry. The photographs serve as visual references.
The render approximates the stonework, glazing, roof pitches, sculptural
details and the relationship between the stairs and the terrain.

#### Park trees

The Capitol area contains 229 lidar peaks, some only a few metres apart
on one crown. Kern uses the tallest peaks first and estimates stem positions
beside the walks. The large grove south of the dome uses candidate stems on
either side of the path. Applying the spacing and pavement checks leaves
174 park trees. Heights follow the survey, with some estimates for the
merged crowns. These are approximate planting locations.

Kern builds four branching forms at startup. Each has a tapered leader,
forks and 600 smaller sprays of foliage. The trunk and foliage instances
share positions, orientation and scale. The renderer combines the sun
shadow with a soft patch of shade under each crown, using the same ground
projection as the walks. The park trees retain full detail throughout the flight.

#### Grounds and parking

[grounds.svg](grounds.svg) maps the paths, planting beds, curb lines and
parking bays in local metres, with the origin under the dome, east to the
right and south down. The layout follows the aerial mosaic and Iowa's
[Capitol Complex parking map](https://das.iowa.gov/media/2333/download?inline=).
The surface replaces cars and shadows baked into the aerial image and blends
back into the survey around the perimeter. The renderer varies the grass
color, mowing bands and pavement wear in world space.

Kern places the planted borders, light poles, bollards, wheel stops and
221 vehicles once at startup. It samples the same two triangles per 8 m
cell that form the surveyed hill. The chassis follows the local slope,
and the wheels sample the surface individually. The parking rows use
2.8 m spacing to match the painted lines. Occupancy, striping, decorative
fixtures and planting are estimates. Use `?t=59` to see the east approach.

### Downtown photogrammetry

In `?classic`, the downtown pass runs from 34 to 85 seconds. At 68 seconds the camera
starts above 801 Grand and descends from 268 to 194 metres over the river
datum. The earlier continuous path is unchanged.

[photogrammetry.py](photogrammetry.py) reconstructs sparse feature points
from relief displacement in four USDA flights. The 1.56 km square matching
window is centred at UTM (447780, 4604220). The 2023 image is the common
reference. RootSIFT matches tie the three other years to that image.
The converter fits the registration and local disparity per metre of
height against the 2020 bare earth and surface returns. It rejects weak
baselines, large perpendicular errors and heights differing from lidar
by 9 m or more. The checked-in conversion retained 1,478 intersections.

The 190 fitted building sections use a robust blend of photogrammetric
and lidar heights. Another 263 use the lidar roof mode. Footprints still
come from the map. A second pass extracts 258 raised roof sections and
adds parapets. Correcting for building lean puts the 2023 aerial pixels
back on the associated decks. The host also projects photographs onto
west-facing walls and uses selected strips from an east skyline view.
At close range the five skyline strips give way to individually shaded
openings and masonry joints. On other façades a second sample of the
window mask estimates how much glass is visible behind a 17 cm reveal.

Reflections combine the aerial mosaic below the horizon, sections of
the skyline near it and the HDR sky overhead. The view direction changes
with the camera. The surroundings in those images are static, so the
reflections cannot track passing cars or mirror exact neighboring buildings.

This is an approximate visual model. Median absolute height differences
against lidar on held-out elevated matches were 4.50 m for 2019 (73),
2.67 m for 2021 (6) and 8.19 m for 2025 (171), before the height agreement
filter. The short baselines and different dates limit accuracy. 801 Grand
uses a Kern model with the stepped bays and copper folds traced from
reference views. The window spacing follows the skyline photo. Instanced
granite piers, spandrels, bronze sills and recessed panes give the walls
depth during the climb. The four elevations repeat a common bay layout.
Window counts, blinds, obscured floors and mechanical details are inferred.

### Sources and reuse

- Building, street and river geometry from [OpenFreeMap](https://openfreemap.org/),
  [© OpenMapTiles](https://openmaptiles.org/) and
  [© OpenStreetMap contributors](https://www.openstreetmap.org/copyright).
  The derived geographic database in `survey.gz`, `canopy.txt` and
  `rooftops.txt` is available under the
  [Open Database License 1.0](https://opendatacommons.org/licenses/odbl/1-0/).
  Keep attribution when sharing the page or film.
- [USGS 3DEP](https://registry.opendata.aws/usgs-lidar/) Iowa North Central
  2020 lidar supplies the terrain, surface heights and canopy peaks.
- [USDA NAIP through the Planetary Computer](https://planetarycomputer.microsoft.com/dataset/naip)
  supplies September 2025 natural colour and near-infrared imagery and
  the September 2023 higher-resolution downtown inset. The stereo stage
  also uses July 2019 and August 2021 photographs.
- [Morning Skyline, Des Moines, Iowa](https://commons.wikimedia.org/wiki/File:Morning_Skyline_-_Des_Moines,_Iowa_-_Winter_on_the_Des_Moines_River_%2824805016620%29_%28cropped%29.jpg)
  by Tony Webster, cropped by Hurstbergn, [CC BY 2.0](https://creativecommons.org/licenses/by/2.0/).
  `webster.jpg` is the 4395 × 2664 Commons file. The renderer reprojects,
  repeats and relights portions of the photograph for the tower elevations
  and reflected skyline.
  The [northeast view by Richc80](https://commons.wikimedia.org/wiki/File:Photo_801grand_north-eastside_des_moines_usa_2007-06-15.jpg)
  was a visual reference for the setbacks.
- Colour and roughness maps from ambientCG, released under CC0, use
  [Facade018A](https://ambientcg.com/view?id=Facade018A),
  [Facade019A](https://ambientcg.com/view?id=Facade019A),
  [Facade021A](https://ambientcg.com/view?id=Facade021A) and
  [Facade023A](https://ambientcg.com/view?id=Facade023A).
  Each pair comes from the corresponding 1K JPG archive.
- The lighting panorama is Poly Haven’s
  [Kloofendal 38d Partly Cloudy (Pure Sky)](https://polyhaven.com/a/kloofendal_38d_partly_cloudy_puresky)
  under CC0. The sky is a lighting reference from another location.
- Architectural references include [801 Grand](https://www.801grand.com/about)
  and the [Iowa Legislature’s Capitol guide](https://www.legis.iowa.gov/docs/publications/IF/793559.pdf).

### Optional survey conversion

[survey.py](survey.py) records the offline GIS conversion. Run it in
a scratch directory containing the following inputs if updating the map.

- OpenFreeMap vector tiles from planet snapshot `20261227_080001_pt`,
  zoom 14, X 3929–3934 and Y 6105–6109, saved as `X_Y.pbf`.
- The LAZ nodes of [IA_NorthCentral_2_2020](https://usgs-lidar-public.s3.amazonaws.com/IA_NorthCentral_2_2020/ept.json)
  through EPT depth 10 in `ept-data/`. Select nodes intersecting UTM
  bounds (445300, 4601850) to (451350, 4606500), transformed to EPSG 3857,
  with elevations between 235 and 470 metres.
- A four-band `mosaic.tif` in EPSG 26915. Merge NAIP
  `ia_m_4109328_nw_15_060_20250911` and `ia_m_4109327_ne_15_060_20250907`
  in that order using bilinear resampling at 1 m, clipped to
  (445248, 4602112) through (451392, 4606208). Export bands 1–3 to
  `iowa.jpg` at quality 90 and band 4 to `infrared.jpg` at quality 75.
- A four-band `core.tif` in EPSG 26915. Merge the 30 cm NAIP tiles
  `ia_m_4109328_nw_15_030_20230902_20240104` and
  `ia_m_4109327_ne_15_030_20230902_20240104` in that order with
  bilinear resampling at 0.375 m. Clip to (446976, 4603552) through
  (450048, 4605088) and export bands 1–3 to `core.jpg` at quality 91.

Keep the original four-band NAIP GeoTIFFs in the same directory for
the stereo pass. The following names are local aliases.

| Year | Northwest tile | Northeast tile | Files in that order |
| --- | --- | --- | --- |
| 2019 | `ia_m_4109328_nw_15_060_20190730_20191105` | `ia_m_4109327_ne_15_060_20190730_20191105` | `stereo2.tif`, `stereo3.tif` |
| 2021 | `ia_m_4109328_nw_15_060_20210822` | `ia_m_4109327_ne_15_060_20210822` | `stereo0.tif`, `stereo1.tif` |
| 2023 | First core tile above | Second core tile | `summer0.tif`, `summer1.tif` |
| 2025 | First mosaic tile above | Second mosaic tile | `aerial0.tif`, `aerial1.tif` |

The converter uses Python 3.12 with opencv-python-headless 5.1.0.95,
numpy, scipy, rasterio, pyproj,
shapely, mapbox-vector-tile, mapbox-earcut, laspy and lazrs. It writes
the geographic database into the working directory. Run
`python -B test_photogrammetry.py` from the source directory to test
height recovery, outliers and zero parallax without downloading the surveys.

The gzip payload
contains two indexed meshes, terrain followed by buildings. Each starts
with little-endian uint32 vertex and index counts, then int16 decimetre
vertices and uint32 indices. The second mesh adds distance along wall,
height above grade and a material code. For roof code −1, the first two
attributes instead give the east and south photo offsets in metres.
The text files use printable
base-80 digits with backslash replaced by x. Replace the three files
together and rerun the build and browser checks.
