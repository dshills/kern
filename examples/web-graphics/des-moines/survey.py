"""Convert a local aerial mosaic, USGS point clouds and vector tiles to scene assets.

Run in the survey cache, never at page load. See README for tile set and CRSs.
"""

import glob
import gzip
import math
import struct
from pathlib import Path

import cv2 as cv
import laspy
import mapbox_earcut as ear
import mapbox_vector_tile as m
import numpy as np
import rasterio
import rasterio.features as rf
import shapely.geometry as g
from pyproj import Transformer
from scipy import ndimage as nd
from shapely import transform

from photogrammetry import CELL, Downtown, X, Z, correspondences, dense_surface, shift

# Centred UTM 15N metres. The host looks down -Z toward north.
conv = Transformer.from_crs(3857, 26915, always_xy=True)


def osm(layer):
    for f in sorted(glob.glob("3*.pbf")):
        x, y = map(int, f[:9].split("_"))
        b = m.decode(Path(f).read_bytes(), default_options={"y_coord_down": True})

        def local(u, v, x=x, y=y):
            s = 40075016.68557849 / 16384
            a, b = conv.transform(
                (x - 8192 + np.asarray(u) / 4096) * s,
                (8192 - y - np.asarray(v) / 4096) * s,
            )
            return np.asarray(a) - 448320, 4604160 - np.asarray(b)

        for obj in b.get(layer, {}).get("features", []):
            geo = transform(g.shape(obj["geometry"]), local, interleaved=False)
            for p in getattr(geo, "geoms", [geo]):
                if p.is_empty:
                    continue
                yield p, obj["properties"]


def road_mask():
    # A canopy peak is often offset from its trunk. Exclude road corridors
    # before using a peak as a stem position. Widths are estimated half
    # widths in metres, since the tiles don't provide reliable lane counts.
    widths = {
        "motorway": 7.5,
        "primary": 7.0,
        "secondary": 6.0,
        "tertiary": 5.0,
        "minor": 3.75,
        "service": 2.25,
    }
    lanes = []
    for line, tags in osm("transportation"):
        width = widths.get(tags.get("class"))
        if width and line.geom_type == "LineString" and tags.get("brunnel") != "tunnel":
            lanes.append(line.buffer(width, quad_segs=3))
    if not lanes:
        raise ValueError("Missing street centre lines")
    # The low pass uses individually planted trees along the two sidewalks.
    # Cover the whole modeled block including corners and the approach.
    a = math.tau * 0.04285
    c, s = math.cos(a), math.sin(a)

    def block(left, right, depth):
        return g.Polygon(
            [
                (-645 + c * x + s * z, 19 - s * x + c * z)
                for x, z in [
                    (left, -depth),
                    (right, -depth),
                    (right, depth),
                    (left, depth),
                ]
            ]
        )

    lanes.append(block(-155, 355, 14))
    for x in [-107, 0, 107, 211, 317]:
        lanes.append(block(x - 9, x + 9, 19))
    return rf.rasterize(
        lanes,
        out_shape=(2048, 3072),
        transform=rasterio.Affine(2, 0, -3072, 0, 2, -2048),
    )


# Ground and water classes from the lower envelope of the point cloud.
# Interpolate cells missed by the sampled EPT levels under structures.
if not glob.glob("ept-data/*.laz") or not glob.glob("3*.pbf"):
    raise SystemExit("Run in the survey cache containing ept-data and vector tiles")
