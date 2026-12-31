"""Exercise the triangulation without downloading the original aerial tiles."""

import unittest

import numpy as np

from photogrammetry import CELL, SIZE, X, Z, intersect, shift


class StereoTest(unittest.TestCase):
    def test_recovery(self):
        ground = np.full((1024, 1536), 12.0)
        surface = np.full((SIZE, SIZE), 12, dtype=np.float32)
        # Each row has bare ground and two alternating roof levels. Give
        # the withheld features 2 m of real relief above lidar to ensure
        # we actually use the photographic disparity for reconstruction.
        ties = []
        expected = []
        for i in range(100):
            x = -1150 + 110 * (i % 10)
            z = -550 + 100 * (i // 10)
            height = (0, 28, 56)[i % 3]
            r, c = int((z - Z) / CELL), int((x - X) / CELL)
            surface[r - 16 : r + 16, c - 16 : c + 16] += height
            if height and i % 5 == 0:
                height += 2
            dx, dz = shift(x, z, height)
            a, b = x + dx, z + dz
            ties.append((a, b, a - 1.8 + height * 0.085, b - 0.3 + height * 0.031))
            if height:
                expected.append(height + 12)
        ties.append((ties[1][0], ties[1][1], ties[1][2], ties[1][3] + 20))
        points = intersect(np.asarray(ties), surface, ground)
        np.testing.assert_allclose(points[:, 2], expected, atol=0.02)
        # Coincident flight directions do not constrain height.
        ties = np.asarray(ties)
        ties[:, 2:] = ties[:, :2]
        self.assertEqual(len(intersect(ties, surface, ground)), 0)


if __name__ == "__main__":
    unittest.main()
