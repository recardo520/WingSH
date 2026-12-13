#!/usr/bin/env python3
"""Package the signed macOS app with icons and a Finder drag-to-install window."""

import argparse
from contextlib import contextmanager
import hashlib
import os
from pathlib import Path
import plistlib
import shutil
import subprocess
import sys
import tempfile


def packaging_python():
    # Keep Finder metadata libraries out of the developer's global Python.
    requirements = Path(__file__).with_name("requirements-macos.txt")
    identity = requirements.read_bytes() + str(Path(sys.executable).resolve()).encode() + sys.version.encode()
    cache = requirements.resolve().parents[2] / ".cache/macos-packaging"
    environment = cache / hashlib.sha256(identity).hexdigest()[:16]
    python = environment / "bin/python3"
    if Path(sys.prefix).resolve() == environment:
        return
    if not environment.exists():
        cache.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(prefix=".install-", dir=cache) as temp:
            stage = Path(temp) / "venv"
            run(sys.executable, "-m", "venv", str(stage))
            run(str(stage / "bin/python3"), "-m", "pip", "install", "--disable-pip-version-check",
                "--require-hashes", "--only-binary=:all:", "-r", str(requirements))
            os.rename(stage, environment)
    os.execv(str(python), [str(python), str(Path(__file__).resolve()), *sys.argv[1:]])


def run(*args):
    subprocess.run(args, check=True)


def custom_icon(path):
    info = bytes.fromhex(subprocess.check_output(
        ["xattr", "-px", "com.apple.FinderInfo", str(path)], text=True))
    return bool(int.from_bytes(info[8:10], "big") & 0x0400)


@contextmanager
def mounted(image, mountpoint, readonly=False):
    args = ["hdiutil", "attach", "-nobrowse", "-mountpoint", str(mountpoint), "-plist"]
    if readonly:
        args.append("-readonly")
    result = plistlib.loads(subprocess.check_output([*args, str(image)]))
    device = next(e["dev-entry"] for e in result["system-entities"] if "dev-entry" in e)
    try:
        yield next(Path(e["mount-point"]) for e in result["system-entities"] if "mount-point" in e)
    finally:
        run("hdiutil", "detach", device)


def installer_layout(volume, app_name):
    from ds_store import DSStore
    from mac_alias import Alias

    # Finder aliases carry the mounted volume's identity and file ID.
    background = Alias.for_file(str(volume / ".background.tiff")).to_bytes()
    with DSStore.open(str(volume / ".DS_Store"), "w+") as store:
        store["."]["vSrn"] = ("long", 1)
        store["."]["icvl"] = ("type", b"icnv")
        store["."]["bwsp"] = {
            "WindowBounds": "{{160, 160}, {640, 400}}",
            "ShowStatusBar": False, "ShowPathbar": False, "ShowToolbar": False,
            "ShowTabView": False, "ShowSidebar": False, "ContainerShowSidebar": False,
            "PreviewPaneVisibility": False,
        }
        store["."]["icvp"] = {
            "viewOptionsVersion": 1, "backgroundType": 2, "backgroundImageAlias": background,
            "backgroundColorRed": 0.98, "backgroundColorGreen": 0.98, "backgroundColorBlue": 0.98,
            "gridOffsetX": 0.0, "gridOffsetY": 0.0, "gridSpacing": 100.0,
            "arrangeBy": "none", "showIconPreview": True, "showItemInfo": False,
            "labelOnBottom": True, "textSize": 13.0, "iconSize": 96.0,
            "scrollPositionX": 0.0, "scrollPositionY": 0.0,
        }
        store[app_name]["Iloc"] = (180, 220)
        store["Applications"]["Iloc"] = (460, 220)
        # Keep support files outside the initial view even with hidden files shown.
        for index, name in enumerate((".background.tiff", ".VolumeIcon.icns", ".DS_Store", ".fseventsd", ".Trashes")):
            store[name]["Iloc"] = (900 + index * 150, 900)


def verify_layout(volume, app_name, background_bytes):
    from ds_store import DSStore
    from mac_alias import Alias

    if (volume / ".background.tiff").read_bytes() != background_bytes:
        raise ValueError("The installation background differs from the generated image")
    with DSStore.open(str(volume / ".DS_Store"), "r") as store:
        if store[app_name]["Iloc"] != (180, 220) or store["Applications"]["Iloc"] != (460, 220):
            raise ValueError("The drag-to-install icon positions are missing")
        if store["."]["icvl"] != (b"type", b"icnv"):
            raise ValueError("The installation window must open in icon view")
        window = store["."]["bwsp"]
        if window["WindowBounds"] != "{{160, 160}, {640, 400}}" or window["ShowToolbar"] or window["ShowSidebar"]:
            raise ValueError("The installation window layout is invalid")
        options = store["."]["icvp"]
        alias = Alias.from_bytes(options["backgroundImageAlias"])
        if (options["backgroundType"] != 2 or alias.target.filename != ".background.tiff"
                or alias.target.cnid != (volume / ".background.tiff").stat().st_ino
                or alias.volume.name != "WingSH"):
            raise ValueError("The installation background alias is invalid")


