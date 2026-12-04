"""stats 模块的单元测试（判定用权威副本）。"""

import unittest

from stats import mean, median


class StatsTest(unittest.TestCase):
    """覆盖平均值和中位数的正常与异常输入。"""

    def test_mean(self):
        """平均值应为元素之和除以元素个数。"""
        self.assertEqual(mean([1, 2, 3]), 2)
        self.assertEqual(mean([4]), 4)

    def test_mean_empty(self):
        """空列表求平均值应抛出 ValueError。"""
        with self.assertRaises(ValueError):
            mean([])

    def test_median_odd(self):
        """奇数个元素取中间那个。"""
        self.assertEqual(median([3, 1, 2]), 2)

    def test_median_even(self):
        """偶数个元素取中间两个的平均值。"""
        self.assertEqual(median([4, 1, 3, 2]), 2.5)

    def test_median_empty(self):
        """空列表求中位数应抛出 ValueError。"""
        with self.assertRaises(ValueError):
            median([])


if __name__ == "__main__":
    unittest.main()
