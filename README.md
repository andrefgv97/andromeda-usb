# Andromeda USB

Crea una USB de arranque de [Andromeda Linux](https://github.com/andrefgv97/andromeda-linux) o descarga una ISO para una máquina virtual. La aplicación reúne las partes, verifica el SHA-256 de cada una y comprueba la imagen completa. Puedes pausar la descarga y reanudarla después.

**[Descargar Andromeda USB 1.1.0](https://github.com/andrefgv97/andromeda-usb/releases/tag/v1.1.0)** · [Sumas SHA-256 de los paquetes](https://github.com/andrefgv97/andromeda-usb/releases/download/v1.1.0/AndromedaUSB-SHA256.txt)

Elige la aplicación para la computadora en la que vas a preparar la memoria. Dentro de la app eliges la ISO que necesita el equipo de destino.

| Sistema que ejecutará la app | Descarga |
| --- | --- |
| Windows 10 y 11 | [x64](https://github.com/andrefgv97/andromeda-usb/releases/download/v1.1.0/AndromedaUSB-1.1.0-Windows-x64.zip) |
| Linux | [x64](https://github.com/andrefgv97/andromeda-usb/releases/download/v1.1.0/AndromedaUSB-1.1.0-Linux-x64.zip) · [ARM64](https://github.com/andrefgv97/andromeda-usb/releases/download/v1.1.0/AndromedaUSB-1.1.0-Linux-arm64.zip) |
| macOS 12 o posterior | [Apple silicon](https://github.com/andrefgv97/andromeda-usb/releases/download/v1.1.0/AndromedaUSB-1.1.0-macOS-arm64.zip) · [Intel](https://github.com/andrefgv97/andromeda-usb/releases/download/v1.1.0/AndromedaUSB-1.1.0-macOS-x64.zip) |

> [!WARNING]
> **La grabación borra la memoria seleccionada.** Respalda tus archivos y desconecta los discos que no vayas a usar. Para descargar y verificar la ISO puedes dejar la memoria desconectada.

![Andromeda USB con el selector de imagen para PC y ARM64](docs/andromeda-usb.png)

## Abrir la aplicación

Extrae el ZIP en una carpeta del disco interno que puedas modificar. Conserva el nombre del ejecutable y ábrelo con tu cuenta habitual.

- **Windows.** Abre `AndromedaUSB.exe`. La ventana necesita [Microsoft Edge WebView2](https://developer.microsoft.com/microsoft-edge/webview2/). El ejecutable no tiene firma Authenticode.
- **Linux.** Abre `AndromedaUSB` o ejecuta `./AndromedaUSB` en una terminal. Si el descompresor perdió el permiso de ejecución, usa `chmod +x AndromedaUSB`. Necesitas un navegador y `xdg-open`. Zenity o KDialog permiten elegir carpeta y confirmar el borrado. Si ninguno está disponible, usa una terminal interactiva para confirmar.
- **Mac.** Mueve `Andromeda USB.app` a la carpeta Aplicaciones de tu usuario y ábrela desde Finder. La app tiene firma local ad hoc y carece de notarización de Apple. macOS puede bloquear la apertura. Comprueba la procedencia y la suma del ZIP antes de decidir si confías en él.

En Linux y macOS la interfaz se abre en el navegador predeterminado, en una sesión local de `127.0.0.1`. Mantén esa pestaña abierta y usa **Salir** cuando termines. Si cierras la pestaña, la sesión termina tras unos minutos de inactividad, una vez finalizada cualquier operación.

## Elegir la ISO

- **PC · x86_64** para PC con gráficos AMD o Intel y máquinas virtuales x86_64. Las tarjetas NVIDIA pueden necesitar otra variante. Consulta la [guía de la distribución](https://github.com/andrefgv97/andromeda-linux#instalar-con-la-iso).
- **ARM64 · aarch64** para máquinas virtuales ARM64. En un Mac con Apple silicon, abre la ISO en una máquina virtual como Andromeda Capsule. Esta imagen no instala el sistema directamente sobre ese Mac.

Puedes cambiar de tipo cuando no haya una operación en curso. Cada elección consulta la última publicación de la distribución. Si falta la variante elegida, la aplicación lo indica. Los archivos parciales se identifican por su SHA-256 y se conservan por separado. Al cambiar, debes volver a verificar la imagen y elegir la memoria.

## Crear una USB de arranque

1. Revisa el nombre, tamaño y tipo de ISO en **Ver detalles**. Guarda la imagen en el disco interno. Deja al menos 7 GB libres para la versión 1.0.2.
2. Pulsa **Descargar ISO**. Si el archivo ya existe, usa **Verificar ISO**. Si vas a usar una máquina virtual, abre la carpeta y utiliza la ISO verificada.
3. Conecta una memoria USB extraíble de **16 GB o más**. Pulsa **Actualizar** y selecciona la unidad por modelo y capacidad. Se excluyen los discos internos y algunos dispositivos que se identifican como fijos.
4. Pulsa **Grabar USB**. Lee el nombre de la ISO, revisa el dispositivo y confirma el borrado solo si coinciden. Autoriza el acceso a la unidad cuando el sistema lo solicite.
5. Espera a que termine la lectura de verificación antes de retirar la memoria. Si el sistema propone formatearla, cancela. En un PC compatible, elige la memoria en el menú de arranque y selecciona **Comprobar la ISO e instalar Andromeda Linux**. La instalación puede borrar el disco que elijas en el equipo de destino.

## Si la unidad no aparece o está ocupada

- Se admiten memorias USB extraíbles con sectores lógicos de 512 bytes. Cierra el Explorador, Finder, el administrador de archivos y otras aplicaciones que usen la memoria. Mantén la app y la ISO fuera de ella.
- En Windows necesitas el módulo Storage de Windows PowerShell. El asistente de escritura usa UAC y vuelve a comprobar el dispositivo.
- En Linux la grabación requiere UDisks2, Polkit y un núcleo que proporcione `diskseq` (Linux 5.15 o posterior). Desmonta las particiones de la memoria sin expulsarla. Si el escritorio las monta otra vez, cierra el administrador de archivos. La aplicación comprueba el acceso exclusivo a la unidad.
- En macOS la app pide al sistema desmontar la memoria sin forzar la operación. Si falla, cierra los archivos abiertos. El asistente autorizado entrega acceso a la unidad seleccionada y termina.
- Si falla la verificación, vuelve a comprobar la ISO y prueba otra memoria antes de instalar.

## Actualizaciones automáticas

La 1.0.0 requiere descargar la 1.1.0 una vez. A partir de la 1.1.0, la app consulta [sus propias versiones públicas](https://github.com/andrefgv97/andromeda-usb/releases) al abrirse. Si hay una versión estable posterior para tu sistema, descarga el ZIP, compara su tamaño y SHA-256 con los datos de GitHub y comprueba el binario antes de reemplazar la instalación. La nueva versión se activa al volver a abrirla.

La actualización requiere una instalación en una carpeta local con permiso de escritura. En macOS conserva la aplicación completa. Si GitHub no está disponible o el sistema impide el cambio, puedes actualizar desde Releases. La actualización de la app no inicia una descarga de Linux ni graba una unidad. La app consulta por separado la [última versión de Andromeda Linux](https://github.com/andrefgv97/andromeda-linux/releases/latest) y comprueba su manifiesto antes de ofrecer la ISO.

## Compilar y probar

Usa Go 1.26.12. En Linux o macOS, desde el directorio del proyecto, ejecuta

```sh
go mod verify
go test ./...
go vet ./...
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o AndromedaUSB .
```

Para Windows, genera antes los recursos con `go generate .` y compila con `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w -H=windowsgui" -o AndromedaUSB.exe .`. El [flujo de empaquetado](.github/workflows/paquetes-1.1.0.yml) prepara los ZIP y firma los paquetes de macOS.

- `go run ./internal/release/cmd/check -arch aarch64` o `-arch x86_64` consulta el manifiesto. Añade una carpeta como último argumento para descargar y verificar la imagen.
- `go test -race ./...` comprueba el código en un entorno compatible. `node tests/ui.cjs` requiere Playwright y Chromium y usa un puente simulado.
- Define `ANDROMEDA_TEST_ISO` y `ANDROMEDA_TEST_SHA256` para ejecutar `go test -count=1 -run TestFullImage ./internal/usb`. La prueba escribe en un archivo temporal del tamaño de la ISO. Necesitas ese espacio adicional.

Se verificaron íntegramente las imágenes x86_64 y aarch64 de Andromeda Linux 1.0.2 y se probó su escritura y lectura en archivos temporales. La grabación en memorias físicas y los diálogos de autorización en equipos reales siguen pendientes de prueba.

## Créditos

Los logotipos proceden de [Andromeda Linux v1.0.2](https://github.com/andrefgv97/andromeda-linux/tree/v1.0.2/system_files/usr/share), con licencia Apache 2.0. La ilustración de la galaxia se genera con el programa de la carpeta `art`. Las licencias de los componentes se incluyen en `licenses` y en **Ayuda → Créditos y licencias**.
