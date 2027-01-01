"""Build and smoke-test a native release archive from a clean checkout."""

import hashlib
import os
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile

root = Path(__file__).resolve().parents[1]
os.chdir(root)
os.environ.update(CGO_ENABLED="1", GOWORK="off")


def run(*cmd):
    return subprocess.check_output(cmd, text=True).strip()


def notices(dest):
    pattern = "{{if and .Module (not .Module.Main)}}{{.Module.Path}}\t{{.Module.Version}}\t{{.Module.Dir}}{{end}}"
    modules = set(run("go", "list", "-deps", "-f", pattern, ".").splitlines()) - {""}
    with dest.open("w", encoding="utf8") as f:
        print(
            "Third-party notices. No project license is granted by this file.", file=f
        )
        print(
            run("go", "version"),
            (Path(run("go", "env", "GOROOT")) / "LICENSE").read_text(),
            file=f,
        )
        for line in sorted(modules):
            name, version, path = line.split("\t")
            folder = Path(path)
            if not version or not (folder / "LICENSE").is_file():
                raise RuntimeError("Review dependency notices for " + name)
            for p in sorted(folder.iterdir()):
                if p.is_file() and p.name.upper().startswith(
                    ("LICENSE", "COPYING", "NOTICE", "COPYRIGHT")
                ):
                    print(name, version, p.name, p.read_text(), sep="\n", file=f)


def main():
    if run("git", "status", "--porcelain"):
        raise RuntimeError("Use a clean checkout")
    rev = run("git", "rev-parse", "HEAD")
    system, arch = run("go", "env", "GOOS", "GOARCH").splitlines()
    tag = os.environ.get("BC_RELEASE", "")
    if tag and not re.fullmatch(r"v[0-9]+[.][0-9]+[.][0-9]+", tag):
        raise ValueError("expected vMAJOR.MINOR.PATCH")
    platform = f"{system}-{arch}"
    if os.environ.get("BC_PLATFORM", platform) != platform:
        raise RuntimeError(f"unexpected toolchain target {platform}")
    name = f"beecount-go-{tag or rev[:12]}-{platform}"
    static = os.environ.get("BC_STATIC_LINUX") == "1"
    flags = []
    if static:
        if system != "linux":
            raise RuntimeError("static builds require Linux and musl-gcc")
        flags = ["-tags=netgo,osusergo", "-ldflags=-linkmode external -extldflags -static"]
    out = root / "dist"
    out.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        stage = Path(tmp) / name
        stage.mkdir()
        binary = stage / "beecount-go"
        run("go", "mod", "verify")
        run(
            "go",
            "build",
            "-mod=readonly",
            "-buildvcs=true",
            "-trimpath",
            *flags,
            "-o",
            binary,
            ".",
        )
        if static:
            if "INTERP" in run("readelf", "-l", binary) or "(NEEDED)" in run("readelf", "-d", binary):
                raise RuntimeError("unexpected Linux dynamic dependency")
            (stage / "MUSL-COPYRIGHT.txt").write_bytes(
                Path("/usr/share/doc/musl/copyright").read_bytes()
            )
        version = run(binary, "version")
        if rev not in version.splitlines():
            raise RuntimeError("missing source revision")
        (stage / "BUILD.txt").write_text(name + "\n" + version + "\n")
        notices(stage / "THIRD-PARTY-NOTICES.txt")
        for doc in [
            "LICENSE",
            "README.md",
            "README.en.md",
            "REFERENCE.md",
            "COVERAGE.md",
            "IOS.md",
            "AI_PARITY.md",
            "MCP_REVIEW.md",
            "MCP_TOOLS.md",
            "BENCHMARK.md",
            "CONTRIBUTING.md",
            "SECURITY.md",
            "BACKUP.md",
            "OPERATIONS.md",
            "RELEASE_REVIEW.md",
            "RELEASE.md",
            "deploy/README.md",
            "deploy/server.env.example",
            "deploy/backup.env.example",
            "deploy/tls.conf.example",
        ]:
            target = stage / doc
            target.parent.mkdir(exist_ok=True)
            target.write_bytes((root / doc).read_bytes())
        archive = out / (name + ".tar.gz")
        with tarfile.open(archive, "w:gz") as tar:
            tar.add(stage, arcname=name)
        with tarfile.open(archive) as tar:
            unpack = Path(tmp) / "unpacked"
            tar.extractall(unpack, filter="data")
        candidate = unpack / name / binary.name
        if run(candidate, "version") != version:
            raise RuntimeError("archive mismatch")
        subprocess.run(
            ["go", "test", "-count=1", "-run", "^TestReleaseSmoke$", "./deploy"],
            env=dict(os.environ, BC_TEST_BINARY=str(candidate)),
            check=True,
        )
        with archive.open("rb") as f:
            digest = hashlib.file_digest(f, "sha256").hexdigest()
        (out / (archive.name + ".sha256")).write_text(
            digest + "  " + archive.name + "\n"
        )
        print(name, digest)


if __name__ == "__main__":
    main()
