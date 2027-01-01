"""Empaquetado de Andromeda USB 1.1.0. No accede a la red ni a credenciales."""
import hashlib
import os
from pathlib import Path
import plistlib
import shutil
import stat
import subprocess
import sys
import tempfile
import time
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

VERSION = "1.1.0"
BINARY = "AndromedaUSB"
WINDOWS = BINARY + ".exe"
PREFIX = f"{BINARY}-{VERSION}-"
APP = "Andromeda USB.app"
CONTENTS = APP + "/Contents/"
MAC_PROGRAM = CONTENTS + "MacOS/" + BINARY
MAC_ICON = CONTENTS + "Resources/" + BINARY + ".icns"
MAC_PLIST = CONTENTS + "Info.plist"
MAC_SIGNATURE = CONTENTS + "_CodeSignature/CodeResources"
ARCHS = {"x64": "amd64", "arm64": "arm64"}
INFO = {
    "CFBundleIdentifier": "com.andromedaphantom.AndromedaUSB",
    "CFBundleName": "Andromeda USB",
    "CFBundleDisplayName": "Andromeda USB",
    "CFBundleExecutable": BINARY,
    "CFBundleIconFile": BINARY + ".icns",
    "CFBundleInfoDictionaryVersion": "6.0",
    "CFBundlePackageType": "APPL",
    "CFBundleShortVersionString": VERSION,
    "CFBundleVersion": VERSION,
    "LSMinimumSystemVersion": "12.0",
    "NSHighResolutionCapable": True,
    "NSRemovableVolumesUsageDescription": "Andromeda USB usa la memoria que elijas para grabar y comprobar la ISO.",
}


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def run(*argv):
    subprocess.run(argv, check=True)


