"""Offline, lidar-controlled stereo for the Des Moines aerial survey.

The NAIP rasters are terrain orthos. Above-grade features still have
parallax. Fit residual relief displacement in local metres, then intersect
the rays at matching features. Do not use this model for true orthos.
"""

import glob

import cv2 as cv
import laspy
import numpy as np
from rasterio.enums import Resampling
from rasterio.merge import merge
from scipy import ndimage as nd
from scipy.optimize import least_squares

# Origin of the 1560 m stereo window in the scene's east/south frame.
X, Z = -1320, -840
SIZE = 2600
CELL = 0.6


def dense_surface(conv):
    out = np.zeros((SIZE, SIZE), np.float32)
    for f in sorted(glob.glob("ept-data/*.laz")):
        with laspy.open(f) as src:
            x1, y1, x2, y2 = conv.transform_bounds(
                *src.header.mins[:2], *src.header.maxs[:2]
            )
            if x2 < 447000 or x1 > 448560 or y2 < 4603440 or y1 > 4605000:
                continue
            t = src.read()
        x, y = conv.transform(np.asarray(t.x), np.asarray(t.y))
        c = ((x - 447000) / CELL).astype(int)
        r = ((4605000 - y) / CELL).astype(int)
        h = np.asarray(t.z) - 238
        ok = (
            (c >= 0)
            & (c < SIZE)
            & (r >= 0)
            & (r < SIZE)
            & (h > 0)
            & (h < 230)
            & ~np.isin(np.asarray(t.classification), [7, 18])
        )
        np.maximum.at(out, (r[ok], c[ok]), h[ok])
    out = out[
        tuple(
            nd.distance_transform_edt(
                out == 0, return_indices=True, return_distances=False
            )
        )
    ]
    return cv.medianBlur(out, 5)


def features(files):
    data, _ = merge(
        files,
        bounds=(447000, 4603440, 448560, 4605000),
        res=0.3,
        indexes=[1, 2, 3],
        resampling=Resampling.bilinear,
    )
    img = cv.cvtColor(np.moveaxis(data, 0, 2), cv.COLOR_RGB2GRAY)
    img = cv.resize(img, (SIZE, SIZE), interpolation=cv.INTER_AREA)
    kp, d = cv.SIFT_create(contrastThreshold=0.018).detectAndCompute(img, None)
    # RootSIFT gives less weight to strong edges in deep shadow.
    return np.array([k.pt for k in kp]) * CELL + CELL / 2 + [X, Z], np.sqrt(
        d / d.sum(axis=1, keepdims=True)
    )


def correspondences():
    cv.setRNGSeed(345)
    cv.setNumThreads(4)
    p, d = features(["summer1.tif", "summer0.tif"])
    for year, files in [
        (2019, ["stereo3.tif", "stereo2.tif"]),
        (2021, ["stereo1.tif", "stereo0.tif"]),
        (2025, ["aerial1.tif", "aerial0.tif"]),
    ]:
        q, e = features(files)
        m = cv.FlannBasedMatcher({"algorithm": 1, "trees": 5}, {"checks": 70}).knnMatch(
            d, e, k=2
        )
        ij = np.array(
            [(a.queryIdx, a.trainIdx) for a, b in m if a.distance < 0.79 * b.distance]
        )
        a = p[ij[:, 0]]
        b = q[ij[:, 1]]
        ok = np.linalg.norm(a - b, axis=1) < 42
        yield year, np.c_[a[ok], b[ok]]


def shift(x, z, h):
    # First-order 2023 strip adjustment measured from lidar roof edges.
    # DSM heights are relative to local bare earth here.
    return 1.6 + (0.38 + 0.00019 * x) * h, 0.4 + (-0.05 + 0.0001 * z) * h