ground = np.full((1024, 1536), 999, np.float32)
roofs = np.full((2048, 3072), 0, np.float32)
for f in glob.glob("ept-data/*.laz"):
    t = laspy.read(f)
    a, b = conv.transform(np.asarray(t.x), np.asarray(t.y))
    x = ((a - 445248) / 2).astype(int)
    z = ((4606208 - b) / 2).astype(int)
    y = np.asarray(t.z)
    ok = (x >= 0) & (x < 3072) & (z >= 0) & (z < 2048) & (y > 235) & (y < 465)
    np.maximum.at(roofs, (z[ok], x[ok]), y[ok])
    ok = ok & np.isin(np.asarray(t.classification), [2, 9])
    np.minimum.at(ground, (z[ok] // 2, x[ok] // 2), y[ok])
ground = ground[
    tuple(
        nd.distance_transform_edt(
            ground == 999, return_distances=False, return_indices=True
        )
    )
]
ground = nd.gaussian_filter(nd.median_filter(ground, 3), 1.2)
ground -= 238.0
roofs -= 238.0
area = g.box(-3072, -2048, 3072, 2048)
wet = rf.rasterize(
    [
        (p, 1)
        for p, t in osm("water")
        if p.intersects(area) and t.get("class") == "river"
    ],
    ground.shape,
    transform=rasterio.Affine(4, 0, -3072, 0, 4, -2048),
)
print("water", wet.sum())
# Carve channel under mapped bridge decks, retain the floodplain slope.
ground = np.maximum(ground, 1.0)
ground[wet == 1] = -1.7
out = gzip.GzipFile("survey.gz", "wb", mtime=0)


def save(v, i):
    v = np.rint(np.asarray(v) * 10)
    assert abs(v).max() < 32768
    idx = np.asarray(i, dtype="<u4").flatten()
    print(len(v), len(idx) // 3)
    out.write(struct.pack("<II", len(v), len(idx)))
    out.write(v.astype("<i2").tobytes())
    out.write(idx.tobytes())


z, x = np.indices((512, 768))
a = (z * 768 + x)[:-1, :-1].flatten()
save(
    np.stack([x * 8 - 3070, ground[::2, ::2], z * 8 - 2046], axis=-1).reshape(-1, 3),
    np.stack([a, a + 768, a + 1, a + 1, a + 768, a + 769], axis=-1),
)
downtown = Downtown(dense_surface(conv), correspondences(), ground)
decks = []
walls = []
idx = []
seen = set()
foot = []
units = []
for p, t in osm("building"):
    if not area.contains(p) or p.area < 32:
        continue
    x, z = p.centroid.coords[0]
    if abs(z) > 1550 and p.area < 160:
        continue
    h = t["render_height"]
    key = round(x, 1), round(z, 1), round(p.area), h
    if key in seen:
        continue
    seen.add(key)
    if (
        abs(x - 1354) < 40
        and abs(z + 406) < 60
        or abs(x + 716) < 22
        and abs(z + 5) < 25
        and h > 30
    ):
        continue
    if h > 200 or (x > 1700 and h > 65):
        continue
    p = p.simplify(0.65 if abs(x) < 1700 else 1.2)
    if not p.is_valid:
        p = p.buffer(0)
    if p.geom_type != "Polygon" or p.is_empty:
        continue
    # Stagger coincident walls of overlapping, stepped building parts.
    p = g.polygon.orient(
        p.buffer(-min(h, 120) * 0.004, join_style="mitre")
        if p.minimum_clearance > 1.4
        else p
    )
    if p.geom_type != "Polygon" or p.is_empty:
        continue
    foot.append(p)
    r, c = 512 + int(z // 4), 768 + int(x // 4)
    bottom = max(1, ground[r, c])
    if h <= 8:
        y = roofs[r * 2 - 2 : r * 2 + 3, c * 2 - 2 : c * 2 + 3]
        if y.size and y.max() > bottom + 3:
            h = np.clip(np.percentile(y, 75) - bottom, 3, 52)
    top = bottom + h

    style = int(abs(x * 391 + z * 73)) % 6 + 1
    if p.area > 2300 and (style == 3 or style == 2):
        style = 6
    if abs(x + 88) < 60 and abs(z + 575) < 70 and p.area < 10000 and top > 39:
        top = 38
    if h > 45:
        style = 7
    if abs(x + 508) < 22 and abs(z - 20) < 25:
        style = 8
    if abs(x + 462) < 10 and abs(z - 170) < 24:
        style = 9
    if abs(x + 436) < 15 and abs(z - 106) < 20:
        style = 3
    if abs(x + 841) < 5 and abs(z + 49) < 5:
        top = bottom + 72
        style = 8
    if abs(x + 88) < 60 and abs(z + 575) < 70:
        style = 10
        top = min(top, 41 if p.area < 10000 else 38)
    if abs(x + 98) < 17 and abs(z - 126) < 20:
        style = 11
    if abs(x + 553) < 25 and abs(z - 68) < 15:
        style = 12
    central = (
        -1220 < x < -55
        and -660 < z < 555
        and not (abs(x + 715) < 38 and abs(z + 5) < 38)
    )
    if central:
        top = downtown.height(p, top, bottom)
        if abs(x + 508) < 23 and abs(z - 20) < 25:
            style = 14
        elif abs(x + 440) < 22 and abs(z - 231) < 33:
            style = 15
        elif abs(x + 461) < 22 and abs(z - 163) < 26:
            style = 16
        elif abs(x + 553) < 25 and abs(z - 68) < 16:
            style = 17
        elif abs(x + 98) < 20 and abs(z - 126) < 27:
            style = 18
        elif abs(x + 507) < 26 and abs(z - 235) < 36:
            style = 15
        elif abs(x + 810) < 30 and abs(z + 60) < 36:
            style = 17
        else:
            style += 20
    if (
        not central
        and p.area > 410
        and abs(x) < 1650
        and abs(z) < 1100
        and p.contains(p.centroid)
        and p.centroid.distance(p.boundary) > 5
    ):
        units.append((x, z, top, p.area))
    decks.append((p, top, bottom, style, central))
print("height fits", downtown.fitted, "stereo", downtown.lidar, "lidar")
# Rectify the roof planes and recover penthouses, plant, skywalks and
# setbacks standing above them. Test the topmost overlapping deck only.
raster = rasterio.Affine(CELL, 0, X, 0, CELL, Z)
elev = rf.rasterize(
    [
        (p, top)
        for p, top, _, _, central in sorted(decks, key=lambda d: d[1])
        if central
    ],
    downtown.surface.shape,
    transform=raster,
    dtype="float32",
)
step = downtown.surface - elev
raised = (step > 2.1) & (step < 44) & (elev > 0)
raised = cv.morphologyEx(
    raised.astype("uint8"), cv.MORPH_OPEN, np.ones((3, 3), np.uint8)
)
extras = 0
for coords, _ in rf.shapes(raised, mask=raised > 0, transform=raster):
    p = g.shape(coords).simplify(0.94)
    if p.area < 13 or p.area > 2700 or p.geom_type != "Polygon" or not p.is_valid:
        continue
    x, z = p.representative_point().coords[0]
    if abs(x + 715) < 33 and abs(z + 5) < 33:
        continue
    r, c = int((z - Z) / CELL), int((x - X) / CELL)
    low = elev[r, c]
    upper = float(np.median(downtown.surface[r - 1 : r + 2, c - 1 : c + 2]))
    if upper < low + 2.1:
        continue
    if (
        p.area > 69
        and p.contains(p.centroid)
        and p.centroid.distance(p.boundary) > 3.6
        and upper - low < 16
    ):
        units.append((p.centroid.x, p.centroid.y, upper, min(870, p.area)))
    # Sides of roof furniture are utilitarian metal.
    decks.append((g.polygon.orient(p), upper, low, 13 if upper - low < 9 else 7, True))
    extras += 1
print("additional rooftop sections", extras)
for p, top, bottom, style, central in decks:
    h = top - bottom
    relief = (
        top - ground[int((p.centroid.y + 2048) // 4), int((p.centroid.x + 3072) // 4)]
    )
    rings = [np.array(r.coords[:-1]) for r in [p.exterior, *p.interiors]]
    corners = np.concatenate(rings)
    n = len(walls)
    # Earcut produces counterclockwise triangles in x,z. Reverse for y up.
    idx.extend(
        (
            ear.triangulate_float64(
                corners, np.cumsum([len(ring) for ring in rings], dtype=np.uint32)
            )[::-1]
            + n
        ).tolist()
    )
    walls.extend(
        (a, top, b, *shift(a, b, relief), -1) if central else (a, top, b, 0, 0, 0)
        for a, b in corners
    )
    for ring in rings:
        for (u, v), (a, b) in zip(ring, np.roll(ring, -1, axis=0)):
            length = math.hypot(a - u, b - v)
            if length < 0.1:
                continue
            n = len(walls)
            low = bottom - 6
            walls.extend(
                [
                    (u, low, v, 0, -6, style),
                    (a, low, b, length, -6, style),
                    (a, top, b, length, h, style),
                    (u, top, v, 0, h, style),
                ]
            )
            idx.extend([n, n + 2, n + 1, n, n + 3, n + 2])
            if central and p.area > 130 and length > 1.0:
                # Recess the roof inside a narrow metal-capped parapet.
                dx, dz = -(b - v) / length * 0.35, (a - u) / length * 0.35
                a0, b0 = (u, v), (a, b)
                a1, b1 = (u + dx, v + dz), (a + dx, b + dz)
                for start, end, lo, hi in [
                    (a0, b0, top - 0.18, top + 0.66),
                    (b1, a1, top - 0.08, top + 0.66),
                ]:
                    n = len(walls)
                    for pt, level in [(start, lo), (end, lo), (end, hi), (start, hi)]:
                        walls.append((pt[0], level, pt[1], 0, 0, 13))
                    idx.extend([n, n + 2, n + 1, n, n + 3, n + 2])
                n = len(walls)
                walls.extend(
                    (pt[0], top + 0.66, pt[1], 0, 0, 13) for pt in (a0, b0, b1, a1)
                )
                idx.extend([n, n + 2, n + 1, n, n + 3, n + 2])
print("parts", len(foot))
save(walls, idx)
out.close()
# Crown peaks must coincide with live vegetation in the later survey.
build = rf.rasterize(
    [(p, 1) for p in foot],
    roofs.shape,
    transform=rasterio.Affine(2, 0, -3072, 0, 2, -2048),
)
with rasterio.open("mosaic.tif") as src:
    r, ir = src.read([1, 4], out_shape=(2, 2048, 3072)).astype("float32")
veg = (ir > r * 1.19) & (ir > 45) & (build == 0)
chm = roofs - ground.repeat(2, 0).repeat(2, 1)
# Small street trees can disappear in a two-metre sample. Include partial
# canopy returns corroborated by the finer, leaf-on downtown quadrangle.
core = np.s_[560:1328, 864:2400]
with rasterio.open("core.tif") as src:
    red, nir = src.read(
        [1, 4], out_shape=(2, 768, 1536), resampling=rasterio.enums.Resampling.average
    ).astype("float32")
veg[core] |= (nir > red * 1.18) & (build[core] == 0)
chm = np.where(veg & (chm > 2.2) & (chm < 32), chm, 0)
peaks = nd.gaussian_filter(chm, 0.65)
local_max = (nd.maximum_filter(peaks, 4) == peaks) & (peaks > 1.65)
local_max[core] = (nd.maximum_filter(peaks[core], 3) == peaks[core]) & (peaks[core] > 1)
z, x = np.where(local_max & (road_mask() == 0))
data = []


def digit(k):
    return chr(40 + int(k) % 80).replace("\\", "x")


for i, j in zip(z, x):
    h = chm[i, j]
    b = ground[i // 2, j // 2]
    if h > 26 and abs(j - 1536) < 840:
        continue
    if (
        b < 0
        or h < (2.5 if 560 <= i < 1328 and 864 <= j < 2400 else 3.5)
        or abs(i - 1024) > 840
        or abs(j - 1536) > 1250
    ):
        continue
    data.append("".join(map(digit, [j // 80, j, i // 80, i, round(b), round(h * 2)])))
print("trees", len(data))
Path("canopy.txt").write_text("".join(data))


def coord(k):
    return digit(k // 80) + digit(k)


Path("rooftops.txt").write_text(
    "".join(
        coord(round(x + 2000))
        + coord(round(z + 2000))
        + coord(round(10 * y))
        + digit(min(79, int(s**0.5)))
        for x, z, y, s in units
    )
)
print("roof pads", len(units))
