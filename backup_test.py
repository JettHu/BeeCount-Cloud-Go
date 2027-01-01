"""No network or deployment credentials. Uses rclone's local alias backend."""

import fcntl
import hashlib
import json
import os
import sqlite3
import subprocess
import tempfile
import unittest
from contextlib import closing
from pathlib import Path

from bench import launch

DB = "beecount.sqlite"


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def run(*args):
    p = subprocess.run(["./trial", *args], capture_output=True, text=True)
    if p.returncode:
        raise ValueError(p.stderr.strip())


def backup(data, store, pub, instance, remote, config, keep=7):
    run(
        "backup",
        "create",
        "--data",
        data,
        "--store",
        store,
        "--recipient",
        pub,
        "--instance",
        instance,
        "--remote",
        remote,
        "--config",
        config,
        "--keep",
        str(keep),
    )
    return sorted((store / instance).glob("*.age"))[-1]


def restore(file, key, target):
    run("backup", "verify", "--cipher", file, "--identity", key)
    run("backup", "restore", "--cipher", file, "--identity", key, "--target", target)
    run("doctor", "--data", target)


class DailyBackup(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        d = Path(temp.name)
        self.data = d / "live"
        self.data.mkdir()
        self.store = d / "store"
        self.key = d / "identity"
        subprocess.run(
            ["age-keygen", "-o", self.key], check=True, stderr=subprocess.PIPE
        )
        self.pub = d / "recipient"
        self.pub.write_bytes(subprocess.check_output(["age-keygen", "-y", self.key]))
        self.remote = d / "fake"
        self.remote.mkdir()
        self.conf = d / "test.conf"
        self.conf.write_text(f"[sandbox]\ntype = alias\nremote = {self.remote}\n")
        self.args = (self.data, self.store, self.pub, "example", "sandbox", self.conf)
        self.target = d / "restore"
        self.folder = self.store / "example"
        self.dest = self.remote / "BeeCount-Go-v1/example"

    def create(self, call):
        status, data = call(
            "POST",
            "/api/v1/auth/register",
            {"email": "local@example.org", "password": "temporary-only"},
            {"Content-Type": "application/json"},
        )
        self.assertEqual(status, 200)
        return json.loads(data)["access_token"]

    def test_live_backup_and_retry(self):
        with launch("G", self.data) as (call, _):
            token = self.create(call)
            headers = {
                "Authorization": "Bearer " + token,
                "Content-Type": "application/json",
            }
            self.assertEqual(
                call(
                    "POST",
                    "/api/v1/write/ledgers",
                    {
                        "ledger_id": "example",
                        "ledger_name": "Example",
                        "currency": "CNY",
                    },
                    headers,
                )[0],
                200,
            )
            conf = self.conf.read_bytes()
            self.conf.write_bytes(b"")
            with self.assertRaisesRegex(ValueError, "rclone"):
                backup(*self.args)
            self.conf.write_bytes(conf)
            local = next(self.folder.glob("*.age"))
            original = digest(local)
            self.assertEqual(backup(*self.args), local)
            self.assertEqual(backup(*self.args), local)
            remote = self.dest / local.name
            self.assertEqual(digest(remote), original)
            self.assertEqual(len(list(self.dest.iterdir())), 1)
            self.assertEqual(local.stat().st_mode & 0o777, 0o600)
            with (self.folder / ".lock").open("a") as lock:
                fcntl.flock(lock, fcntl.LOCK_EX)
                with self.assertRaisesRegex(ValueError, "locked"):
                    backup(*self.args)
            restore(remote, self.key, self.target)
            with self.assertRaises(ValueError):
                restore(remote, self.key, self.target)
            with closing(sqlite3.connect(self.target / DB)) as db:
                self.assertEqual(
                    db.execute("select count(*) from ledgers").fetchone()[0], 1
                )
            local.write_bytes(local.read_bytes()[:-5])
            with self.assertRaisesRegex(ValueError, "checksum"):
                backup(*self.args)
            self.assertEqual(digest(remote), original)

    def test_daily_rotation(self):
        with launch("G", self.data) as (call, _):
            self.create(call)
        for day in (1, 2):
            p = backup(*self.args, keep=2)
            for folder in (self.folder, self.dest):
                for ext in ["", ".sha256"] if folder == self.folder else [""]:
                    (folder / (p.name + ext)).rename(
                        folder / (f"2000-01-0{day}.sqlite.gz.age" + ext)
                    )
        backup(*self.args, keep=2)
        self.assertEqual(len(list(self.folder.glob("*.age"))), 2)
        self.assertEqual(len(list(self.dest.glob("*.age"))), 3)
        self.assertFalse((self.folder / "2000-01-01.sqlite.gz.age").exists())

    def test_bad_attachment(self):
        with launch("G", self.data) as (call, _):
            self.create(call)
        with closing(sqlite3.connect(self.data / DB)) as db:
            db.execute(
                "insert into attachment_files(id,user_id,sha256,storage_path) select 'bad',id,'bad','sqlite:bad' from users"
            )
            db.commit()
        with self.assertRaisesRegex(ValueError, "missing attachment"):
            backup(*self.args)
        self.assertFalse(self.dest.exists())
        self.assertFalse(list(self.folder.glob("*.age")))


if __name__ == "__main__":
    os.umask(0o077)
    unittest.main()