def intersect(matches, surface, ground):
    x, z, u, v = matches.T
    delta = np.stack((u - x, v - z), axis=1)
    grade = ground[((z + 2048) // 4).astype(int), ((x + 3072) // 4).astype(int)]
    # Back-project into the control surface. The highest intersection
    # wins at occlusions. This is also the reference for independent checks.
    high = np.zeros_like(x)
    for j in range(0, 201, 2):
        dx, dz = shift(x, z, j)
        c = np.clip(((x - X - dx) / CELL).astype(int), 0, SIZE - 1)
        r = np.clip(((z - Z - dz) / CELL).astype(int), 0, SIZE - 1)
        high = np.where(surface[r, c] >= grade + j - 1, j, high)
    # Disparity = registration offset + locally affine baseline * height.
    # Reserve every fifth correspondence for checking the calibration.
    A = np.stack([np.ones_like(x), x / 1000, z / 1000], axis=1)
    design = np.c_[A, A * high[:, None]]
    train = ((high < 3) | (high > 14)) & (np.arange(len(x)) % 5 != 0)
    params = np.stack(
        [
            least_squares(
                lambda s, d=d: design[train] @ s - d[train],
                np.zeros(6),
                loss="cauchy",
                f_scale=0.65,
            ).x
            for d in delta.T
        ],
        axis=1,
    )
    base = A @ params[3:]
    residual = delta - A @ params[:3]
    # Least-squares intersection in the two disparity coordinates.
    mag = np.linalg.norm(base, axis=1)
    h = (residual * base).sum(axis=1) / np.maximum(mag**2, 1e-8)
    err = np.linalg.norm(residual - base * h[:, None], axis=1)
    good = (mag > 0.031) & (err < 0.85) & (h > 5) & (h < 210)
    check = good & (~train) & (high > 14)
    if check.any():
        print(
            "held out",
            check.sum(),
            "median height difference (m)",
            round(np.median(abs(h[check] - high[check])), 2),
        )
    valid = good & (high > 5) & (abs(h - high) < 9)
    dx, dz = shift(x, z, h)
    return np.stack([x - dx, z - dz, h + grade, mag], axis=1)[valid]


class Downtown:
    def __init__(self, surface, links, ground):
        self.surface = surface
        clouds = []
        for year, matches in links:
            print(year, "ties", len(matches))
            points = intersect(matches, surface, ground)
            print("accepted", len(points))
            clouds.append(points)
        self.xyz = np.concatenate(clouds)
        self.fitted = 0
        self.lidar = 0
        if len(self.xyz) < 200:
            raise ValueError("Insufficient stereo coverage")

    def height(self, p, top, bottom):
        from shapely import contains_xy

        x, z, u, v = p.bounds
        r, c = max(0, int((z - Z) / CELL)), max(0, int((x - X) / CELL))
        window = self.surface[r : int((v - Z) / CELL) + 1, c : int((u - X) / CELL) + 1]
        a, b = np.indices(window.shape)
        inside = contains_xy(p, X + CELL * (b + c + 0.5), Z + CELL * (a + r + 0.5))
        values = window[inside]
        values = values[values > bottom + 3]
        if len(values) < max(20, 0.45 * inside.sum()):
            return top
        # Multiple overlapping map parts often have the same footprint.
        # Prefer a mode near the mapped deck, not an adjacent tower.
        hist = np.bincount(np.rint(values).astype(int), minlength=240)
        density = nd.gaussian_filter1d(hist.astype(float), 1.15)
        level = (density / (1 + ((np.arange(len(hist)) - top) / 16) ** 2)).argmax()
        support = values[abs(values - level) < 2.2]
        if len(support) < max(15, len(values) * 0.16):
            return top
        level = np.median(support)
        if (
            abs(top - level) > 23
            and top > bottom + 20
            and len(support) < 0.6 * len(values)
        ):
            return top
        a, b, h, strength = self.xyz.T
        ok = (a > x) & (a < u) & (b > z) & (b < v) & (abs(h - level) < 6)
        ids = np.flatnonzero(ok)
        ids = ids[contains_xy(p, a[ids], b[ids])]
        if len(ids):
            # Fuse a robust photo estimate with the denser control surface.
            self.fitted += 1
            mid = np.median(h[ids])
            weight = min(0.65, strength[ids].sum() * 1.8)
            return level + weight * (mid - level)
        self.lidar += 1
        return level
