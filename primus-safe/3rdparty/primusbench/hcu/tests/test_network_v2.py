from __future__ import annotations

import unittest

from primusbench.hcu.network_worker import SIZES
from primusbench.hcu.perftest_worker import ring_phases


class NetworkV2Test(unittest.TestCase):
    def test_collective_sizes_reach_two_gib(self) -> None:
        self.assertEqual(SIZES, (8, 16, 32, 64, 128, 256, 512, 1024, 2048))

    def test_two_node_ring_has_one_edge(self) -> None:
        self.assertEqual(ring_phases(2), [[(0, 1)]])

    def test_phases_are_node_disjoint_and_cover_ring(self) -> None:
        for nodes in range(3, 10):
            phases = ring_phases(nodes)
            flattened = []
            for phase in phases:
                used = [rank for pair in phase for rank in pair]
                self.assertEqual(len(used), len(set(used)))
                flattened.extend(phase)
            expected = {tuple(sorted((rank, (rank + 1) % nodes))) for rank in range(nodes)}
            self.assertEqual(set(flattened), expected)


if __name__ == "__main__":
    unittest.main()
