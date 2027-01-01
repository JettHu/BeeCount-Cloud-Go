"""Paths for optional comparisons. Go unit tests do not require either checkout."""

import os
from pathlib import Path

root = Path(__file__).resolve().parent
official = Path(
    os.environ.get("BC_OFFICIAL_ROOT", root.parent / "BeeCount-Cloud")
).resolve()