def sha256(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def documents():
    docs = {"LEEME.txt": Path("README.md")}
    for path in sorted(Path("licenses").glob("*.txt")):
        docs["licencias/" + path.name] = path
    require(len(docs) > 1, "Faltan las licencias")
    return docs


def write_zip(path, files, append=False):
    # Fechas, permisos y rutas explícitos para no incluir metadatos del equipo.
    stamp = int(subprocess.check_output(["git", "show", "-s", "--format=%ct", "HEAD"]))
    with ZipFile(path, "a" if append else "x") as archive:
        for name, origin in sorted({**files, **documents()}.items()):
            require(origin.is_file() and not origin.is_symlink(), f"Origen inesperado: {origin}")
            item = ZipInfo(name, date_time=time.gmtime(stamp)[:6])
            item.create_system = 3
            mode = 0o755 if name in {BINARY, WINDOWS, MAC_PROGRAM} else 0o644
            item.external_attr = (stat.S_IFREG | mode) << 16
            archive.writestr(item, origin.read_bytes(), compress_type=ZIP_DEFLATED, compresslevel=9)


def verify_zip(path, expected=None):
    with ZipFile(path) as archive:
        require(archive.testzip() is None, f"ZIP dañado: {path}")
        names = set(archive.namelist())
        require(len(names) == len(archive.infolist()), f"Entradas duplicadas: {path}")
        if expected is not None:
            require(names == set(expected) | set(documents()), f"Contenido inesperado: {path}")
        for item in archive.infolist():
            mode = item.external_attr >> 16
            require(not stat.S_ISLNK(mode), f"Enlace inesperado: {item.filename}")
            if item.filename in {BINARY, WINDOWS, MAC_PROGRAM}:
                require(stat.S_IMODE(mode) == 0o755 and item.file_size, f"Ejecutable inválido: {path}")
        for name, src in documents().items():
            require(archive.read(name) == src.read_bytes(), f"Documento incorrecto: {name}")
        if MAC_PROGRAM in names:
            require(plistlib.loads(archive.read(MAC_PLIST)) == INFO, "Info.plist incorrecto")
            require(archive.read(MAC_ICON).startswith(b"icns"), "Icono de macOS incorrecto")


def build_icon(tmp):
    folder = tmp / "AndromedaUSB.iconset"
    folder.mkdir()
    for points in (16, 32, 128, 256, 512):
        for scale, suffix in ((1, ""), (2, "@2x")):
            size = str(points * scale)
            target = folder / f"icon_{points}x{points}{suffix}.png"
            run("sips", "-z", size, size, "winres/icon.png", "--out", target)
    icon = tmp / "AndromedaUSB.icns"
    run("iconutil", "-c", "icns", "-o", icon, folder)
    return icon


def mac_files(folder):
    return {name: folder / name for name in (MAC_PROGRAM, MAC_ICON, MAC_PLIST, MAC_SIGNATURE)}


def package_mac(tmp, out):
    icon = build_icon(tmp)
    for label, arch in ARCHS.items():
        bundle = tmp / ("bundle-" + arch)
        for name in (MAC_PROGRAM, MAC_ICON):
            (bundle / name).parent.mkdir(parents=True)
        (bundle / MAC_PLIST).write_bytes(plistlib.dumps(INFO))
        shutil.copyfile(icon, bundle / MAC_ICON)
        shutil.copyfile(tmp / ("darwin-" + arch), bundle / MAC_PROGRAM)
        (bundle / MAC_PROGRAM).chmod(0o755)
        run("plutil", "-lint", bundle / MAC_PLIST)
        run("codesign", "--force", "--sign", "-", "--timestamp=none", bundle / APP)
        run("codesign", "--verify", "--strict", "--verbose=2", bundle / APP)
        path = out / f"{PREFIX}macOS-{label}.zip"
        write_zip(path, mac_files(bundle))
        verify_zip(path, mac_files(bundle))
        # Verificar la firma y los permisos tal como llegan al usuario.
        with tempfile.TemporaryDirectory(dir=tmp) as temp:
            restored = Path(temp)
            run("unzip", "-q", path, "-d", restored)
            run("codesign", "--verify", "--strict", "--verbose=2", restored / APP)
            cpu = subprocess.check_output(["lipo", "-archs", restored / MAC_PROGRAM], text=True).strip()
            require(cpu == {"x64": "x86_64", "arm64": "arm64"}[label], "Arquitectura de macOS incorrecta")


def finish(tmp, out):
    expected = {f"{PREFIX}macOS-{label}.zip" for label in ARCHS}
    require({p.name for p in out.iterdir()} == expected, "Se esperaban los dos paquetes de macOS")
    for name in expected:
        verify_zip(out / name, mac_files(tmp))
    exe = out / WINDOWS
    shutil.copyfile(tmp / WINDOWS, exe)
    require(sha256(exe) == os.environ["SHA_EXE"], "La suma de Windows no coincide")
    win = out / f"{PREFIX}Windows-x64.zip"
    write_zip(win, {WINDOWS: exe})
    verify_zip(win, [WINDOWS])
    for label, arch in ARCHS.items():
        path = out / f"{PREFIX}Linux-{label}.zip"
        write_zip(path, {BINARY: tmp / ("linux-" + arch)})
        verify_zip(path, [BINARY])
    src = out / f"{PREFIX}fuentes.zip"
    run("git", "archive", "--format=zip", "--prefix=AndromedaUSB/", f"--output={src}", "v" + VERSION)
    write_zip(src, {}, append=True)
    verify_zip(src)
    files = sorted(out.iterdir())
    require(len(files) == 7 and all(p.is_file() and not p.is_symlink() for p in files),
            "Se esperaban seis ZIP y el ejecutable de Windows")
    checks = "".join(f"{sha256(p)}  {p.name}\n" for p in files)
    (out / "AndromedaUSB-SHA256.txt").write_text(checks, encoding="ascii")


if __name__ == "__main__":
    mode, temp_path, target = sys.argv[1:]
    destination = Path(target).resolve()
    destination.mkdir(exist_ok=True)
    {"mac": package_mac, "finalizar": finish}[mode](Path(temp_path).resolve(), destination)
