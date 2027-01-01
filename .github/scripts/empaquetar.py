"""Empaqueta la versión para Windows desde el checkout limpio de su etiqueta."""
import hashlib
from pathlib import Path
import subprocess
import sys
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

tag, target, expected = sys.argv[1:]
out = Path(target).resolve()
exe = out / "AndromedaUSB.exe"
win = out / f"AndromedaUSB-{tag[1:]}-Windows-x64.zip"
src = out / f"AndromedaUSB-{tag[1:]}-fuentes.zip"


def checksum(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def entry(path):
    return f"{checksum(path)}  {path.name}\r\n"


if checksum(exe) != expected:
    sys.exit("El ejecutable difiere del binario verificado para la publicación")

subprocess.run(["git", "archive", "--format=zip", "--prefix=AndromedaUSB/",
                f"--output={src}", tag], check=True)

# Reproduce el primer paquete, incluida la guía sin el encabezado web.
guide = Path("README.md").read_text(encoding="utf-8")
guide = guide[:guide.index("**[Descargar Andromeda USB")] + guide[guide.index("## Crear una USB"):]
files = {
    exe.name: exe.read_bytes(),
    "LEEME.txt": guide.replace("\n", "\r\n").encode("utf-8-sig"),
    "SHA256.txt": entry(exe).encode(),
}
for name in ("go-winloader", "WebView2Loader", "x-sys", "Origen", "go-webview2",
             "Go", "Andromeda-Linux"):
    files[f"licencias/{name}.txt"] = Path(f"licenses/{name}.txt").read_bytes()
with ZipFile(win, "w") as archive:
    for name, data in files.items():
        info = ZipInfo(name, (2027, 1, 1, 9, 9, 42 if name == exe.name else 46))
        archive.writestr(info, data, compress_type=ZIP_DEFLATED, compresslevel=9)

for path in (win, src):
    with ZipFile(path) as archive:
        if archive.testzip() is not None:
            sys.exit(f"Archivo dañado: {path}")
sums = (entry(exe) + entry(win) + entry(src)).encode()
(out / "AndromedaUSB-SHA256.txt").write_bytes(sums)
