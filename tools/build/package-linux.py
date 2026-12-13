#!/usr/bin/env python3
"""Package native Linux release binaries as DEB, RPM and AppImage."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import struct
import subprocess
import tempfile


BINARIES = ("wingsh-desktop", "wingsh", "wingsh-privacy-worker")
RUNTIMES = {
    "amd64": "617aa77314d57c8b8e4fae9c3f0b35af7b30d5529cb69e98f64f92510ed98a46",
    "arm64": "9a72a744d221576c9347ec074243acc5c3c7568896b12714e0e82e9f0bf47900",
}
DESKTOP = """[Desktop Entry]
Type=Application
Name=WingSH
Comment=AI remote operations with local privacy protection
Exec=wingsh-desktop
Icon=io.wingsh.desktop
Terminal=false
Categories=Development;
StartupWMClass=wingsh-desktop
"""


def run(*args, **kwargs):
    return subprocess.run([str(arg) for arg in args], check=True, **kwargs)


def write_json(path, data):
    path.write_text(json.dumps(data, indent=2) + "\n")


def verify_binary(path, arch):
    with path.open("rb") as source:
        header = source.read(20)
    machine = {"amd64": 62, "arm64": 183}[arch]
    if (len(header) != 20 or header[:6] != b"\x7fELF\x02\x01"
            or struct.unpack_from("<H", header, 18)[0] != machine):
        raise ValueError(f"Not a Linux {arch} ELF executable: {path}")


def package_config(stage, arch, version):
    contents = [
        {"src": str(stage / "bin" / name), "dst": "/usr/lib/wingsh/" + name,
         "file_info": {"mode": 0o755}} for name in BINARIES
    ]
    contents += [
        {"src": "/usr/lib/wingsh/" + name, "dst": "/usr/bin/" + name, "type": "symlink"}
        for name in ("wingsh", "wingsh-desktop")
    ]
    contents += [
        {"src": str(stage / "io.wingsh.desktop.desktop"),
         "dst": "/usr/share/applications/io.wingsh.desktop.desktop"},
        {"src": str(stage / "appicon.svg"),
         "dst": "/usr/share/icons/hicolor/scalable/apps/io.wingsh.desktop.svg"},
        {"src": str(stage / "appicon.png"),
         "dst": "/usr/share/pixmaps/io.wingsh.desktop.png"},
        {"src": str(stage / "THIRD_PARTY_NOTICES.txt"),
         "dst": "/usr/share/doc/wingsh/THIRD_PARTY_NOTICES.txt"},
    ]
    return {
        "name": "wingsh", "arch": arch, "platform": "linux", "version": version,
        "maintainer": "WingSH", "section": "utils", "priority": "optional",
        "description": "AI remote operations with local privacy protection",
        "contents": contents,
        "overrides": {
            "deb": {"depends": ["libc6 (>= 2.34)", "libgtk-4-1", "libwebkitgtk-6.0-4",
                                "ca-certificates", "glib-networking", "hicolor-icon-theme",
                                "shared-mime-info", "bubblewrap", "xdg-dbus-proxy"]},
            "rpm": {"depends": ["glibc >= 2.34", "gtk4", "webkitgtk6.0", "ca-certificates",
                                "glib-networking", "hicolor-icon-theme", "shared-mime-info",
                                "bubblewrap", "xdg-dbus-proxy"]},
        },
    }


def finish_appimage(stage, image, arch, runtime_notices):
    # Wails 3.1.0 pins the runtime. Verify the boundary before adding runtime
    # copyrights, which its native GTK collector does not include.
    runtime = stage / ".wails/tools/appimage" / arch / ("runtime-" + RUNTIMES[arch])
    runtime_bytes = runtime.read_bytes()
    if hashlib.sha256(runtime_bytes).hexdigest() != RUNTIMES[arch]:
        raise ValueError("AppImage runtime does not match Wails 3.1.0")
    with image.open("rb") as source:
        if source.read(len(runtime_bytes)) != runtime_bytes or source.read(4) != b"hsqs":
            raise ValueError("Unexpected AppImage runtime or SquashFS boundary")
    appdir = stage / "AppDir"
    run("unsquashfs", "-no-progress", "-o", len(runtime_bytes), "-d", appdir, image)
    docs = appdir / "usr/share/doc/wingsh"
    docs.mkdir(parents=True, exist_ok=True)
    shutil.copy2(stage / "THIRD_PARTY_NOTICES.txt", docs)
    shutil.copy2(runtime_notices, docs / "APPIMAGE_RUNTIME_NOTICES.txt")
    # Retain the distributor's copyright/source information for the GTK/WebKit
    # runtime. Packaging is done in the same Debian/Ubuntu runtime as compilation.
    copyrights = docs / "runtime-copyrights"
    copyrights.mkdir()
    for source in sorted(Path("/usr/share/doc").glob("*/copyright")):
        shutil.copyfile(source, copyrights / (source.parent.name + ".txt"))
    shutil.copytree("/usr/share/common-licenses", docs / "common-licenses", symlinks=False)
    with (docs / "runtime-packages.tsv").open("w") as output:
        run("dpkg-query", "-W", "-f=${binary:Package}\t${Version}\t${source:Package}\t${source:Version}\n",
            stdout=output)
    for destination in (appdir / "usr/share/applications", appdir / "usr/share/icons/hicolor/scalable/apps",
                        appdir / "usr/share/pixmaps"):
        destination.mkdir(parents=True, exist_ok=True)
    shutil.copy2(stage / "io.wingsh.desktop.desktop", appdir / "usr/share/applications")
    # Use directories declared by hicolor's index.theme. An undeclared 1024px
    # directory is skipped by desktop icon lookup; pixmaps also supports PNG-only readers.
    shutil.copy2(stage / "appicon.svg", appdir / "usr/share/icons/hicolor/scalable/apps/io.wingsh.desktop.svg")
    shutil.copy2(stage / "appicon.png", appdir / "usr/share/pixmaps/io.wingsh.desktop.png")
    shutil.copy2(stage / "appicon.png", appdir / "io.wingsh.desktop.png")

    # On merged-/usr Debian systems Wails 3.1.0 relocates the '/lib/...' suffix
    # inside '/usr/lib/...', leaving '/usr././...' as the helper path. Keep the
    # ELF string width unchanged while fixing that exact upstream replacement.
    webkit = appdir / "usr/lib/libwebkitgtk-6.0.so.4"
    data = webkit.read_bytes()
    broken = b"/usr././webkitgtk-6.0/\x00"
    corrected = b"././webkitgtk-6.0/\x00" + b"\x00" * 4
    webkit.write_bytes(data.replace(broken, corrected))

    # Static companions must retain the exact bytes covered by WorkerSHA.
    for name in ("wingsh", "wingsh-privacy-worker"):
        if (appdir / "usr/bin" / name).read_bytes() != (stage / "bin" / name).read_bytes():
            raise ValueError(f"AppImage changed companion executable: {name}")
    filesystem = stage / "app.squashfs"
    run("mksquashfs", appdir, filesystem, "-noappend", "-all-root", "-no-progress",
        "-comp", "gzip", "-processors", "2", "-mkfs-time", "0", "-all-time", "0")
    result = stage / "complete.AppImage"
    with result.open("wb") as output, filesystem.open("rb") as source:
        output.write(runtime_bytes)
        shutil.copyfileobj(source, output)
    result.chmod(0o755)
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--input-dir", type=Path, required=True)
    parser.add_argument("--output-dir", type=Path, required=True)
    parser.add_argument("--arch", choices=RUNTIMES, required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--wails", default="wails3", help="Wails v3.1.0 CLI")
    parser.add_argument("--runtime-file", type=Path, help="Offline copy of Wails' pinned AppImage runtime")
    args = parser.parse_args()
    native_arch = {"x86_64": "amd64", "aarch64": "arm64"}.get(platform.machine())
    if platform.system() != "Linux" or native_arch != args.arch:
        parser.error("Run in a Debian/Ubuntu Linux environment matching --arch (a container is supported)")
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", args.version):
        parser.error("--version must be a release version such as 0.1.0")
    for tool in (args.wails, "unsquashfs", "mksquashfs", "dpkg-query"):
        if shutil.which(tool) is None:
            parser.error(f"Required packaging tool not found: {tool}")
    source = args.input_dir.resolve()
    for name in BINARIES:
        verify_binary(source / name, args.arch)
    project = Path(__file__).resolve().parents[2]
    runtime_notices = Path(__file__).with_name("appimage-runtime-LICENSE.txt")
    args.output_dir.mkdir(parents=True, exist_ok=True)
    output = args.output_dir.resolve()
    # Stage the entire set; a failed format must not publish a partial new set.
    with tempfile.TemporaryDirectory(prefix="wingsh-linux-package-") as directory:
        stage = Path(directory)
        (stage / "bin").mkdir()
        for name in BINARIES:
            shutil.copy2(source / name, stage / "bin" / name)
            (stage / "bin" / name).chmod(0o755)
        shutil.copy2(source / "THIRD_PARTY_NOTICES.txt", stage)
        shutil.copy2(project / "assets/icon/appicon.png", stage)
        shutil.copy2(project / "assets/icon/appicon.svg", stage)
        (stage / "io.wingsh.desktop.desktop").write_text(DESKTOP)
        if args.runtime_file is not None:
            runtime_bytes = args.runtime_file.read_bytes()
            if hashlib.sha256(runtime_bytes).hexdigest() != RUNTIMES[args.arch]:
                raise ValueError("--runtime-file does not match Wails' pinned SHA256")
            runtime = stage / ".wails/tools/appimage" / args.arch / ("runtime-" + RUNTIMES[args.arch])
            runtime.parent.mkdir(parents=True)
            runtime.write_bytes(runtime_bytes)
            runtime.chmod(0o755)
        write_json(stage / "nfpm.yaml", package_config(stage, args.arch, args.version))
        write_json(stage / "wails.yaml", {
            "version": 3,
            "project": {"name": "wingsh-desktop", "product_name": "WingSH",
                        "identifier": "io.wingsh.desktop", "version": args.version,
                        "binary_name": "wingsh-desktop", "kind": "gui", "icon": "appicon.png"},
            "binaries": {name: {"package": ".", "kind": "cli"} for name in BINARIES[1:]},
            "packages": {"deb": {"template": "nfpm.yaml"}, "rpm": {"template": "nfpm.yaml"},
                         "appimage": {"gtk_version": 4, "icon": "appicon.png",
                                      "desktop_entry": "io.wingsh.desktop.desktop"}},
        })
        env = dict(os.environ, WAILS_EXP_USE_WAKE="1")
        run(args.wails, "build", "--skip-build", "--targets", "linux/" + args.arch,
            "--formats", "deb,rpm,appimage", cwd=stage, env=env)
        packages = {}
        for extension in ("deb", "rpm", "AppImage"):
            matches = list((stage / "bin").glob("*." + extension))
            if len(matches) != 1:
                raise ValueError(f"Expected one {extension} package, found {matches}")
            packages[extension] = matches[0]
        packages["AppImage"] = finish_appimage(stage, packages["AppImage"], args.arch, runtime_notices)
        for extension, package in packages.items():
            destination = output / f"WingSH-{args.version}-linux-{args.arch}.{extension}"
            with tempfile.NamedTemporaryFile(dir=output, prefix=".wingsh-package-", delete=False) as staged:
                temporary = Path(staged.name)
                try:
                    with package.open("rb") as data:
                        shutil.copyfileobj(data, staged)
                    staged.flush()
                    os.fsync(staged.fileno())
                    temporary.chmod(0o755 if extension == "AppImage" else 0o644)
                    os.replace(temporary, destination)
                finally:
                    temporary.unlink(missing_ok=True)
            print(destination)


if __name__ == "__main__":
    main()
