#!/usr/bin/env python3
"""Assemble and verify unsigned PA desktop archives using the Python stdlib."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import plistlib
import shutil
import stat
import struct
import subprocess
import tarfile
import zipfile

HERE = Path(__file__).resolve().parent
BUNDLE = "PA Desktop.app"
MAC_EXE = "pa-desktop"
BUNDLE_ID = "io.github.viinawang.agent-platform.desktop"
ROOT_MODULE = "github.com/ViinaWang/agent-platform"
REPOSITORY = HERE.parents[2]
LICENSE_PREFIXES = ("LICENSE", "LICENCE", "COPYING", "NOTICE", "PATENTS")


def command(*args, cwd=None):
    return subprocess.check_output(args, encoding="utf-8", cwd=cwd)


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def file_map(root):
    found = {}
    for file in sorted(root.rglob("*")):
        if file.is_symlink():
            raise ValueError(f"unexpected archive symlink: {file.relative_to(root)}")
        if file.is_file():
            found[file.relative_to(root).as_posix()] = file
    return found


def verify_architecture(executable, platform, arch):
    # Validate the extracted loadable file's native header, not its filename.
    with executable.open("rb") as stream:
        header = stream.read(64)
        if platform == "linux":
            assert header[:6] == b"\x7fELF\x02\x01", "not little-endian ELF64"
            machine = struct.unpack_from("<H", header, 18)[0]
            expected = {"amd64": 62, "arm64": 183}[arch]
        elif platform == "windows":
            assert header[:2] == b"MZ", "not an MZ executable"
            stream.seek(struct.unpack_from("<I", header, 60)[0])
            pe = stream.read(6)
            assert pe[:4] == b"PE\x00\x00", "not a PE executable"
            machine = struct.unpack_from("<H", pe, 4)[0]
            expected = {"amd64": 0x8664, "arm64": 0xAA64}[arch]
        else:
            assert header[:4] == b"\xcf\xfa\xed\xfe", "not little-endian Mach-O 64"
            machine = struct.unpack_from("<I", header, 4)[0]
            expected = {"amd64": 0x01000007, "arm64": 0x0100000C}[arch]
    assert machine == expected, f"architecture mismatch: {machine:#x} != {expected:#x}"


def module_licenses(builds, directory):
    directory.mkdir(parents=True)
    index = []
    versions = {}
    for build_info, cwd in builds:
        for line in build_info.splitlines():
            parts = line.strip().split("\t")
            if len(parts) >= 3 and parts[0] == "dep" and parts[1] != ROOT_MODULE:
                versions[(parts[1], parts[2])] = cwd
    for i, ((module, version), cwd) in enumerate(sorted(versions.items()), start=1):
        meta = json.loads(command("go", "list", "-m", "-json", module, cwd=cwd))
        assert version == meta["Version"] and not meta.get("Replace"), module
        module_dir = Path(meta["Dir"])
        legal = [
            f for f in sorted(module_dir.iterdir())
            if f.is_file() and f.name.upper().startswith(LICENSE_PREFIXES)
        ]
        if not legal:
            raise ValueError(f"linked module lacks a recognized license file: {module}")
        dest = directory / f"{i:02d}"
        dest.mkdir()
        for f in legal:
            shutil.copyfile(f, dest / f.name)
        index.append({"directory": dest.name, "module": module, "version": version})
    std = Path(command("go", "env", "GOROOT").strip())
    (directory / "Go").mkdir()
    for name in ("LICENSE", "PATENTS"):
        if (std / name).is_file():
            shutil.copyfile(std / name, directory / "Go" / name)
    (directory / "index.json").write_text(json.dumps(index, indent=2) + "\n", encoding="utf-8")


def build(args):
    binary = args.binary.resolve(strict=True)
    cli = args.cli.resolve(strict=True)
    stage = args.stage.resolve()
    out = args.out.resolve()
    sha = os.environ["GITHUB_SHA"]
    env = json.loads(command("go", "env", "-json", "GOOS", "GOARCH", "CGO_ENABLED"))
    platform, arch = env["GOOS"], env["GOARCH"]
    base = f"pa-desktop-{platform}-{arch}"
    package = stage / base
    package.mkdir(parents=True)
    out.mkdir(parents=True, exist_ok=True)
    verify_architecture(binary, platform, arch)
    verify_architecture(cli, platform, arch)
    if platform == "darwin":
        root = package / BUNDLE / "Contents"
        (root / "MacOS").mkdir(parents=True)
        with (root / "Info.plist").open("wb") as stream:
            plistlib.dump({
                "CFBundleDevelopmentRegion": "en",
                "CFBundleDisplayName": "PA Desktop",
                "CFBundleExecutable": MAC_EXE,
                "CFBundleIdentifier": BUNDLE_ID,
                "CFBundleInfoDictionaryVersion": "6.0",
                "CFBundleName": "PA Desktop",
                "CFBundlePackageType": "APPL",
                "CFBundleShortVersionString": "0.1.0",
                "CFBundleVersion": "1",
                "LSMinimumSystemVersion": "13.0",
                "NSHighResolutionCapable": True,
            }, stream)
        installed = root / "MacOS" / MAC_EXE
    else:
        installed = package / ("pa-desktop.exe" if platform == "windows" else "pa-desktop")
    shutil.copyfile(binary, installed)
    installed.chmod(0o755)
    cli_installed = package / "bin" / ("pa.exe" if platform == "windows" else "pa")
    cli_installed.parent.mkdir()
    shutil.copyfile(cli, cli_installed)
    cli_installed.chmod(0o755)

    builds = []
    for name, source, cwd in (
        ("DEPENDENCIES.txt", binary, HERE.parent),
        ("CLI-DEPENDENCIES.txt", cli, REPOSITORY),
    ):
        build_info = command("go", "version", "-m", str(source))
        if "vcs.revision=" + sha not in build_info or "vcs.modified=false" not in build_info:
            raise ValueError(f"{name} was not stamped with the exact clean checkout {sha}:\n{build_info}")
        (package / name).write_text(
            "\n".join(build_info.splitlines()[1:]) + "\n", encoding="utf-8"
        )
        builds.append((build_info, cwd))
    module_licenses(builds, package / "LICENSES")
    shutil.copyfile(HERE / "INSTALL.md", package / "INSTALL.md")
    metadata = {
        "schema": 2,
        "platform": platform,
        "architecture": arch,
        "cgo_enabled": env["CGO_ENABLED"],
        "commit": sha,
        "go": command("go", "version").strip(),
        "source": f"https://github.com/{os.environ['GITHUB_REPOSITORY']}/tree/{sha}",
        "actions_run": f"https://github.com/{os.environ['GITHUB_REPOSITORY']}/actions/runs/{os.environ['GITHUB_RUN_ID']}",
        "executable": installed.relative_to(package).as_posix(),
        "cli_executable": cli_installed.relative_to(package).as_posix(),
        "distribution": "development artifact; not Developer-ID/Authenticode signed or notarized",
    }
    metadata_text = json.dumps(metadata, indent=2) + "\n"
    (package / "BUILD.json").write_text(metadata_text, encoding="utf-8")
    payload = file_map(package)
    (package / "PAYLOAD.sha256").write_text("".join(
        f"{digest(file)}  {name}\n" for name, file in payload.items()
    ), encoding="utf-8")

    archive = out / (base + (".tar.gz" if platform == "linux" else ".zip"))
    if platform == "linux":
        with tarfile.open(archive, "w:gz", format=tarfile.PAX_FORMAT) as tar:
            def normalize(member):
                member.uid = member.gid = 0
                member.uname = member.gname = "root"
                return member
            tar.add(package, arcname=base, filter=normalize)
    else:
        with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED) as zip_file:
            for _, file in file_map(package).items():
                zip_file.write(file, file.relative_to(stage).as_posix())

    (out / (base + ".sha256")).write_text(
        f"{digest(archive)}  {archive.name}\n", encoding="utf-8"
    )
    (out / (base + ".build.json")).write_text(metadata_text, encoding="utf-8")
    if archive.stat().st_size > 40 * 1024 * 1024:
        raise ValueError(f"archive exceeds 40 MiB budget: {archive.stat().st_size}")
    print(f"{archive.name} {archive.stat().st_size} bytes {digest(archive)}")


def verify(args):
    package = args.package.resolve(strict=True)
    env = json.loads(command("go", "env", "-json", "GOOS", "GOARCH"))
    base = f"pa-desktop-{env['GOOS']}-{env['GOARCH']}"
    archive = args.out / (base + (".tar.gz" if env["GOOS"] == "linux" else ".zip"))
    expected = (args.out / (base + ".sha256")).read_text(encoding="utf-8")
    assert expected == f"{digest(archive)}  {archive.name}\n", "archive digest mismatch"

    payload = file_map(package)
    m = payload.pop("PAYLOAD.sha256")
    expected = m.read_text(encoding="utf-8")
    actual = "".join(f"{digest(file)}  {name}\n" for name, file in payload.items())
    assert expected == actual, "missing, extra, or changed archive payload"
    meta = json.loads(payload["BUILD.json"].read_text(encoding="utf-8"))
    assert payload["BUILD.json"].read_bytes() == (args.out / (base + ".build.json")).read_bytes()
    assert meta["schema"] == 2 and meta["commit"] == os.environ["GITHUB_SHA"]
    if args.current_run:
        expected_run = f"https://github.com/{os.environ['GITHUB_REPOSITORY']}/actions/runs/{os.environ['GITHUB_RUN_ID']}"
        assert meta["actions_run"] == expected_run, "archive was not generated by this workflow run"
    assert meta["cgo_enabled"] == "0"
    assert meta["platform"] == env["GOOS"] and meta["architecture"] == env["GOARCH"]
    assert meta["cli_executable"] == ("bin/pa.exe" if env["GOOS"] == "windows" else "bin/pa")
    for field in ("executable", "cli_executable"):
        executable = payload[meta[field]]
        verify_architecture(executable, env["GOOS"], env["GOARCH"])
        if env["GOOS"] != "windows":
            assert executable.stat().st_mode & stat.S_IXUSR, "missing executable mode"
        info = command("go", "version", "-m", str(executable))
        assert "vcs.revision=" + meta["commit"] in info and "vcs.modified=false" in info
    if env["GOOS"] == "darwin":
        with payload[f"{BUNDLE}/Contents/Info.plist"].open("rb") as stream:
            plist = plistlib.load(stream)
        assert plist["CFBundleIdentifier"] == BUNDLE_ID
        assert plist["CFBundleExecutable"] == payload[meta["executable"]].name
        assert plist["LSMinimumSystemVersion"] == "13.0"
    print(f"verified {base}: architecture, checksums, clean checkout metadata, {len(payload)} files")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    sub = parser.add_subparsers(dest="action", required=True)
    p = sub.add_parser("build")
    p.add_argument("--binary", type=Path, required=True)
    p.add_argument("--cli", type=Path, required=True)
    p.add_argument("--stage", type=Path, required=True)
    p.add_argument("--out", type=Path, required=True)
    p = sub.add_parser("verify")
    p.add_argument("--package", type=Path, required=True)
    p.add_argument("--out", type=Path, required=True)
    p.add_argument("--current-run", action="store_true", help="require producer provenance from this Actions run")
    args = parser.parse_args()
    (build if args.action == "build" else verify)(args)
