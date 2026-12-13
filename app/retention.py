"""Which snapshots to keep.

Version ids are "YYYYmmdd_HHMMSS" (sortable). Two rules:
  count: keep the N newest.
  gfs:   keep the newest snapshot of each of the last D days, W ISO weeks and M months that have a backup
         (grandfather-father-son); the newest snapshot is always kept.
Pure function, easy to test and to port.
"""
from datetime import datetime


def _dt(v: str):
    try:
        return datetime.strptime(v[:15], "%Y%m%d_%H%M%S")
    except ValueError:
        return None


def keep_set(versions: list[str], mode: str = "count", count: int = 5, daily: int = 7, weekly: int = 4,
             monthly: int = 6) -> set[str]:
    vs = sorted(set(versions), reverse=True)
    if not vs:
        return set()
    if mode != "gfs":
        return set(vs[:max(1, count)])
    keep = {vs[0]}
    for limit, key in ((daily, lambda d: d.strftime("%Y%m%d")),
                       (weekly, lambda d: "%d-%02d" % d.isocalendar()[:2]),
                       (monthly, lambda d: d.strftime("%Y%m"))):
        seen = []
        for v in vs:          # newest first -> the first snapshot seen in a bucket is its newest
            d = _dt(v)
            if d is None:
                continue
            b = key(d)
            if b in seen:
                continue
            if len(seen) >= limit:
                break
            seen.append(b)
            keep.add(v)
    # unparsable ids are never deleted by the GFS rule
    keep |= {v for v in vs if _dt(v) is None}
    return keep