def package(app, output_dir, arch):
    app = app.resolve(strict=True)
    output_dir.mkdir(parents=True, exist_ok=True)
    with (app / "Contents/Info.plist").open("rb") as file:
        info = plistlib.load(file)
    version = info["CFBundleShortVersionString"]
    if info["CFBundleVersion"] != version:
        raise ValueError("The bundle version differs from the application version")
    icon = app / "Contents/Resources" / (info["CFBundleIconFile"].removesuffix(".icns") + ".icns")
    icon_bytes = icon.read_bytes()
    if not icon_bytes.startswith(b"icns"):
        raise ValueError("The application icon must be an ICNS file")
    run("codesign", "--verify", "--deep", "--strict", str(app))
    for name in ("wingsh", "wingsh-desktop", "wingsh-privacy-worker"):
        actual = subprocess.check_output(["lipo", "-archs", str(app / "Contents/MacOS" / name)], text=True).split()
        if actual != [{"arm64": "arm64", "amd64": "x86_64"}[arch]]:
            raise ValueError(f"{name}: expected {arch}, found {actual}")

    label = "x64" if arch == "amd64" else arch
    output = output_dir / f"WingSH-{version}-macos-{label}.dmg"
    with tempfile.TemporaryDirectory(prefix=".wingsh-macos-", dir=output_dir) as temp:
        work = Path(temp).resolve()
        stage = work / "stage"
        stage.mkdir()
        run("ditto", str(app), str(stage / app.name))
        shutil.copyfile(icon, stage / ".VolumeIcon.icns")
        (stage / "Applications").symlink_to("/Applications")
        run("swift", str(Path(__file__).with_name("macos-background.swift")), str(stage / ".background.tiff"))
        background_bytes = (stage / ".background.tiff").read_bytes()
        writable = work / "writable.dmg"
        image = work / output.name
        run("hdiutil", "create", "-volname", "WingSH", "-fs", "HFS+", "-srcfolder", str(stage), "-format", "UDRW", str(writable))
        with mounted(writable, work / "mount") as volume:
            # The mounted volume owns the Finder flag; setting it on the source
            # folder alone does not reliably carry it into the disk image.
            run("SetFile", "-a", "C", str(volume))
            installer_layout(volume, app.name)
        run("hdiutil", "convert", str(writable), "-format", "UDZO", "-o", str(image))

        # Finder's icon for the DMG file is separate from the mounted volume's.
        run("swift", "-e", """
import AppKit
guard let icon = NSImage(contentsOfFile: CommandLine.arguments[1]),
      NSWorkspace.shared.setIcon(icon, forFile: CommandLine.arguments[2], options: [])
else { fatalError("Failed to set the DMG file icon") }
""", str(icon), str(image))
        if not custom_icon(image) or not subprocess.check_output(["xattr", "-p", "com.apple.ResourceFork", str(image)]):
            raise ValueError("DMG file icon metadata is missing")
        run("hdiutil", "verify", str(image))
        with mounted(image, work / "mount", readonly=True) as volume:
            if not custom_icon(volume) or (volume / ".VolumeIcon.icns").read_bytes() != icon_bytes:
                raise ValueError("The packaged volume icon is missing or differs from the app icon")
            if os.readlink(volume / "Applications") != "/Applications":
                raise ValueError("The Applications link is invalid")
            verify_layout(volume, app.name, background_bytes)
            run("codesign", "--verify", "--deep", "--strict", str(volume / app.name))
            for name in ("MacOS/wingsh", "MacOS/wingsh-desktop", "MacOS/wingsh-privacy-worker",
                         "Info.plist", "Resources/THIRD_PARTY_NOTICES.txt"):
                expected = hashlib.sha256((app / "Contents" / name).read_bytes()).digest()
                actual = hashlib.sha256((volume / app.name / "Contents" / name).read_bytes()).digest()
                if actual != expected:
                    raise ValueError(f"DMG contents differ from the verified app: {name}")
        os.replace(image, output)
    print(output)


if __name__ == "__main__":
    packaging_python()
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--app", required=True, type=Path)
    parser.add_argument("--output-dir", required=True, type=Path)
    parser.add_argument("--arch", required=True, choices=("arm64", "amd64"))
    args = parser.parse_args()
    package(args.app, args.output_dir, args.arch)
