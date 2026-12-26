def discount(price: int, off: int) -> int:
    if off > price:
        return 0
    return price - off


def split(price: int, people: int) -> int:
    share = price // people
    if price % people != 0:
        share += 1
    return share


def bonus(points: int, member: bool) -> int:
    if member and points > 0:
        points = points * 2
    return points


def capped(price: int) -> int:
    return min(price, 100)
