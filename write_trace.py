"""Summarize timing-only stderr from the optional loadtrace build."""

import statistics
import sys
from pathlib import Path

samples = [
    tuple(map(int, row.split()[1:]))
    for row in Path(sys.argv[1]).read_text().splitlines()
    if row.startswith("write-us ")
]
if len(samples) < 10:
    raise SystemExit("expected a loadtrace build and a writer pool of size one")
print("transactions", len(samples))
for name, values in zip(("begin", "body", "commit"), zip(*samples), strict=True):
    print(
        name,
        "p95_us",
        round(statistics.quantiles(values, n=100)[94]),
        "over_20ms",
        sum(v > 20000 for v in values),
    )
