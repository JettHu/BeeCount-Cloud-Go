"""Reviewed semantic fixtures for stable official responses. Never store raw auth responses."""

import argparse
import json
from pathlib import Path
import compare
import family_diff


def capture(target):
    writes, snapshot = compare.scenario(target)
    return {"writes": writes, "snapshot": snapshot, "family": family_diff.run(target)}


def main():
    if not __debug__:
        raise SystemExit("Assertions must be enabled")
    p = argparse.ArgumentParser(description=__doc__)
    mode = p.add_mutually_exclusive_group()
    mode.add_argument(
        "--export", type=Path, help="write a new official candidate to an unused path"
    )
    mode.add_argument(
        "--offline", action="store_true", help="run Go against reviewed fixtures only"
    )
    args = p.parse_args()
    if not args.offline:
        reference = capture("P")
        if args.export:
            with args.export.open("x") as f:
                json.dump(reference, f, ensure_ascii=False, indent=2, sort_keys=True)
                f.write("\n")
            return
    baseline = json.loads(Path(__file__).with_name("official_golden.json").read_text())
    if not args.offline:
        assert baseline == reference, (
            "official behavior changed; export and review a candidate"
        )
    actual = capture("G")
    for name, want in baseline.items():
        assert actual[name] == want, name
    print("REST writes, snapshot and family passed", len(actual["family"]))


if __name__ == "__main__":
    main()
