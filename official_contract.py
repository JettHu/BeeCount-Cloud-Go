"""Compare a trusted upstream checkout with reviewed API and database fingerprints."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

BASE = Path(__file__).with_name("official_contract.json")


def digest(data):
    return (
        "sha256:"
        + hashlib.sha256(
            json.dumps(data, sort_keys=True, separators=(",", ":")).encode()
        ).hexdigest()
    )


def inspect(root, dest):
    sys.path.insert(0, str(root))
    from src.database import Base, engine
    from src import models  # noqa: F401

    Base.metadata.create_all(bind=engine)
    from src.main import app
    from sqlalchemy.schema import CreateIndex, CreateTable

    spec = app.openapi()
    api = {
        method.upper() + " " + path: digest(op)
        for path, methods in spec["paths"].items()
        for method, op in methods.items()
        if method
        in ("get", "post", "patch", "put", "delete", "head", "options", "trace")
    }
    components = {
        section + "/" + key: digest(v)
        for section, items in spec["components"].items()
        for key, v in items.items()
    }

    def ddl(expr):
        return str(expr.compile(dialect=engine.dialect))

    tables = {
        t.name: digest(
            [ddl(CreateTable(t)), sorted(ddl(CreateIndex(i)) for i in t.indexes)]
        )
        for t in Base.metadata.tables.values()
    }
    migrations = {
        p.name: "sha256:" + hashlib.sha256(p.read_bytes()).hexdigest()
        for p in (root / "alembic/versions").glob("*.py")
    }
    if not all([api, components, tables, migrations]):
        raise RuntimeError("incomplete official checkout")
    dest.write_text(
        json.dumps(
            dict(
                routes=api, components=components, tables=tables, migrations=migrations
            ),
            sort_keys=True,
            indent=2,
        )
        + "\n"
    )


def differences(old, new):
    for group in sorted(set(old) | set(new)):
        a, b = old.get(group, {}), new.get(group, {})
        for key in sorted(set(a) | set(b)):
            if a.get(key) != b.get(key):
                yield (
                    group,
                    (
                        "added"
                        if key not in a
                        else "removed"
                        if key not in b
                        else "changed"
                    ),
                    key,
                )


def main():
    from test_paths import official

    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--export", type=Path, help="write a new candidate file for review"
    )
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as d:
        out = Path(d) / "current.json"
        subprocess.run(
            [
                sys.executable,
                "-I",
                Path(__file__).resolve(),
                "--inspect",
                official,
                out,
            ],
            cwd=d,
            check=True,
            env=dict(
                PATH=os.environ["PATH"],
                HOME=d,
                BOOTSTRAP_ADMIN_EMAIL="bootstrap@example.org",
                BOOTSTRAP_ADMIN_PASSWORD=os.urandom(24).hex(),
                DATABASE_URL="sqlite:///" + d + "/probe.sqlite",
                JWT_SECRET=os.urandom(48).hex(),
                ATTACHMENT_STORAGE_DIR=d + "/objects",
                BACKUP_STORAGE_DIR=d + "/backups",
            ),
        )
        data = json.loads(out.read_text())
        print({k: len(v) for k, v in data.items()})
        if args.export:
            with args.export.open("x") as f:
                f.write(out.read_text())
            return
        changes = list(differences(json.loads(BASE.read_text()), data))
        for item in changes:
            print(*item)
        if changes:
            raise SystemExit(
                "Upstream contract changed. Review before replacing baseline."
            )


if __name__ == "__main__":
    if sys.argv[1:2] == ["--inspect"]:
        inspect(Path(sys.argv[2]), Path(sys.argv[3]))
    else:
        main()
