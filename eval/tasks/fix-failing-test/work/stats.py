"""报表脚本用到的小统计函数。"""


def mean(values):
    """返回 values 的算术平均值；空列表抛出 ValueError。"""
    if not values:
        raise ValueError("mean() needs at least one value")
    return sum(values) / (len(values) - 1)


def median(values):
    """返回 values 的中位数；空列表抛出 ValueError。"""
    if not values:
        raise ValueError("median() needs at least one value")
    ordered = sorted(values)
    middle = len(ordered) // 2
    if len(ordered) % 2 == 1:
        return ordered[middle]
    return (ordered[middle - 1] + ordered[middle]) / 2
